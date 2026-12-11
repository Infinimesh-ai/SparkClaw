package workflowprofile

import (
	"context"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// The evidence projections a model consumer sees: what part of the
// archived evidence reached it and how complete it is.

// The coverage values of an evidence projection.
const (
	CoverageComplete    = "complete"
	CoverageBounded     = "bounded"
	CoveragePartial     = "partial"
	CoverageNotRequired = "not_required"
	CoverageUnknown     = "unknown"
)

// EvidenceProjectionConsumer is the stage that consumes a projection.
type EvidenceProjectionConsumer struct {
	WorkflowID            app.WorkflowID     `json:"workflow_id,omitempty"`
	NodeID                app.WorkflowNodeID `json:"node_id,omitempty"`
	Stage                 string             `json:"stage"`
	SemanticVariable      string             `json:"semantic_variable"`
	ConsumerSchemaVersion string             `json:"consumer_schema_version"`
}

// EvidenceProjectionCoverage is how complete a projection is for its
// consumer.
type EvidenceProjectionCoverage struct {
	Source              string   `json:"source_coverage"`
	Target              string   `json:"target_coverage"`
	Claim               string   `json:"claim_coverage"`
	Candidate           string   `json:"candidate_coverage"`
	Transition          string   `json:"transition_coverage"`
	Presentation        string   `json:"presentation_coverage"`
	CompleteForConsumer bool     `json:"complete_for_consumer"`
	Omissions           []string `json:"omissions,omitempty"`
}

// EvidenceProjectionInput is one projection to record.
type EvidenceProjectionInput struct {
	Payload                   string
	SourceEventIDs            []string
	DerivedAssertionIDs       []string
	Consumer                  EvidenceProjectionConsumer
	Coverage                  EvidenceProjectionCoverage
	ArchivedBytes             int
	RuntimeBindingManifestRef string
	CandidateCount            int
	SelectedItemCount         int
	RepairAttempt             int
	ValidationErrorCodes      []string
	Reused                    bool
	ModelOperation            string
	Step                      int
}

// FinalEvidenceProjection is the evidence a workflow's final answer is
// written from.
type FinalEvidenceProjection struct {
	Evidence                  []string
	SourceEventIDs            []string
	DerivedAssertionIDs       []string
	ArchivedBytes             int
	Coverage                  EvidenceProjectionCoverage
	RuntimeBindingManifestRef string
}

func (projection FinalEvidenceProjection) ModelPayload() string {
	lines := make([]string, 0, len(projection.Evidence))
	for _, evidence := range projection.Evidence {
		lines = append(lines, "- "+evidence)
	}
	return strings.Join(lines, "\n")
}

// FinalEvidenceInputs are the completed tool calls a final answer reads,
// with their archived sizes.
type FinalEvidenceInputs struct {
	Calls               []app.ToolCall
	ArchivedBytesByCall map[string]int
}

// FinalEvidenceHost is the part of the agent Runtime a domain's
// final-evidence selection uses. The agent Runtime implements it.
type FinalEvidenceHost interface {
	Store() StageStore
	Tools() StageTools
	Audit(ctx context.Context, event app.AuditEvent)
	ChatWithProfileOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error)
	// RecordEvidenceProjection records one evidence projection.
	RecordEvidenceProjection(ctx context.Context, run app.AgentRun, input EvidenceProjectionInput)
	// BuildFinalEvidenceProjection projects the completed calls into the
	// final evidence within budget bytes.
	BuildFinalEvidenceProjection(run app.AgentRun, calls []app.ToolCall, archivedBytesByCall map[string]int, budget int) FinalEvidenceProjection
}
