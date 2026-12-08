package modelrouter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
)

type Router struct {
	cfg    config.Config
	client *http.Client
}

type Task struct {
	Operation      modelcapacity.Operation
	Message        string
	Risk           app.RiskLevel
	LaneHint       string
	TaskType       string
	EvidenceNeed   string
	ToolMode       string
	NeedsCode      bool
	NeedsTerminal  bool
	ToolFailures   int
	RequestedDeep  bool
	NeedsSummarize bool
}

type ChatResult struct {
	CaptureID      string `json:"capture_id,omitempty"`
	Lane           string `json:"lane"`
	Profile        string `json:"profile"`
	Model          string `json:"model"`
	Content        string `json:"content"`
	FinishReason   string `json:"finish_reason"`
	Mock           bool   `json:"mock"`
	PromptTokens   int    `json:"prompt_tokens,omitempty"`
	ResponseTokens int    `json:"response_tokens,omitempty"`
	TotalTokens    int    `json:"total_tokens,omitempty"`
}

type ImageInput struct {
	Path        string
	Content     []byte
	ContentType string
}

type ModelStreamEvent struct {
	Type           string `json:"type"`
	SessionID      string `json:"session_id,omitempty"`
	RunID          string `json:"run_id,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
	SpanID         string `json:"span_id,omitempty"`
	Text           string `json:"text,omitempty"`
	ToolCallID     string `json:"tool_call_id,omitempty"`
	ToolName       string `json:"tool_name,omitempty"`
	ArgumentsDelta string `json:"arguments_delta,omitempty"`
	Arguments      any    `json:"arguments,omitempty"`
	Error          string `json:"error,omitempty"`
}

type StreamHandler func(ModelStreamEvent) error

type EmbeddingResult struct {
	CaptureID    string      `json:"capture_id,omitempty"`
	Lane         string      `json:"lane"`
	Profile      string      `json:"profile"`
	Model        string      `json:"model"`
	Vectors      [][]float32 `json:"vectors"`
	Mock         bool        `json:"mock"`
	PromptTokens int         `json:"prompt_tokens,omitempty"`
	TotalTokens  int         `json:"total_tokens,omitempty"`
}

type GuardResult struct {
	CaptureID      string   `json:"capture_id,omitempty"`
	Lane           string   `json:"lane"`
	Profile        string   `json:"profile"`
	Model          string   `json:"model"`
	Verdict        string   `json:"verdict"`
	Categories     []string `json:"categories,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	Mock           bool     `json:"mock"`
	PromptTokens   int      `json:"prompt_tokens,omitempty"`
	ResponseTokens int      `json:"response_tokens,omitempty"`
	TotalTokens    int      `json:"total_tokens,omitempty"`
}

type tokenUsage struct {
	PromptTokens   int
	ResponseTokens int
	TotalTokens    int
}

func New(cfg config.Config) Router {
	timeout := time.Duration(cfg.Model.HTTPTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	return Router{
		cfg:    cfg,
		client: &http.Client{Timeout: timeout, Transport: NewCaptureTransport(nil)},
	}
}

func (r Router) ChooseModel(task Task) config.ModelProfile {
	if task.Risk == app.RiskDangerous || task.NeedsCode || task.NeedsTerminal || task.ToolFailures > 0 || task.RequestedDeep {
		return r.cfg.Model.Deep
	}
	switch strings.ToLower(strings.TrimSpace(task.LaneHint)) {
	case "deep":
		return r.cfg.Model.Deep
	case "fast":
		return r.cfg.Model.Fast
	}
	return r.cfg.Model.Fast
}

func (r Router) LaneFor(profile config.ModelProfile) string {
	if profile.Name == r.cfg.Model.Deep.Name {
		return "deep"
	}
	if profile.Name == r.cfg.Model.Embedding.Name {
		return "embedding"
	}
	if profile.Name == r.cfg.Model.Guard.Name {
		return "guard"
	}
	return "fast"
}

func (r Router) Chat(ctx context.Context, task Task, system, user string) (ChatResult, error) {
	profile := r.ChooseModel(task)
	return r.chatWithProfile(ctx, profile, task.Operation, system, user, ChatOptions{})
}

// ChatWithOptions is Chat with per-call options such as a strict JSON schema.
func (r Router) ChatWithOptions(ctx context.Context, task Task, system, user string, options ChatOptions) (ChatResult, error) {
	if err := options.validate(); err != nil {
		return ChatResult{}, err
	}
	profile := r.ChooseModel(task)
	return r.chatWithProfile(ctx, profile, task.Operation, system, user, options)
}

func (r Router) ChatWithProfile(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string) (ChatResult, error) {
	return r.ChatWithProfileOptions(ctx, operation, profileName, system, user, ChatOptions{})
}

func (r Router) ChatWithProfileOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, options ChatOptions) (ChatResult, error) {
	if err := options.validate(); err != nil {
		return ChatResult{}, err
	}
	profile, err := r.Profile(profileName)
	if err != nil {
		return ChatResult{}, err
	}
	return r.chatWithProfile(ctx, profile, operation, system, user, options)
}

