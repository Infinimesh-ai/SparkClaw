package modelrouter

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/executionevidence"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
)

func TestModelCaptureMalformedProviderOutputMarksGapWithoutResend(t *testing.T) {
	fixture := newModelCaptureFixture(t, executionevidence.Options{})
	calls := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls <- struct{}{}
		_, _ = io.WriteString(w, `{"choices":[],"reasoning_content":"private unfinished thought`)
	}))
	defer server.Close()
	cfg := configtest.MustLoadDefault()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL = server.URL
	result, err := New(cfg).ChatWithProfile(fixture.ctx, modelcapacity.OperationConversationAnswer, "fast", "system", "question")
	if err == nil || result.CaptureID == "" || len(calls) != 1 {
		t.Fatalf("invalid response behavior changed: %#v %v calls=%d", result, err, len(calls))
	}
	if err := fixture.recorder.Seal(t.Context(), fixture.scope, "failed"); err != nil {
		t.Fatal(err)
	}
	manifest, err := fixture.recorder.Read(t.Context(), fixture.scope)
	if err != nil || manifest.Capture.Complete || len(manifest.Capture.Gaps) == 0 || len(manifest.Capture.OpenSpans) != 0 {
		t.Fatalf("invalid output evidence must be diagnostic: %#v %v", manifest.Capture, err)
	}
	fixture.assertAbsent(t, "private unfinished thought")
}

func TestModelCaptureUnboundTransportPassesRequestAndBodyThrough(t *testing.T) {
	body := io.NopCloser(strings.NewReader("unchanged"))
	response := &http.Response{StatusCode: http.StatusOK, Body: body}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.invalid/model", strings.NewReader("input"))
	if err != nil {
		t.Fatal(err)
	}
	request.GetBody = func() (io.ReadCloser, error) {
		t.Error("unbound transport copied request")
		return nil, nil
	}
	transport := NewCaptureTransport(captureTestTransport(func(actual *http.Request) (*http.Response, error) {
		if actual != request {
			t.Error("unbound request was replaced")
		}
		return response, nil
	}))
	actual, err := transport.RoundTrip(request)
	if err != nil || actual != response || actual.Body != body {
		t.Fatalf("unbound response was wrapped: %#v %v", actual, err)
	}
}

func TestModelCaptureRequiresStreamCompletionUnlessCanceled(t *testing.T) {
	for _, done := range []bool{false, true} {
		t.Run(strconv.FormatBool(done), func(t *testing.T) {
			fixture := newModelCaptureFixture(t, executionevidence.Options{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\n")
				if done {
					_, _ = io.WriteString(w, "data: [DONE]\n\n")
				}
			}))
			defer server.Close()
			cfg := configtest.MustLoadDefault()
			cfg.Model.Mock = false
			cfg.Model.Fast.BaseURL = server.URL
			result, err := New(cfg).ChatStreamWithProfile(fixture.ctx, modelcapacity.OperationConversationAnswer, "fast", "system", "question", nil)
			if err != nil || result.Content != "answer" {
				t.Fatalf("stream behavior changed: %#v %v", result, err)
			}
			if err := fixture.recorder.Seal(t.Context(), fixture.scope, "completed"); err != nil {
				t.Fatal(err)
			}
			manifest, err := fixture.recorder.Read(t.Context(), fixture.scope)
			if err != nil || manifest.Capture.Complete != done || len(manifest.Capture.OpenSpans) != 0 {
				t.Fatalf("stream completion boundary lost: done=%v capture=%#v %v", done, manifest.Capture, err)
			}
		})
	}
}

type captureTestTransport func(*http.Request) (*http.Response, error)

func (f captureTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
