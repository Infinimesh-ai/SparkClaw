package modelrouter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
)

func TestJSONWhitespaceGuardStopsRunawayOutsideStrings(t *testing.T) {
	for _, test := range []struct {
		name    string
		chunks  []string
		runaway bool
	}{
		{name: "pretty printed object", chunks: []string{"{\n  \"type\": \"action\",\n", strings.Repeat("  ", 20) + "\"tool\": \"a\"\n}"}},
		{name: "spaces inside a string value", chunks: []string{`{"answer":"` + strings.Repeat(" ", 1000) + `x"}`}},
		{name: "escaped quote keeps the string open", chunks: []string{`{"answer":"say \"`, strings.Repeat(" ", 600), `\" ok"}`}},
		// The measured failure: the model closes a string early, and the
		// grammar then allows only whitespace.
		{name: "padding after an early closing quote", chunks: []string{`{"type":"final","answer":"比如"`, strings.Repeat(" ", 100), strings.Repeat("\t\n ", 60)}, runaway: true},
		{name: "padding before a missing field", chunks: []string{"{\"type\":\"action\",\"arguments\":{}}\n  \n", strings.Repeat("\n ", 200)}, runaway: true},
		{name: "padding inside a string", chunks: []string{`{"reply":"`, strings.Repeat(" ", 3000)}, runaway: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			guard := jsonWhitespaceGuard{}
			got := false
			for _, chunk := range test.chunks {
				if guard.Feed(chunk) {
					got = true
					break
				}
			}
			if got != test.runaway {
				t.Fatalf("runaway = %v, want %v", got, test.runaway)
			}
		})
	}
}

// strictStreamServer answers chat completions as SSE: each call takes the
// next scripted reply, streamed in small chunks.
func strictStreamServer(t *testing.T, replies ...string) (*httptest.Server, *atomic.Int32, *[]map[string]any) {
	t.Helper()
	calls := &atomic.Int32{}
	bodies := &[]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		*bodies = append(*bodies, body)
		index := int(calls.Add(1)) - 1
		if index >= len(replies) {
			index = len(replies) - 1
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, chunk := range streamChunks(replies[index], 7) {
			raw, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]string{"content": chunk}}}})
			if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return // the client stopped reading
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[],"usage":{"prompt_tokens":21,"completion_tokens":5,"total_tokens":26}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	return server, calls, bodies
}

func strictTestRouter(t *testing.T, baseURL string) Router {
	t.Helper()
	cfg := configtest.MustLoadDefault()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL = baseURL
	return New(cfg)
}

var strictTestOptions = ChatOptions{StrictJSONSchema: &StrictJSONSchema{Name: "test_answer", Schema: map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"answer"},
	"properties": map[string]any{"answer": map[string]any{"type": "string"}},
}}}

func TestStrictSchemaCallStreamsAndReturnsWholeContent(t *testing.T) {
	server, calls, bodies := strictStreamServer(t, `{"answer":"ok"}`)
	result, err := strictTestRouter(t, server.URL).ChatWithProfileOptions(t.Context(), modelcapacity.OperationIntentRequestSplit, "fast", "system", "user", strictTestOptions)
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != `{"answer":"ok"}` || result.FinishReason != "stop" || result.PromptTokens != 21 || result.ResponseTokens != 5 {
		t.Fatalf("result = %#v", result)
	}
	if calls.Load() != 1 || (*bodies)[0]["stream"] != true {
		t.Fatalf("strict call was not streamed once: calls=%d body=%#v", calls.Load(), (*bodies)[0])
	}
}

func TestStrictSchemaRunawayIsRetriedOnce(t *testing.T) {
	runaway := `{"answer":"比如"` + strings.Repeat(" \n\t", 400)
	server, calls, _ := strictStreamServer(t, runaway, `{"answer":"ok"}`)
	result, err := strictTestRouter(t, server.URL).ChatWithProfileOptions(t.Context(), modelcapacity.OperationIntentRequestSplit, "fast", "system", "user", strictTestOptions)
	if err != nil || result.Content != `{"answer":"ok"}` || calls.Load() != 2 {
		t.Fatalf("result = %#v err = %v calls = %d", result, err, calls.Load())
	}
}

func TestStrictSchemaRepeatedRunawayIsIncompleteOutput(t *testing.T) {
	runaway := `{"answer":"x"}` + strings.Repeat("\n", 2000)
	server, calls, _ := strictStreamServer(t, runaway)
	_, err := strictTestRouter(t, server.URL).ChatWithProfileOptions(t.Context(), modelcapacity.OperationIntentRequestSplit, "fast", "system", "user", strictTestOptions)
	var incomplete *IncompleteOutputError
	if !errors.As(err, &incomplete) || incomplete.FinishReason != FinishWhitespaceRunaway || calls.Load() != 2 {
		t.Fatalf("err = %v calls = %d", err, calls.Load())
	}
}

func TestPlainCallIsNotStreamed(t *testing.T) {
	server, _, bodies := strictStreamServer(t, "plain answer")
	result, err := strictTestRouter(t, server.URL).ChatWithProfileOptions(t.Context(), modelcapacity.OperationConversationAnswer, "fast", "system", "user", ChatOptions{})
	if err != nil || result.Content != "plain answer" {
		t.Fatalf("result = %#v err = %v", result, err)
	}
	if _, streamed := (*bodies)[0]["stream"]; streamed {
		t.Fatalf("a call without a strict schema asked for a stream: %#v", (*bodies)[0])
	}
}

func TestThinkingSwitchComesFromTheProfile(t *testing.T) {
	for _, test := range []struct {
		mode config.ThinkingMode
		want any
	}{
		{mode: config.ThinkingOff, want: false},
		{mode: config.ThinkingOn, want: true},
		{mode: config.ThinkingUnset, want: nil},
	} {
		t.Run(string(test.mode), func(t *testing.T) {
			server, _, bodies := strictStreamServer(t, `{"answer":"ok"}`)
			cfg := configtest.MustLoadDefault()
			cfg.Model.Mock = false
			cfg.Model.Fast.BaseURL = server.URL
			cfg.Model.Fast.Thinking = test.mode
			for _, options := range []ChatOptions{{}, strictTestOptions} {
				if _, err := New(cfg).ChatWithProfileOptions(t.Context(), modelcapacity.OperationIntentRequestSplit, "fast", "system", "user", options); err != nil {
					t.Fatal(err)
				}
			}
			for _, body := range *bodies {
				kwargs, present := body["chat_template_kwargs"].(map[string]any)
				if test.want == nil {
					if present {
						t.Fatalf("unset thinking sent a switch: %#v", body)
					}
					continue
				}
				if kwargs["enable_thinking"] != test.want {
					t.Fatalf("enable_thinking = %#v, want %v", kwargs["enable_thinking"], test.want)
				}
			}
		})
	}
}

func TestImageTokenEstimateUsesTheProfileGrid(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 1920, 1080))); err != nil {
		t.Fatal(err)
	}
	input := ImageInput{Content: encoded.Bytes(), ContentType: "image/png"}
	if got, want := estimateImageTokens(input, 28), 69*39+128; got != want {
		t.Fatalf("28px estimate = %d, want %d", got, want)
	}
	if got, want := estimateImageTokens(input, 32), 60*34+128; got != want {
		t.Fatalf("32px estimate = %d, want %d", got, want)
	}
	if estimateImageTokens(input, 0) != estimateImageTokens(input, fallbackVisionGridPixels) {
		t.Fatal("a profile without a grid must use the conservative fallback")
	}
}