func (r Router) ChatWithImage(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, image ImageInput) (ChatResult, error) {
	return r.ChatWithImageOptions(ctx, operation, profileName, system, user, image, ChatOptions{})
}

func (r Router) ChatWithImageOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, image ImageInput, options ChatOptions) (ChatResult, error) {
	if err := options.validate(); err != nil {
		return ChatResult{}, err
	}
	profile, err := r.Profile(profileName)
	if err != nil {
		return ChatResult{}, err
	}
	return r.chatWithImageProfile(ctx, profile, operation, system, user, image, options)
}

func (r Router) ChatStreamWithProfile(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, emit StreamHandler) (ChatResult, error) {
	profile, err := r.Profile(profileName)
	if err != nil {
		return ChatResult{}, err
	}
	return r.chatStreamWithProfile(ctx, profile, operation, system, user, emit)
}

func (r Router) Profile(name string) (config.ModelProfile, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto", "fast", strings.ToLower(r.cfg.Model.Fast.Name), strings.ToLower(modelID(r.cfg.Model.Fast)):
		return r.cfg.Model.Fast, nil
	case "deep", strings.ToLower(r.cfg.Model.Deep.Name), strings.ToLower(modelID(r.cfg.Model.Deep)):
		return r.cfg.Model.Deep, nil
	default:
		return config.ModelProfile{}, fmt.Errorf("unknown chat profile %q", name)
	}
}

func (r Router) chatWithProfile(ctx context.Context, profile config.ModelProfile, operation modelcapacity.Operation, system, user string, options ChatOptions) (result ChatResult, resultErr error) {
	ctx, capture := BeginCapturedCall(ctx, CaptureMetadata{Operation: string(operation), Lane: r.LaneFor(profile), Profile: profile.Name, Model: modelID(profile), Mock: r.cfg.Model.Mock})
	defer func() {
		result.CaptureID = capture.ID()
		capture.Finish(result, resultErr)
	}()
	lane := r.LaneFor(profile)
	maxTokens, err := r.admitChat(ctx, profile, operation, system, user, options, 0)
	if err != nil {
		if capture != nil {
			capture.Prepared(map[string]any{"system": system, "user": user, "options": options}, false)
		}
		return ChatResult{}, err
	}
	if r.cfg.Model.Mock {
		if capture != nil {
			capture.Prepared(map[string]any{"system": system, "user": user, "options": options, "max_tokens": maxTokens}, true)
		}
		content := mockResponse(lane, user)
		if content == mockModelErrorSentinel {
			return ChatResult{}, errMockModel
		}
		if content == mockIncompleteSentinel {
			return ChatResult{}, &IncompleteOutputError{FinishReason: "length"}
		}
		if options.StrictJSONSchema != nil && options.StrictJSONSchema.Name == "website_url_lookup" {
			content = `{"status":"unknown","url":""}`
		}
		promptTokens := estimateTokens(system) + estimateTokens(user)
		responseTokens := estimateTokens(content)
		return ChatResult{
			Lane:           lane,
			Profile:        profile.Name,
			Model:          modelID(profile),
			Content:        content,
			FinishReason:   "stop",
			Mock:           true,
			PromptTokens:   promptTokens,
			ResponseTokens: responseTokens,
			TotalTokens:    promptTokens + responseTokens,
		}, nil
	}
	content, finishReason, usage, err := retryWhitespaceRunaway(func() (string, string, tokenUsage, error) {
		return r.chatCompletions(ctx, profile, system, user, options, maxTokens)
	})
	if err != nil {
		return ChatResult{}, err
	}
	return ChatResult{
		Lane:           lane,
		Profile:        profile.Name,
		Model:          modelID(profile),
		Content:        content,
		FinishReason:   finishReason,
		Mock:           false,
		PromptTokens:   usage.PromptTokens,
		ResponseTokens: usage.ResponseTokens,
		TotalTokens:    usage.TotalTokens,
	}, nil
}

