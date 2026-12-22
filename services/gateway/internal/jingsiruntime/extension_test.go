package jingsiruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// stepExecutor runs one function per step and records what it was asked.
type stepExecutor struct {
	mu        sync.Mutex
	execute   func(context.Context, ExecutionInput) (ExecutionOutput, error)
	resolve   func(context.Context, ExecutionInput, ApprovalDecision) (ExecutionOutput, error)
	cleanup   func(string) error
	inputs    []ExecutionInput
	decisions []ApprovalDecision
	discarded []string
}

func (e *stepExecutor) Execute(ctx context.Context, input ExecutionInput) (ExecutionOutput, error) {
	e.mu.Lock()
	e.inputs = append(e.inputs, input)
	e.mu.Unlock()
	return e.execute(ctx, input)
}

func (e *stepExecutor) ResolveExecutionApproval(ctx context.Context, input ExecutionInput, decision ApprovalDecision) (ExecutionOutput, error) {
	e.mu.Lock()
	e.decisions = append(e.decisions, decision)
	e.mu.Unlock()
	return e.resolve(ctx, input, decision)
}

func (e *stepExecutor) DiscardExecution(_ context.Context, executionID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.discarded = append(e.discarded, executionID)
	return nil
}

func (e *stepExecutor) CleanupExecution(_ context.Context, executionID string) error {
	if e.cleanup == nil {
		return nil
	}
	return e.cleanup(executionID)
}

func (e *stepExecutor) decisionCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.decisions)
}

func waitsFor(ids ...string) func(context.Context, ExecutionInput) (ExecutionOutput, error) {
	return func(context.Context, ExecutionInput) (ExecutionOutput, error) { return pendingOutput(ids...), nil }
}

func pendingOutput(ids ...string) ExecutionOutput {
	output := ExecutionOutput{State: "approval_required"}
	for _, id := range ids {
		output.Approvals = append(output.Approvals, Approval{
			ID: id, Title: "Edit note.md", Risk: "workspace_write", Status: "pending", ToolName: "files.write",
			CreatedAt: time.Now().UTC(), Detail: json.RawMessage(`{"arguments":{"path":"note.md"}}`),
		})
	}
	return output
}

func succeed(context.Context, ExecutionInput, ApprovalDecision) (ExecutionOutput, error) {
	return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
}

type runtimeFixture struct {
	*testing.T
	provider *Provider
	url      string
	id       string
}

func startFixture(t *testing.T, dir string, executor Executor) *runtimeFixture {
	t.Helper()
	provider := newTestProvider(t, dir, executor)
	ctx, cancel := context.WithCancel(t.Context())
	provider.Start(ctx)
	server := httptest.NewServer(provider)
	t.Cleanup(func() {
		server.Close()
		stopProvider(t, provider, cancel)
	})
	return &runtimeFixture{T: t, provider: provider, url: server.URL}
}

func extendedRequest(capabilities ...string) SubmitRequest {
	request := submitRequest("request_extended", "Do the task.")
	request.Payload.Capabilities = capabilities
	return request
}

func (f *runtimeFixture) submit(request SubmitRequest) map[string]any {
	f.Helper()
	response := callRuntime(f.T, f.url+"/v1/executions:submit", request, request.Payload.RequestKey)
	if response.StatusCode != http.StatusAccepted {
		f.Fatalf("submit = %d %s", response.StatusCode, response.Raw)
	}
	f.id = nestedString(f.T, response.Body, "payload", "execution", "execution_id")
	return nestedValue(f.T, response.Body, "payload").(map[string]any)
}

func (f *runtimeFixture) wait(state string) map[string]any {
	f.Helper()
	waitForState(f.T, f.url, f.id, state)
	response := callRuntime(f.T, f.url+"/v1/executions:status", executionStatusRequest(f.id), "")
	return nestedValue(f.T, response.Body, "payload").(map[string]any)
}

