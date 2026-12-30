package jingsiruntime

import "time"

const (
	Protocol  = "jingsi-sparkclaw/v1"
	MediaType = "application/vnd.infinimesh.sparkclaw-runtime.v1+json"
)

type Authorization struct {
	SpaceID        string    `json:"space_id"`
	TaskID         string    `json:"task_id"`
	Purpose        Purpose   `json:"purpose"`
	Grant          OpaqueRef `json:"grant"`
	ToolScope      []string  `json:"tool_scope"`
	DataScope      []string  `json:"data_scope"`
	NetworkScope   []string  `json:"network_scope"`
	ApprovalPolicy string    `json:"approval_policy"`
	DeadlineAt     time.Time `json:"deadline_at"`
}

type Purpose struct {
	Name string `json:"name"`
}

type OpaqueRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type ArtifactRef struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	MediaType string `json:"media_type,omitempty"`
}

type MemoryContext struct {
	Summary    string      `json:"summary"`
	Confidence float64     `json:"confidence"`
	MemoryRefs []OpaqueRef `json:"memory_refs"`
	SourceRefs []OpaqueRef `json:"source_refs,omitempty"`
}

type Budget struct {
	MaxRuntimeMS   int64 `json:"max_runtime_ms"`
	MaxToolCalls   int   `json:"max_tool_calls"`
	MaxOutputBytes int   `json:"max_output_bytes"`
}

type SubmitPayload struct {
	RequestKey    string         `json:"request_key"`
	Goal          string         `json:"goal"`
	Target        string         `json:"target"`
	MemoryContext *MemoryContext `json:"memory_context,omitempty"`
	Budget        Budget         `json:"budget"`
	// ContextPackage and Capabilities are the app-chain additions. Both are
	// optional; a request without them is an unchanged v1 request with an
	// unchanged semantic hash.
	ContextPackage *ContextPackage `json:"context_package,omitempty"`
	Capabilities   []string        `json:"capabilities,omitempty"`
	// GoalRun is the goal this execution works on; it needs the capability of
	// the same name.
	GoalRun *GoalRunInput `json:"goal_run,omitempty"`
	// BrowserPlacement is where the execution's browser tools run; it needs
	// the capability of the same name. Absent means the backend browser.
	BrowserPlacement *BrowserPlacement `json:"browser_placement,omitempty"`
}

type SubmitRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       SubmitPayload `json:"payload"`
}

type LookupRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct {
		RequestKey string `json:"request_key"`
	} `json:"payload"`
}

type ExecutionRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct {
		ExecutionID string `json:"execution_id"`
	} `json:"payload"`
}

type CancelRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct {
		ExecutionID string `json:"execution_id"`
		ReasonCode  string `json:"reason_code"`
	} `json:"payload"`
}

type EventsRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct {
		ExecutionID   string `json:"execution_id"`
		AfterSequence uint64 `json:"after_sequence"`
		Limit         int    `json:"limit"`
	} `json:"payload"`
}

type ExecutionRef struct {
	ExecutionID string     `json:"execution_id"`
	State       string     `json:"state"`
	AcceptedAt  time.Time  `json:"accepted_at"`
	TraceRef    *OpaqueRef `json:"trace_ref,omitempty"`
}

type ExecutionEvent struct {
	Sequence    uint64       `json:"sequence"`
	EventID     string       `json:"event_id"`
	At          time.Time    `json:"at"`
	Type        string       `json:"type"`
	State       string       `json:"state,omitempty"`
	SummaryCode string       `json:"summary_code,omitempty"`
	ArtifactRef *ArtifactRef `json:"artifact_ref,omitempty"`
	TraceRef    *OpaqueRef   `json:"trace_ref,omitempty"`

	// The fields below appear only on executions that negotiated the
	// matching capability.
	Text          string         `json:"text,omitempty"`
	Reset         bool           `json:"reset,omitempty"`
	ToolName      string         `json:"tool_name,omitempty"`
	ToolStatus    string         `json:"tool_status,omitempty"`
	Approvals     []Approval     `json:"approvals,omitempty"`
	ApprovalID    string         `json:"approval_id,omitempty"`
	Decision      string         `json:"decision,omitempty"`
	Clarification *Clarification `json:"clarification,omitempty"`
}

type ExecutionResult struct {
	Outcome      string        `json:"outcome"`
	CompletedAt  time.Time     `json:"completed_at"`
	Summary      string        `json:"summary,omitempty"`
	ArtifactRefs []ArtifactRef `json:"artifact_refs"`
	TraceRef     OpaqueRef     `json:"trace_ref"`
	// SummaryCode is set only on executions that negotiated a capability.
	SummaryCode string `json:"summary_code,omitempty"`
	// ResultCard appears only on executions that negotiated result_card, and
	// only once ResultCardPending is gone.
	ResultCard        *ResultCard `json:"result_card,omitempty"`
	ResultCardPending bool        `json:"result_card_pending,omitempty"`
	// GoalRun is what a goal round changed, also when the round failed.
	GoalRun *GoalRunOutput `json:"goal_run,omitempty"`
	// Screenshot appears only on executions that negotiated result_screenshot.
	Screenshot *ResultScreenshot `json:"screenshot,omitempty"`
}

type ExecutionInput struct {
	ExecutionID   string
	Authorization Authorization
	Goal          string
	Memory        *MemoryContext
	Budget        Budget
	Context       *ContextPackage
	GoalRun       *GoalRunInput
	// Placement is where the browser tools run; nil is the backend browser.
	Placement *BrowserPlacement
	// Interactive reports that the caller negotiated approval resolution.
	Interactive bool
	// Screenshot reports that the caller shows how the page looks at the end.
	Screenshot bool
	// BrowserHandoffs reports that the caller understands the to-do of a
	// browser step the owner takes over.
	BrowserHandoffs bool
	// Emit receives streamed text and tool progress. It is nil unless the
	// caller negotiated delta or progress events.
	Emit func(StreamUpdate)
}

type ExecutionOutput struct {
	State        string
	Summary      string
	ArtifactRefs []ArtifactRef
	TraceRef     OpaqueRef
	// SummaryCode is a stable reason token for a terminal state.
	SummaryCode string
	// Approvals are the pending items of an approval_required state.
	Approvals  []Approval
	GoalRun    *GoalRunOutput
	Screenshot *ResultScreenshot
}