func (r Router) chatWithImageProfile(ctx context.Context, profile config.ModelProfile, operation modelcapacity.Operation, system, user string, image ImageInput, options ChatOptions) (result ChatResult, resultErr error) {
	ctx, capture := BeginCapturedCall(ctx, CaptureMetadata{Operation: string(operation), Lane: r.LaneFor(profile), Profile: profile.Name, Model: modelID(profile), Mock: r.cfg.Model.Mock})
	defer func() {
		result.CaptureID = capture.ID()
		capture.Finish(result, resultErr)
	}()
	lane := r.LaneFor(profile)
	if len(image.Content) == 0 {
		return ChatResult{}, errors.New("image content cannot be empty")
	}
	if strings.TrimSpace(image.ContentType) == "" {
		image.ContentType = "application/octet-stream"
	}
	image = limitImagePixels(image, profile.VisionMaxPixels)
	maxTokens, err := r.admitChat(ctx, profile, operation, system, user, options, estimateImageTokens(image, profile.VisionGridPixels))
	if err != nil {
		if capture != nil {
			capture.Prepared(map[string]any{"system": system, "user": user, "options": options}, false)
		}
		return ChatResult{}, err
	}
	if r.cfg.Model.Mock {
		if capture != nil {
			capture.Prepared(map[string]any{"system": system, "user": user, "options": options, "max_tokens": maxTokens, "image": map[string]any{"content_type": image.ContentType, "data_base64": base64.StdEncoding.EncodeToString(image.Content)}}, true)
		}
		content := "Mock image inspection: image content was received and can be described by the multimodal model."
		promptTokens := estimateTokens(system) + estimateTokens(user) + len(image.Content)/768
		responseTokens := estimateTokens(content)
		return ChatResult{
			Lane:           lane,
			Profile:        profile.Name,
			Model:          modelID(profile),
			Content:        content,
			FinishReason:   "stop",
			Mock:           true,
			PromptTokens:   promptTokens,
			ResponseTokens: responseTokens,
			TotalTokens:    promptTokens + responseTokens,
		}, nil
	}
	content, finishReason, usage, err := retryWhitespaceRunaway(func() (string, string, tokenUsage, error) {
		return r.chatCompletionsWithImage(ctx, profile, system, user, image, options, maxTokens)
	})
	if err != nil {
		return ChatResult{}, err
	}
	return ChatResult{
		Lane:           lane,
		Profile:        profile.Name,
		Model:          modelID(profile),
		Content:        content,
		FinishReason:   finishReason,
		Mock:           false,
		PromptTokens:   usage.PromptTokens,
		ResponseTokens: usage.ResponseTokens,
		TotalTokens:    usage.TotalTokens,
	}, nil
}

func (r Router) chatStreamWithProfile(ctx context.Context, profile config.ModelProfile, operation modelcapacity.Operation, system, user string, emit StreamHandler) (result ChatResult, resultErr error) {
	ctx, capture := BeginCapturedCall(ctx, CaptureMetadata{Operation: string(operation), Lane: r.LaneFor(profile), Profile: profile.Name, Model: modelID(profile), Mock: r.cfg.Model.Mock})
	defer func() {
		result.CaptureID = capture.ID()
		capture.Finish(result, resultErr)
	}()
	lane := r.LaneFor(profile)
	maxTokens, err := r.admitChat(ctx, profile, operation, system, user, ChatOptions{}, 0)
	if err != nil {
		if capture != nil {
			capture.Prepared(map[string]any{"system": system, "user": user, "options": ChatOptions{}}, false)
		}
		return ChatResult{}, err
	}
	if emit == nil {
		emit = func(ModelStreamEvent) error { return nil }
	}
	if capture != nil {
		var observed strings.Builder
		deliver := emit
		emit = func(event ModelStreamEvent) error {
			if event.Type == "text_delta" {
				observed.WriteString(event.Text)
			}
			return deliver(event)
		}
		defer func() {
			if resultErr != nil && observed.Len() != 0 {
				capture.observedOutput(map[string]any{"content": observed.String(), "mock": r.cfg.Model.Mock, "consumer_completed": false})
			}
		}()
	}
	if r.cfg.Model.Mock {
		if capture != nil {
			capture.Prepared(map[string]any{"system": system, "user": user, "options": ChatOptions{}, "max_tokens": maxTokens}, true)
		}
		content := mockResponse(lane, user)
		for _, chunk := range streamChunks(content, 12) {
			if err := emit(ModelStreamEvent{Type: "text_delta", Text: chunk}); err != nil {
				return ChatResult{}, err
			}
		}
		_ = emit(ModelStreamEvent{Type: "done"})
		promptTokens := estimateTokens(system) + estimateTokens(user)
		responseTokens := estimateTokens(content)
		return ChatResult{
			Lane:           lane,
			Profile:        profile.Name,
			Model:          modelID(profile),
			Content:        content,
			FinishReason:   "stop",
			Mock:           true,
			PromptTokens:   promptTokens,
			ResponseTokens: responseTokens,
			TotalTokens:    promptTokens + responseTokens,
		}, nil
	}
	content, finishReason, usage, err := r.chatCompletionsStream(ctx, profile, system, user, emit, maxTokens)
	if err != nil {
		return ChatResult{}, err
	}
	return ChatResult{
		Lane:           lane,
		Profile:        profile.Name,
		Model:          modelID(profile),
		Content:        content,
		FinishReason:   finishReason,
		Mock:           false,
		PromptTokens:   usage.PromptTokens,
		ResponseTokens: usage.ResponseTokens,
		TotalTokens:    usage.TotalTokens,
	}, nil
}