func (f *runtimeFixture) events() []ExecutionEvent {
	f.Helper()
	var events []ExecutionEvent
	for cursor := uint64(0); ; {
		request := executionEventsRequest(f.id)
		request.Payload.AfterSequence, request.Payload.Limit = cursor, 100
		response := callRuntime(f.T, f.url+"/v1/execution-events:list", request, "")
		if response.StatusCode != http.StatusOK || len(response.Raw) > 131072 {
			f.Fatalf("events = %d, %d bytes", response.StatusCode, len(response.Raw))
		}
		var page struct {
			Payload struct {
				Events []ExecutionEvent `json:"events"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(response.Raw), &page); err != nil {
			f.Fatal(err)
		}
		if len(page.Payload.Events) == 0 {
			return events
		}
		for _, event := range page.Payload.Events {
			if event.Sequence != cursor+1 {
				f.Fatalf("sequence %d follows %d", event.Sequence, cursor)
			}
			cursor = event.Sequence
		}
		events = append(events, page.Payload.Events...)
	}
}

func eventTypes(events []ExecutionEvent) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.Type)
	}
	return types
}

// receivedText is the text a consumer holds after applying every delta.
func receivedText(events []ExecutionEvent) string {
	text := ""
	for _, event := range events {
		if event.Type == "delta" {
			if event.Reset {
				text = ""
			}
			text += event.Text
		}
	}
	return text
}

func (f *runtimeFixture) resolve(approvalID, key, decision, inputs string) runtimeResponse {
	f.Helper()
	request := ApprovalResolveRequest{
		Protocol: Protocol, Kind: "execution.approval.resolve.request", RequestID: "request_resolve", Authorization: authorization(),
	}
	request.Payload.ExecutionID, request.Payload.ApprovalID = f.id, approvalID
	request.Payload.IdempotencyKey, request.Payload.Decision = key, decision
	if inputs != "" {
		request.Payload.Inputs = json.RawMessage(inputs)
	}
	return callRuntime(f.T, f.url+"/v1/execution-approvals:resolve", request, key)
}

func (f *runtimeFixture) expectProblem(response runtimeResponse, status int, code string) {
	f.Helper()
	if response.StatusCode != status || !strings.Contains(response.Raw, `"`+code+`"`) {
		f.Fatalf("response = %d %s, want %d %s", response.StatusCode, response.Raw, status, code)
	}
}

// A request without the new fields sees none of the new surface, whatever the
// executor does.
func TestPlainV1ExecutionIsUnchanged(t *testing.T) {
	for _, test := range []struct{ output, state string }{
		{"succeeded", "succeeded"}, {"approval_required", "approval_required"}, {"clarification_required", "failed"},
	} {
		t.Run(test.output, func(t *testing.T) {
			executor := &stepExecutor{execute: func(_ context.Context, input ExecutionInput) (ExecutionOutput, error) {
				if input.Emit != nil || input.Interactive || input.Context != nil {
					t.Errorf("plain input carries extensions: %#v", input)
				}
				output := pendingOutput("approval_1")
				output.State, output.Summary, output.SummaryCode = test.output, "Which file?", "some_code"
				return output, nil
			}}
			f := startFixture(t, t.TempDir(), executor)
			accepted := f.submit(submitRequest("request_plain", "Do the task."))
			status := f.wait(test.state)
			events := f.events()
			raw, err := json.Marshal([]any{accepted, status, events})
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"capabilities", "approvals", "approval_id", "clarification", "some_code", `"text"`, "tool_name"} {
				if strings.Contains(string(raw), field) {
					t.Fatalf("v1 output contains %s: %s", field, raw)
				}
			}
			if want := []string{"execution.accepted", "execution.queued", "execution.running", "execution." + test.state}; !slices.Equal(eventTypes(events), want) {
				t.Fatalf("events = %v, want %v", eventTypes(events), want)
			}
			if test.state == "approval_required" {
				f.expectProblem(f.resolve("approval_1", "resolve_1", "approve", ""), http.StatusNotFound, "not_found")
			}
		})
	}
}

func TestSemanticHashOfPlainSubmitIgnoresExtensionFields(t *testing.T) {
	raw, err := json.Marshal(submitRequest("request_plain", "Do the task.").Payload)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "context_package") || strings.Contains(string(raw), "capabilities") {
		t.Fatalf("absent extensions change the hashed payload: %s", raw)
	}
}

func TestContextPackageReachesTheExecutorWithoutMemory(t *testing.T) {
	executor := &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	request := extendedRequest("delta", "future.capability")
	request.Payload.MemoryContext = &MemoryContext{Summary: "Prefers short answers.", Confidence: 0.5, MemoryRefs: []OpaqueRef{}}
	request.Payload.ContextPackage = &ContextPackage{
		RecentMessages: []ContextMessage{{Role: "user", Content: "My report is report.md", At: time.Now().UTC()}},
		Attachments:    []ContextAttachment{{ObjectRef: "ws_abc", Name: "report.md", MediaType: "text/markdown"}},
		ClientTimezone: "Asia/Shanghai", SessionRef: "session_ref_1",
	}
	accepted := f.submit(request)
	if got := accepted["capabilities"]; len(got.([]any)) != 1 || got.([]any)[0] != "delta" {
		t.Fatalf("accepted capabilities = %v", got)
	}
	f.wait("succeeded")
	got := executor.inputs[0].Context
	if got == nil || len(got.RecentMessages) != 1 || got.RecentMessages[0].Content != "My report is report.md" ||
		got.Attachments[0].ObjectRef != "ws_abc" || got.ClientTimezone != "Asia/Shanghai" || got.SessionRef != "session_ref_1" {
		t.Fatalf("executor context = %#v", got)
	}
	replay := f.submit(request)
	if replay["capabilities"] == nil || len(executor.inputs) != 1 {
		t.Fatalf("replay = %v, executions = %d", replay, len(executor.inputs))
	}
}

func TestContextPackageBounds(t *testing.T) {
	now := time.Now().UTC()
	message := ContextMessage{Role: "user", Content: "hello", At: now}
	repeat := func(count int) []ContextMessage {
		messages := make([]ContextMessage, count)
		for index := range messages {
			messages[index] = message
		}
		return messages
	}
	for name, test := range map[string]struct {
		change func(*SubmitPayload)
		valid  bool
	}{
		"empty package": {func(p *SubmitPayload) { p.ContextPackage = &ContextPackage{} }, true},
		"64 messages":   {func(p *SubmitPayload) { p.ContextPackage = &ContextPackage{RecentMessages: repeat(64)} }, true},
		"65 messages":   {func(p *SubmitPayload) { p.ContextPackage = &ContextPackage{RecentMessages: repeat(65)} }, false},
		"system role": {func(p *SubmitPayload) {
			p.ContextPackage = &ContextPackage{RecentMessages: []ContextMessage{{Role: "system", Content: "x", At: now}}}
		}, false},
		"message without time": {func(p *SubmitPayload) {
			p.ContextPackage = &ContextPackage{RecentMessages: []ContextMessage{{Role: "user", Content: "x"}}}
		}, false},
		"blank message": {func(p *SubmitPayload) {
			p.ContextPackage = &ContextPackage{RecentMessages: []ContextMessage{{Role: "user", Content: " ", At: now}}}
		}, false},
		"long message": {func(p *SubmitPayload) {
			p.ContextPackage = &ContextPackage{RecentMessages: []ContextMessage{{Role: "user", Content: strings.Repeat("字", 16385), At: now}}}
		}, false},
		"six attachments": {func(p *SubmitPayload) {
			p.ContextPackage = &ContextPackage{Attachments: slices.Repeat([]ContextAttachment{{ObjectRef: "ws_a"}}, 6)}
		}, false},
		"no object ref": {func(p *SubmitPayload) {
			p.ContextPackage = &ContextPackage{Attachments: []ContextAttachment{{Name: "a"}}}
		}, false},
		"unknown timezone":      {func(p *SubmitPayload) { p.ContextPackage = &ContextPackage{ClientTimezone: "Mars/Base"} }, false},
		"host timezone":         {func(p *SubmitPayload) { p.ContextPackage = &ContextPackage{ClientTimezone: "Local"} }, false},
		"repeated capability":   {func(p *SubmitPayload) { p.Capabilities = []string{"delta", "delta"} }, false},
		"memory without refs":   {func(p *SubmitPayload) { p.MemoryContext.MemoryRefs = nil }, false},
		"no memory, no package": {func(p *SubmitPayload) { p.MemoryContext = nil }, true},
	} {
		t.Run(name, func(t *testing.T) {
			request := submitRequest("request_bounds", "Do the task.")
			test.change(&request.Payload)
			if err := validateSubmitRequest(request); (err == nil) != test.valid {
				t.Fatalf("validateSubmitRequest() = %v, want valid=%v", err, test.valid)
			}
		})
	}
}

func TestStreamedTextAndProgressEvents(t *testing.T) {
	executor := &stepExecutor{execute: func(_ context.Context, input ExecutionInput) (ExecutionOutput, error) {
		input.Emit(StreamUpdate{Reset: true})
		input.Emit(StreamUpdate{Text: "draft "})
		input.Emit(StreamUpdate{ToolName: "files.read", ToolStatus: "started"})
		input.Emit(StreamUpdate{ToolName: "files.read", ToolStatus: "started"})
		input.Emit(StreamUpdate{ToolName: "files.read", ToolStatus: "completed"})
		input.Emit(StreamUpdate{Reset: true})
		input.Emit(StreamUpdate{Text: "final "})
		input.Emit(StreamUpdate{Text: "答案"})
		return ExecutionOutput{State: "succeeded", Summary: "final 答案"}, nil
	}}
	dir := t.TempDir()
	f := startFixture(t, dir, executor)
	f.submit(extendedRequest("delta", "progress"))
	f.wait("succeeded")
	events := f.events()
	want := []string{"execution.accepted", "execution.queued", "execution.running", "delta", "progress", "progress", "delta", "execution.succeeded"}
	if !slices.Equal(eventTypes(events), want) {
		t.Fatalf("events = %v, want %v", eventTypes(events), want)
	}
	if receivedText(events) != "final 答案" || events[4].ToolStatus != "started" || events[5].ToolStatus != "completed" || events[4].ToolName != "files.read" {
		t.Fatalf("stream events = %#v", events)
	}
	// Events survive a restart under the same cursors.
	restarted := startFixture(t, dir, executor)
	restarted.id = f.id
	if after := restarted.events(); !slices.Equal(eventTypes(after), want) || receivedText(after) != "final 答案" {
		t.Fatalf("events after restart = %v", eventTypes(after))
	}
}

func TestOnlyDeclaredStreamEventsAppear(t *testing.T) {
	executor := &stepExecutor{execute: func(_ context.Context, input ExecutionInput) (ExecutionOutput, error) {
		input.Emit(StreamUpdate{Text: "text"})
		input.Emit(StreamUpdate{ToolName: "files.read", ToolStatus: "started"})
		return ExecutionOutput{State: "succeeded", Summary: "text"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("progress"))
	f.wait("succeeded")
	if types := eventTypes(f.events()); slices.Contains(types, "delta") || !slices.Contains(types, "progress") {
		t.Fatalf("events = %v", types)
	}
}

func TestStreamIsVisibleWhileRunning(t *testing.T) {
	release := make(chan struct{})
	executor := &stepExecutor{execute: func(_ context.Context, input ExecutionInput) (ExecutionOutput, error) {
		input.Emit(StreamUpdate{Text: "partial"})
		<-release
		return ExecutionOutput{State: "succeeded", Summary: "partial"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("delta"))
	deadline := time.Now().Add(3 * time.Second)
	for receivedText(f.events()) != "partial" {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("text was not visible before the execution ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	f.wait("succeeded")
}

func TestStreamedTextIsABoundedPrefix(t *testing.T) {
	long := strings.Repeat("<字>", 20000)
	executor := &stepExecutor{execute: func(_ context.Context, input ExecutionInput) (ExecutionOutput, error) {
		input.Emit(StreamUpdate{Text: long})
		input.Emit(StreamUpdate{Text: "more"})
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	request := extendedRequest("delta")
	request.Payload.Budget.MaxOutputBytes = 9000
	f.submit(request)
	f.wait("succeeded")
	text := receivedText(f.events())
	if len(text) > 9000 || len(text) < 8996 || !strings.HasPrefix(long, text) {
		t.Fatalf("streamed %d bytes, not a bounded prefix", len(text))
	}
}

func TestStreamEventsStopAtTheirCount(t *testing.T) {
	release := make(chan struct{})
	executor := &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		<-release
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("delta", "progress"))
	f.wait("running")
	f.provider.store.mu.Lock()
	value := f.provider.store.byExecution[f.id]
	base := len(value.Events)
	for range maxStreamEvents - 2 {
		value.Events = append(value.Events, nextEventLocked(value, "progress"))
	}
	stream := newEventStream(f.provider, value)
	f.provider.store.mu.Unlock()
	for index := range 10 {
		stream.update(StreamUpdate{ToolName: "files.read", ToolStatus: []string{"started", "completed"}[index%2]})
	}
	stream.update(StreamUpdate{Text: "late"})
	stream.close()
	if got := len(f.events()); got != base+maxStreamEvents {
		t.Errorf("%d events, want %d", got, base+maxStreamEvents)
	}
	close(release)
	f.wait("succeeded")
}

func TestReplacedAnswerIsWithdrawnAtTheTextLimit(t *testing.T) {
	executor := &stepExecutor{execute: func(_ context.Context, input ExecutionInput) (ExecutionOutput, error) {
		input.Emit(StreamUpdate{Text: strings.Repeat("a", 5000)})
		input.Emit(StreamUpdate{Reset: true})
		input.Emit(StreamUpdate{Text: "second answer"})
		return ExecutionOutput{State: "succeeded", Summary: "second answer"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	request := extendedRequest("delta")
	request.Payload.Budget.MaxOutputBytes = 4096
	f.submit(request)
	f.wait("succeeded")
	if text := receivedText(f.events()); text != "" {
		t.Fatalf("a replaced answer remains: %d bytes", len(text))
	}
}

func TestClarificationIsItsOwnTerminalState(t *testing.T) {
	executor := &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "clarification_required", Summary: "Which report?"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("clarification"))
	status := f.wait("clarification_required")
	if nestedString(t, status, "clarification", "question") != "Which report?" || nestedString(t, status, "result", "outcome") != "clarification_required" {
		t.Fatalf("status = %v", status)
	}
	events := f.events()
	last := events[len(events)-1]
	if last.Type != "execution.clarification_required" || last.Clarification == nil || last.Clarification.Question != "Which report?" {
		t.Fatalf("last event = %#v", last)
	}
}

func TestApprovalResolveContinuesToTheFinalState(t *testing.T) {
	executor := &stepExecutor{execute: waitsFor("approval_1")}
	executor.resolve = func(_ context.Context, input ExecutionInput, decision ApprovalDecision) (ExecutionOutput, error) {
		if !input.Interactive || !decision.Approve || string(decision.Inputs) != `{"a":1,"digest":"d"}` {
			t.Errorf("decision = %#v", decision)
		}
		input.Emit(StreamUpdate{Text: "done"})
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("approval", "delta"))
	status := f.wait("approval_required")
	item := nestedSlice(t, status, "approvals")[0].(map[string]any)
	if item["id"] != "approval_1" || item["title"] != "Edit note.md" || item["detail"] == nil {
		t.Fatalf("approval = %v", item)
	}

	response := f.resolve("approval_1", "resolve_1", "approve", `{"digest":"d", "a":1}`)
	if response.StatusCode != http.StatusOK || nestedString(t, response.Body, "kind") != "execution.approval.resolve.result" ||
		nestedString(t, response.Body, "payload", "state") != "running" || nestedBool(t, response.Body, "payload", "replayed") {
		t.Fatalf("resolve = %d %s", response.StatusCode, response.Raw)
	}
	f.wait("succeeded")
	replay := f.resolve("approval_1", "resolve_1", "approve", `{"a":1,"digest":"d"}`)
	if replay.StatusCode != http.StatusOK || !nestedBool(t, replay.Body, "payload", "replayed") || nestedString(t, replay.Body, "payload", "state") != "succeeded" {
		t.Fatalf("replay = %d %s", replay.StatusCode, replay.Raw)
	}
	f.expectProblem(f.resolve("approval_1", "resolve_1", "reject", ""), http.StatusConflict, "idempotency_conflict")
	f.expectProblem(f.resolve("approval_1", "resolve_2", "approve", ""), http.StatusConflict, "approval_not_pending")
	if executor.decisionCount() != 1 {
		t.Fatalf("decision applied %d times", executor.decisionCount())
	}
	events := f.events()
	want := []string{"execution.accepted", "execution.queued", "execution.running", "execution.approval_required", "approval.resolved", "delta", "execution.succeeded"}
	if !slices.Equal(eventTypes(events), want) {
		t.Fatalf("events = %v, want %v", eventTypes(events), want)
	}
	if events[3].Approvals[0].ID != "approval_1" || events[4].ApprovalID != "approval_1" || events[4].Decision != "approve" {
		t.Fatalf("approval events = %#v", events[3:5])
	}
}

func TestApprovalResolveRefusals(t *testing.T) {
	f := startFixture(t, t.TempDir(), &stepExecutor{execute: waitsFor("approval_1"), resolve: succeed})
	f.submit(extendedRequest("approval"))
	f.wait("approval_required")
	f.expectProblem(f.resolve("approval_other", "resolve_1", "approve", ""), http.StatusNotFound, "not_found")
	f.expectProblem(f.resolve("approval_1", "resolve_1", "maybe", ""), http.StatusBadRequest, "invalid_request")
	f.expectProblem(f.resolve("approval_1", "resolve_1", "approve", `[1]`), http.StatusBadRequest, "invalid_request")
	request := ApprovalResolveRequest{Protocol: Protocol, Kind: "execution.approval.resolve.request", RequestID: "request_other", Authorization: authorization()}
	request.Authorization.Grant.ID = "grant_other"
	request.Payload.ExecutionID, request.Payload.ApprovalID, request.Payload.IdempotencyKey, request.Payload.Decision = f.id, "approval_1", "resolve_1", "approve"
	f.expectProblem(callRuntime(t, f.url+"/v1/execution-approvals:resolve", request, ""), http.StatusNotFound, "not_found")
	request.Authorization = authorization()
	f.expectProblem(callRuntime(t, f.url+"/v1/execution-approvals:resolve", request, "another_key"), http.StatusBadRequest, "invalid_request")
	f.wait("approval_required")
}

func TestSeveralApprovalsAreAppliedOneByOne(t *testing.T) {
	first := make(chan struct{})
	executor := &stepExecutor{execute: waitsFor("approval_1", "approval_2")}
	executor.resolve = func(_ context.Context, _ ExecutionInput, decision ApprovalDecision) (ExecutionOutput, error) {
		if decision.ApprovalID == "approval_1" {
			<-first
			return pendingOutput("approval_2"), nil
		}
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("approval"))
	f.wait("approval_required")
	f.resolve("approval_1", "resolve_1", "approve", "")
	// The second decision arrives while the first is being applied.
	if response := f.resolve("approval_2", "resolve_2", "approve", ""); response.StatusCode != http.StatusOK {
		t.Fatalf("second resolve = %d %s", response.StatusCode, response.Raw)
	}
	if status := f.wait("running"); len(nestedSlice(t, status, "approvals")) != 0 {
		t.Fatalf("decided approvals are still listed: %v", status)
	}
	close(first)
	f.wait("succeeded")
	if executor.decisionCount() != 2 {
		t.Fatalf("%d decisions applied", executor.decisionCount())
	}
}

func TestRefusedInputsCanBeSubmittedAgain(t *testing.T) {
	executor := &stepExecutor{execute: waitsFor("approval_1")}
	executor.resolve = func(_ context.Context, _ ExecutionInput, decision ApprovalDecision) (ExecutionOutput, error) {
		if len(decision.Inputs) == 0 {
			output := pendingOutput("approval_1")
			output.SummaryCode = "approval_inputs_invalid"
			return output, nil
		}
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest("approval"))
	f.wait("approval_required")
	f.resolve("approval_1", "resolve_1", "approve", "")
	f.wait("approval_required")
	events := f.events()
	if last := events[len(events)-1]; last.SummaryCode != "approval_inputs_invalid" || len(last.Approvals) != 1 {
		t.Fatalf("last event = %#v", last)
	}
	f.resolve("approval_1", "resolve_2", "approve", `{"digest":"d"}`)
	f.wait("succeeded")
}

func TestAcceptedDecisionSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	first := newTestProvider(t, dir, &stepExecutor{execute: waitsFor("approval_1"), resolve: succeed})
	ctx, cancel := context.WithCancel(t.Context())
	first.Start(ctx)
	server := httptest.NewServer(first)
	f := &runtimeFixture{T: t, provider: first, url: server.URL}
	f.submit(extendedRequest("approval"))
	f.wait("approval_required")
	server.Close()
	stopProvider(t, first, cancel)

	// Record the decision as the handler does, but stop before it is applied.
	store, err := newFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	value := store.byExecution[f.id]
	value.State = "running"
	value.Resolutions = []approvalResolution{{IdempotencyKey: "resolve_1", ApprovalID: "approval_1", Decision: decisionApprove}}
	if err := store.persistLocked(value); err != nil {
		t.Fatal(err)
	}
	store.mu.Unlock()

	executor := &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		t.Error("the goal was executed again")
		return ExecutionOutput{}, nil
	}, resolve: succeed}
	restarted := startFixture(t, dir, executor)
	restarted.id = f.id
	restarted.wait("succeeded")
	if executor.decisionCount() != 1 {
		t.Fatalf("%d decisions applied", executor.decisionCount())
	}
}

func TestUndecidableApprovalFails(t *testing.T) {
	f := startFixture(t, t.TempDir(), &stepExecutor{execute: waitsFor()})
	f.submit(extendedRequest("approval"))
	if status := f.wait("failed"); nestedString(t, status, "result", "summary_code") != "interaction_unavailable" {
		t.Fatalf("status = %v", status)
	}
	events := f.events()
	if last := events[len(events)-1]; last.SummaryCode != "interaction_unavailable" {
		t.Fatalf("last event = %#v", last)
	}
}

func TestEndingAWaitingExecutionWithdrawsItsApprovals(t *testing.T) {
	for _, how := range []string{"cancel", "deadline", "sweep"} {
		t.Run(how, func(t *testing.T) {
			clock := &fakeClock{now: time.Now().UTC()}
			executor := &stepExecutor{execute: waitsFor("approval_1"), resolve: succeed}
			provider, err := New(Config{StateDir: t.TempDir(), BearerToken: testBearer, CallerID: "jingsi-service-v1", MaxConcurrent: 1, Now: clock.Now, Retention: 24 * time.Hour}, executor)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			provider.Start(ctx)
			server := httptest.NewServer(provider)
			defer server.Close()
			f := &runtimeFixture{T: t, provider: provider, url: server.URL}
			f.submit(extendedRequest("approval"))
			f.wait("approval_required")
			want := "canceled"
			if how == "cancel" {
				callRuntime(t, f.url+"/v1/executions:cancel", cancelRequest(f.id), "")
			} else {
				provider.store.mu.Lock()
				deadline := provider.store.byExecution[f.id].Authorization.DeadlineAt
				provider.store.mu.Unlock()
				clock.advance(deadline.Sub(clock.Now()) + time.Second)
				want = "timed_out"
				if how == "sweep" {
					provider.sweepRetention()
					provider.store.mu.Lock()
					state := provider.store.byExecution[f.id].State
					provider.store.mu.Unlock()
					if state != want {
						t.Fatalf("state after the sweep = %s", state)
					}
				}
			}
			f.wait(want)
			if response := f.resolve("approval_1", "resolve_1", "approve", ""); response.StatusCode < 400 {
				t.Fatalf("resolved after the end: %s", response.Raw)
			}
			stopProvider(t, provider, cancel)
			if !slices.Equal(executor.discarded, []string{f.id}) || executor.decisionCount() != 0 {
				t.Fatalf("discarded = %v, decisions = %d", executor.discarded, executor.decisionCount())
			}
		})
	}
}

func TestApprovalItemsStayInsideTheResponseBound(t *testing.T) {
	var values []Approval
	for index := range 40 {
		values = append(values, Approval{
			ID: "approval_" + string(rune('a'+index%26)) + string(rune('a'+index/26)), Title: strings.Repeat("<", 4000), Summary: strings.Repeat("<", 9000),
			Detail: json.RawMessage(`{"text":"` + strings.Repeat("x", 15000) + `"}`), CreatedAt: time.Now().UTC(),
		})
	}
	bounded := boundedApprovals(values)
	raw, err := json.Marshal(bounded)
	if err != nil || len(bounded) != maxPendingApprovals || len(raw) > maxEventPageBytes {
		t.Fatalf("%d items, %d bytes, %v", len(bounded), len(raw), err)
	}
	if last := bounded[len(bounded)-1]; !last.DetailTruncated || last.Title == "" {
		t.Fatalf("last item = %#v", last)
	}
}

func TestRetentionDeletesTheExecutionContentFirst(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{now: time.Now().UTC()}
	failing := true
	var cleaned []string
	executor := &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}}
	executor.cleanup = func(id string) error {
		if failing {
			return errors.New("database unavailable")
		}
		cleaned = append(cleaned, id)
		return nil
	}
	provider := newRetentionProvider(t, dir, clock, executor)
	ctx, cancel := context.WithCancel(t.Context())
	provider.Start(ctx)
	defer stopProvider(t, provider, cancel)
	server := httptest.NewServer(provider)
	defer server.Close()
	f := &runtimeFixture{T: t, provider: provider, url: server.URL}
	f.submit(submitRequest("request_retained", "Do the task."))
	f.wait("succeeded")
	provider.sweepRetention()
	if stateFiles(t, dir) != 1 {
		t.Fatal("record deleted inside the retention window")
	}
	clock.advance(31 * 24 * time.Hour)
	provider.sweepRetention()
	if stateFiles(t, dir) != 1 {
		t.Fatal("record deleted although its content remains")
	}
	failing = false
	provider.sweepRetention()
	if stateFiles(t, dir) != 0 || !slices.Equal(cleaned, []string{f.id}) {
		t.Fatalf("files = %d, cleaned = %v", stateFiles(t, dir), cleaned)
	}
}

func TestPlainRecordStaysReadableByOlderBuilds(t *testing.T) {
	dir := t.TempDir()
	f := startFixture(t, dir, &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}})
	f.submit(submitRequest("request_plain", "Do the task."))
	f.wait("succeeded")
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %v, %v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	// A plain record stays readable by a build without the extension.
	for _, field := range []string{"capabilities", "approvals", "resolutions", "resumed_at", "clarification"} {
		if strings.Contains(string(raw), field) {
			t.Fatalf("plain record contains %s", field)
		}
	}
}