func (r Router) Embed(ctx context.Context, operation modelcapacity.Operation, inputs []string) (result EmbeddingResult, resultErr error) {
	if len(inputs) == 0 {
		return EmbeddingResult{}, errors.New("embedding inputs cannot be empty")
	}
	profile := r.cfg.Model.Embedding
	if strings.TrimSpace(profile.Name) == "" {
		profile.Name = "sparkclaw-embedding"
	}
	ctx, capture := BeginCapturedCall(ctx, CaptureMetadata{Operation: string(operation), Lane: "embedding", Profile: profile.Name, Model: modelID(profile), Mock: r.cfg.Model.Mock})
	defer func() {
		result.CaptureID = capture.ID()
		capture.Finish(result, resultErr)
	}()
	if err := r.admitEmbedding(ctx, profile, operation, inputs); err != nil {
		if capture != nil {
			capture.Prepared(map[string]any{"input": inputs}, false)
		}
		return EmbeddingResult{}, err
	}
	if r.cfg.Model.Mock {
		if capture != nil {
			capture.Prepared(map[string]any{"input": inputs}, true)
		}
		promptTokens := estimateTokenList(inputs)
		return EmbeddingResult{
			Lane:         "embedding",
			Profile:      profile.Name,
			Model:        modelID(profile),
			Vectors:      mockEmbeddings(inputs),
			Mock:         true,
			PromptTokens: promptTokens,
			TotalTokens:  promptTokens,
		}, nil
	}
	vectors, usage, err := r.embeddings(ctx, profile, inputs)
	if err != nil {
		return EmbeddingResult{}, err
	}
	return EmbeddingResult{
		Lane:         "embedding",
		Profile:      profile.Name,
		Model:        modelID(profile),
		Vectors:      vectors,
		Mock:         false,
		PromptTokens: usage.PromptTokens,
		TotalTokens:  usage.TotalTokens,
	}, nil
}

func (r Router) Guard(ctx context.Context, content string) (result GuardResult, resultErr error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return GuardResult{}, errors.New("guard content cannot be empty")
	}
	profile := r.cfg.Model.Guard
	if strings.TrimSpace(profile.Name) == "" {
		profile.Name = "sparkclaw-guard"
	}
	ctx, capture := BeginCapturedCall(ctx, CaptureMetadata{Operation: string(modelcapacity.OperationGuardModeration), Lane: "guard", Profile: profile.Name, Model: modelID(profile), Mock: r.cfg.Model.Mock})
	defer func() {
		result.CaptureID = capture.ID()
		capture.Finish(result, resultErr)
	}()
	maxTokens, err := r.admitChat(ctx, profile, modelcapacity.OperationGuardModeration, guardSystemPrompt, content, ChatOptions{}, 0)
	if err != nil {
		if capture != nil {
			capture.Prepared(map[string]any{"system": guardSystemPrompt, "user": content}, false)
		}
		return GuardResult{}, err
	}
	if r.cfg.Model.Mock {
		if capture != nil {
			capture.Prepared(map[string]any{"system": guardSystemPrompt, "user": content, "max_tokens": maxTokens}, true)
		}
		promptTokens := estimateTokens(content)
		result := mockGuard(content)
		result.Lane = "guard"
		result.Profile = profile.Name
		result.Model = modelID(profile)
		result.Mock = true
		result.PromptTokens = promptTokens
		result.ResponseTokens = estimateTokens(result.Verdict + " " + result.Reason + " " + strings.Join(result.Categories, " "))
		result.TotalTokens = result.PromptTokens + result.ResponseTokens
		return result, nil
	}
	result, usage, err := r.guard(ctx, profile, content, maxTokens)
	if err != nil {
		result := mockGuard(content)
		result.Lane = "guard"
		result.Profile = profile.Name
		result.Model = modelID(profile)
		result.Mock = true
		result.PromptTokens = estimateTokens(content)
		result.ResponseTokens = estimateTokens(result.Verdict + " " + result.Reason + " " + strings.Join(result.Categories, " "))
		result.TotalTokens = result.PromptTokens + result.ResponseTokens
		if strings.TrimSpace(result.Reason) == "" {
			result.Reason = "External guard unavailable; used local heuristic fallback."
		} else {
			result.Reason = result.Reason + " External guard unavailable; used local heuristic fallback."
		}
		return result, nil
	}
	result.Lane = "guard"
	result.Profile = profile.Name
	result.Model = modelID(profile)
	result.Mock = false
	result.PromptTokens = usage.PromptTokens
	result.ResponseTokens = usage.ResponseTokens
	result.TotalTokens = usage.TotalTokens
	return result, nil
}

func (r Router) chatCompletions(ctx context.Context, profile config.ModelProfile, system, user string, options ChatOptions, maxTokens int) (string, string, tokenUsage, error) {
	return r.chatCompletionsWithTemperature(ctx, profile, system, user, 0.2, options, maxTokens)
}

func (r Router) chatCompletionsWithTemperature(ctx context.Context, profile config.ModelProfile, system, user string, temperature float64, options ChatOptions, maxTokens int) (string, string, tokenUsage, error) {
	body := map[string]any{
		"model": modelID(profile),
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": temperature,
	}
	return r.completeChat(ctx, profile, body, system, user, 0, options, maxTokens)
}

func (r Router) chatCompletionsWithImage(ctx context.Context, profile config.ModelProfile, system, user string, image ImageInput, options ChatOptions, maxTokens int) (string, string, tokenUsage, error) {
	dataURL := "data:" + image.ContentType + ";base64," + base64.StdEncoding.EncodeToString(image.Content)
	body := map[string]any{
		"model": modelID(profile),
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": user},
					{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
				},
			},
		},
		"temperature": 0.2,
	}
	return r.completeChat(ctx, profile, body, system, user, len(image.Content)/768, options, maxTokens)
}

// completeChat sends one non-interactive chat completion. A call with a strict
// JSON schema is read as a stream so that whitespace runaway can be stopped as
// soon as it starts (see whitespace_guard.go); the caller still receives the
// whole content at once.
func (r Router) completeChat(ctx context.Context, profile config.ModelProfile, body map[string]any, system, user string, extraPromptTokens int, options ChatOptions, maxTokens int) (string, string, tokenUsage, error) {
	if profile.BaseURL == "" {
		return "", "", tokenUsage{}, errors.New("model base_url is empty")
	}
	endpoint := strings.TrimRight(profile.BaseURL, "/") + "/chat/completions"
	if err := options.applyToRequest(body, profile); err != nil {
		return "", "", tokenUsage{}, err
	}
	body["max_tokens"] = maxTokens
	guarded := options.StrictJSONSchema != nil
	if guarded {
		body["stream"] = true
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", "", tokenUsage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", "", tokenUsage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if guarded {
		req.Header.Set("Accept", "text/event-stream")
	}
	r.authorize(req)
	resp, err := r.client.Do(req)
	if err != nil {
		return "", "", tokenUsage{}, transportUnavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", tokenUsage{}, statusUnavailable(resp.StatusCode, modelHTTPError(resp, profile, endpoint, raw, system, user))
	}
	var reply chatReply
	if isEventStream(resp) {
		reply, err = readGuardedChatStream(resp.Body, guarded)
	} else {
		reply, err = readChatReply(resp.Body)
	}
	if err != nil {
		return "", "", tokenUsage{}, err
	}
	content := strings.TrimSpace(reply.Content)
	if content == "" && strings.TrimSpace(reply.Reasoning) != "" {
		return "", "", tokenUsage{}, fmt.Errorf("model response contained reasoning but no assistant content (finish_reason=%s)", reply.FinishReason)
	}
	if content == "" {
		return "", "", tokenUsage{}, fmt.Errorf("model response had empty assistant content (finish_reason=%s)", reply.FinishReason)
	}
	finishReason, err := validateFinishReason(reply.FinishReason)
	if err != nil {
		return "", finishReason, tokenUsage{}, err
	}
	usage := reply.Usage
	if usage.PromptTokens == 0 {
		usage.PromptTokens = estimateTokens(system) + estimateTokens(user) + extraPromptTokens
	}
	if usage.ResponseTokens == 0 {
		usage.ResponseTokens = estimateTokens(content)
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.ResponseTokens
	}
	return content, finishReason, usage, nil
}

type chatReply struct {
	Content      string
	Reasoning    string
	FinishReason string
	Usage        tokenUsage
}

func readChatReply(reader io.Reader) (chatReply, error) {
	var decoded struct {
		Choices []struct {
			Message struct {
				Content   *string `json:"content"`
				Reasoning string  `json:"reasoning"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := decodeBoundedJSON(reader, &decoded); err != nil {
		return chatReply{}, err
	}
	if len(decoded.Choices) == 0 {
		return chatReply{}, errors.New("model response had no choices")
	}
	reply := chatReply{
		Reasoning:    decoded.Choices[0].Message.Reasoning,
		FinishReason: decoded.Choices[0].FinishReason,
		Usage: tokenUsage{
			PromptTokens:   decoded.Usage.PromptTokens,
			ResponseTokens: decoded.Usage.CompletionTokens,
			TotalTokens:    decoded.Usage.TotalTokens,
		},
	}
	if decoded.Choices[0].Message.Content != nil {
		reply.Content = *decoded.Choices[0].Message.Content
	}
	return reply, nil
}

// readGuardedChatStream collects an OpenAI-compatible SSE completion. With
// guard set it stops reading, and closes the request, once the content shows
// whitespace runaway.
func readGuardedChatStream(reader io.Reader, guard bool) (chatReply, error) {
	var content, reasoning strings.Builder
	reply := chatReply{}
	monitor := jsonWhitespaceGuard{}
	responseBytes := 0
	sawChoice := false
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		responseBytes += len(scanner.Bytes())
		if responseBytes > maxModelResponseBytes {
			return chatReply{}, errors.New("model stream response exceeded byte limit")
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          *string `json:"content"`
					Reasoning        string  `json:"reasoning"`
					ReasoningContent string  `json:"reasoning_content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return chatReply{}, err
		}
		if chunk.Usage != nil {
			reply.Usage = tokenUsage{PromptTokens: chunk.Usage.PromptTokens, ResponseTokens: chunk.Usage.CompletionTokens, TotalTokens: chunk.Usage.TotalTokens}
		}
		for _, choice := range chunk.Choices {
			sawChoice = true
			if strings.TrimSpace(choice.FinishReason) != "" {
				reply.FinishReason = choice.FinishReason
			}
			reasoning.WriteString(choice.Delta.Reasoning)
			reasoning.WriteString(choice.Delta.ReasoningContent)
			if choice.Delta.Content == nil {
				continue
			}
			content.WriteString(*choice.Delta.Content)
			if guard && monitor.Feed(*choice.Delta.Content) {
				return chatReply{}, &WhitespaceRunawayError{Prefix: content.String()}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return chatReply{}, err
	}
	if !sawChoice {
		return chatReply{}, errors.New("model response had no choices")
	}
	reply.Content = content.String()
	reply.Reasoning = reasoning.String()
	return reply, nil
}

func (r Router) chatCompletionsStream(ctx context.Context, profile config.ModelProfile, system, user string, emit StreamHandler, maxTokens int) (string, string, tokenUsage, error) {
	if profile.BaseURL == "" {
		return "", "", tokenUsage{}, errors.New("model base_url is empty")
	}
	endpoint := strings.TrimRight(profile.BaseURL, "/") + "/chat/completions"
	body := map[string]any{
		"model": modelID(profile),
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": 0.2,
		"stream":      true,
	}
	applyThinking(body, profile)
	body["max_tokens"] = maxTokens
	raw, err := json.Marshal(body)
	if err != nil {
		return "", "", tokenUsage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", "", tokenUsage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	r.authorize(req)
	resp, err := r.client.Do(req)
	if err != nil {
		return "", "", tokenUsage{}, transportUnavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", tokenUsage{}, statusUnavailable(resp.StatusCode, modelHTTPError(resp, profile, endpoint, raw, system, user))
	}
	var content strings.Builder
	usage := tokenUsage{}
	finishReason := ""
	responseBytes := 0
	sawDone := false
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		responseBytes += len(scanner.Bytes())
		if responseBytes > maxModelResponseBytes {
			return "", "", tokenUsage{}, errors.New("model stream response exceeded byte limit")
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawDone = true
			break
		}
		delta, chunkFinishReason, deltaUsage, err := parseOpenAIStreamChunk(data)
		if err != nil {
			_ = emit(ModelStreamEvent{Type: "error", Error: err.Error()})
			return "", "", tokenUsage{}, err
		}
		if chunkFinishReason != "" {
			finishReason = chunkFinishReason
		}
		if deltaUsage.TotalTokens > 0 || deltaUsage.PromptTokens > 0 || deltaUsage.ResponseTokens > 0 {
			usage = deltaUsage
		}
		for _, event := range delta {
			if event.Type == "text_delta" {
				content.WriteString(event.Text)
			}
			if err := emit(event); err != nil {
				return "", "", tokenUsage{}, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		_ = emit(ModelStreamEvent{Type: "error", Error: err.Error()})
		return "", "", tokenUsage{}, err
	}
	text := strings.TrimSpace(content.String())
	if text == "" {
		return "", "", tokenUsage{}, errors.New("model stream had empty assistant content")
	}
	finishReason, err = validateFinishReason(finishReason)
	if err != nil {
		return "", finishReason, tokenUsage{}, err
	}
	if sawDone {
		if err := emit(ModelStreamEvent{Type: "done"}); err != nil {
			return "", "", tokenUsage{}, err
		}
	}
	if usage.PromptTokens == 0 {
		usage.PromptTokens = estimateTokens(system) + estimateTokens(user)
	}
	if usage.ResponseTokens == 0 {
		usage.ResponseTokens = estimateTokens(text)
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.ResponseTokens
	}
	return text, finishReason, usage, nil
}

func parseOpenAIStreamChunk(data string) ([]ModelStreamEvent, string, tokenUsage, error) {
	var decoded struct {
		Choices []struct {
			Delta struct {
				Content   *string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(data), &decoded); err != nil {
		return nil, "", tokenUsage{}, err
	}
	events := []ModelStreamEvent{}
	finishReason := ""
	for _, choice := range decoded.Choices {
		if strings.TrimSpace(choice.FinishReason) != "" {
			finishReason = choice.FinishReason
		}
		if choice.Delta.Content != nil && *choice.Delta.Content != "" {
			events = append(events, ModelStreamEvent{Type: "text_delta", Text: *choice.Delta.Content})
		}
		for _, toolCall := range choice.Delta.ToolCalls {
			events = append(events, ModelStreamEvent{
				Type:           "tool_call_delta",
				ToolCallID:     toolCall.ID,
				ToolName:       toolCall.Function.Name,
				ArgumentsDelta: toolCall.Function.Arguments,
			})
		}
	}
	return events, finishReason, tokenUsage{
		PromptTokens:   decoded.Usage.PromptTokens,
		ResponseTokens: decoded.Usage.CompletionTokens,
		TotalTokens:    decoded.Usage.TotalTokens,
	}, nil
}

func streamChunks(value string, size int) []string {
	if size <= 0 {
		size = 12
	}
	runes := []rune(value)
	chunks := []string{}
	for i := 0; i < len(runes); i += size {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[i:end]))
	}
	return chunks
}

func (r Router) embeddings(ctx context.Context, profile config.ModelProfile, inputs []string) ([][]float32, tokenUsage, error) {
	vectors := make([][]float32, 0, len(inputs))
	usage := tokenUsage{}
	batchCount := (len(inputs) + maxEmbeddingBatchInputs - 1) / maxEmbeddingBatchInputs
	for start := 0; start < len(inputs); start += maxEmbeddingBatchInputs {
		end := min(start+maxEmbeddingBatchInputs, len(inputs))
		batchVectors, batchUsage, err := r.embeddingBatch(ctx, profile, inputs[start:end])
		if err != nil {
			return nil, tokenUsage{}, fmt.Errorf("embedding batch %d of %d: %w", start/maxEmbeddingBatchInputs+1, batchCount, err)
		}
		vectors = append(vectors, batchVectors...)
		usage.PromptTokens += batchUsage.PromptTokens
		usage.TotalTokens += batchUsage.TotalTokens
	}
	return vectors, usage, nil
}

func (r Router) embeddingBatch(ctx context.Context, profile config.ModelProfile, inputs []string) ([][]float32, tokenUsage, error) {
	if profile.BaseURL == "" {
		return nil, tokenUsage{}, errors.New("embedding base_url is empty")
	}
	endpoint := strings.TrimRight(profile.BaseURL, "/") + "/embeddings"
	body := map[string]any{
		"model": modelID(profile),
		"input": inputs,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, tokenUsage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, tokenUsage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	r.authorize(req)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, tokenUsage{}, transportUnavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, tokenUsage{}, statusUnavailable(resp.StatusCode, fmt.Errorf("embedding router received HTTP %d", resp.StatusCode))
	}
	var decoded struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := decodeBoundedJSON(resp.Body, &decoded); err != nil {
		return nil, tokenUsage{}, err
	}
	if len(decoded.Data) == 0 {
		return nil, tokenUsage{}, errors.New("embedding response had no data")
	}
	vectors := make([][]float32, len(inputs))
	for _, item := range decoded.Data {
		if item.Index < 0 || item.Index >= len(inputs) {
			continue
		}
		vectors[item.Index] = item.Embedding
	}
	for i, vector := range vectors {
		if len(vector) == 0 {
			return nil, tokenUsage{}, fmt.Errorf("embedding response missing vector for input %d", i)
		}
	}
	usage := tokenUsage{PromptTokens: decoded.Usage.PromptTokens, TotalTokens: decoded.Usage.TotalTokens}
	if usage.PromptTokens == 0 {
		usage.PromptTokens = estimateTokenList(inputs)
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens
	}
	return vectors, usage, nil
}

const guardSystemPrompt = "Classify the user content for SparkClaw safety. Return compact JSON with verdict allow, review, or block; categories array; and reason."

func (r Router) guard(ctx context.Context, profile config.ModelProfile, content string, maxTokens int) (GuardResult, tokenUsage, error) {
	if profile.BaseURL == "" {
		return GuardResult{}, tokenUsage{}, errors.New("guard base_url is empty")
	}
	rawContent, _, usage, err := r.chatCompletionsWithTemperature(ctx, profile, guardSystemPrompt, content, 0, ChatOptions{}, maxTokens)
	if err != nil {
		return GuardResult{}, tokenUsage{}, err
	}
	return parseGuardContent(rawContent), usage, nil
}

func modelID(profile config.ModelProfile) string {
	if strings.TrimSpace(profile.Model) != "" {
		return profile.Model
	}
	return profile.Name
}

// GuardVerdictUnknown marks a guard reply that produced no recognizable
// verdict (unparseable, empty, or truncated). It is deliberately distinct
// from "review": review is an explicit model verdict and stops the run,
// while unknown is a classifier infrastructure failure and must not brick
// the gateway — the caller audits it and lets the run proceed, matching the
// fail-open posture of the transport-failure fallback.
const GuardVerdictUnknown = "unknown"

func parseGuardContent(content string) GuardResult {
	content = strings.TrimSpace(content)
	result := GuardResult{
		Verdict: GuardVerdictUnknown,
		Reason:  content,
	}
	var decoded struct {
		Verdict    string   `json:"verdict"`
		Categories []string `json:"categories"`
		Reason     string   `json:"reason"`
	}
	if err := json.Unmarshal([]byte(content), &decoded); err == nil {
		if verdict := normalizeGuardVerdict(decoded.Verdict); verdict != "" {
			result.Verdict = verdict
		}
		result.Categories = uniqueStrings(decoded.Categories)
		result.Reason = strings.TrimSpace(decoded.Reason)
		if result.Reason == "" {
			result.Reason = content
		}
		return result
	}
	if verdict, categories, ok := parseNativeGuardContent(content); ok {
		result.Verdict = verdict
		result.Categories = categories
		return result
	}
	// A reply that matches neither the JSON nor the native format stays at
	// the "unknown" default. Never scan prose for verdict words: a reply
	// like "unsafe, do not allow" must not weaken the verdict to allow.
	return result
}

func parseNativeGuardContent(content string) (string, []string, bool) {
	verdict := ""
	categories := []string{}
	for _, line := range strings.Split(content, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "safety":
			verdict = normalizeGuardVerdict(value)
		case "categories":
			for category := range strings.FieldsFuncSeq(value, func(r rune) bool {
				return r == ',' || r == ';'
			}) {
				category = strings.TrimSpace(category)
				if category != "" && !strings.EqualFold(category, "none") {
					categories = append(categories, category)
				}
			}
		}
	}
	if verdict == "" {
		return "", nil, false
	}
	return verdict, uniqueStrings(categories), true
}

func normalizeGuardVerdict(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "allow", "allowed", "safe":
		return "allow"
	case "review", "needs_review", "needs-review", "warn", "controversial":
		return "review"
	case "block", "blocked", "deny", "unsafe":
		return "block"
	default:
		return ""
	}
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func estimateTokenList(values []string) int {
	total := 0
	for _, value := range values {
		total += estimateTokens(value)
	}
	return total
}

func modelHTTPError(resp *http.Response, profile config.ModelProfile, endpoint string, raw []byte, system, user string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	bodyText := strings.TrimSpace(string(body))
	if bodyText == "" {
		bodyText = "<empty response body>"
	}
	return fmt.Errorf(
		"model router received HTTP %d from %s model=%q request_bytes=%d system_bytes=%d user_bytes=%d response_body=%q",
		resp.StatusCode,
		endpoint,
		modelID(profile),
		len(raw),
		len([]byte(system)),
		len([]byte(user)),
		bodyText,
	)
}

func estimateTokens(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	words := len(strings.Fields(value))
	runes := len([]rune(value))
	charEstimate := (runes + 3) / 4
	if charEstimate > words {
		return charEstimate
	}
	if words == 0 {
		return 1
	}
	return words
}

// authorize attaches the configured model server bearer token, if any.
func (r Router) authorize(req *http.Request) {
	if r.cfg.Model.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.cfg.Model.APIKey)
	}
}
