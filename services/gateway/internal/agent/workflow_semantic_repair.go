package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

const workflowSemanticRepairSchema = "workflow_semantic_repair_request_v1"

type workflowSemanticRepairRequest struct {
	SchemaVersion               string   `json:"schema_version"`
	ProjectionID                string   `json:"projection_id"`
	InvalidOutputDigest         string   `json:"invalid_output_digest"`
	ErrorCodes                  []string `json:"error_codes"`
	InvalidItemIndexes          []int    `json:"invalid_item_indexes,omitempty"`
	InvalidOutput               any      `json:"invalid_output"`
	OriginalOutputSchemaVersion string   `json:"original_output_schema_version"`
	RepairAttempt               int      `json:"repair_attempt"`
}

type workflowSemanticValidationError struct {
	Codes       []string
	ItemIndexes []int
	Digest      string
}

func (e *workflowSemanticValidationError) Error() string {
	return "workflow semantic output failed deterministic validation: " + strings.Join(e.Codes, ",")
}

func (r Runtime) prepareWorkflowSemanticPlan(ctx context.Context, runID string, plan toolPlan) (toolPlan, *workflowSemanticValidationError, error) {
	prepared, err := r.materializeWorkflowBoundArguments(ctx, runID, plan)
	if err != nil {
		return toolPlan{}, nil, err
	}
	definition, ok := r.tools.Definition(prepared.Name)
	if !ok {
		return prepared, nil, nil
	}
	prepared.Args, err = r.bindWorkflowToolArguments(ctx, runID, prepared)
	if err != nil {
		return toolPlan{}, nil, err
	}
	if prepared.WorkflowID != app.WorkflowDocumentEdit {
		return prepared, nil, nil
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return toolPlan{}, nil, err
	}
	if !ok || run.Workflow == nil {
		return prepared, nil, nil
	}
	policy, format, operation, registered := agentDocumentOperationForPlan(run, definition, prepared)
	if registered && policy.CheckSemanticOutput != nil {
		if codes := policy.CheckSemanticOutput(run, prepared.Args); len(codes) > 0 {
			return prepared, &workflowSemanticValidationError{
				Codes: codes, Digest: workflowSemanticOutputDigest(plan.Args),
			}, nil
		}
		return prepared, nil, nil
	}
	if !registered || format != app.DocumentFormatPPTX {
		return prepared, nil, nil
	}
	if policy.NormalizeSemanticOutput != nil {
		normalized := policy.NormalizeSemanticOutput(prepared.Args)
		prepared.Args = normalized.Args
		if len(normalized.Codes) > 0 {
			return prepared, &workflowSemanticValidationError{
				Codes: normalized.Codes, ItemIndexes: normalized.ItemIndexes, Digest: workflowSemanticOutputDigest(plan.Args),
			}, nil
		}
		if normalized.InputItems > normalized.EffectiveItems {
			r.addAudit(ctx, app.AuditEvent{
				SessionID: run.SessionID, RunID: run.ID, Actor: "runtime",
				Type: "workflow.semantic_output.normalized", Summary: "Removed non-mutating PPTX items before preflight",
				Fields: map[string]any{
					"operation": operation, "input_item_count": normalized.InputItems,
					"effective_item_count": normalized.EffectiveItems, "dropped_item_count": normalized.InputItems - normalized.EffectiveItems,
				},
			})
		}
	}
	if err := r.tools.Validate(prepared.Name, prepared.Args); err != nil {
		return prepared, nil, fmt.Errorf("PPTX mutation preflight validation failed: %w", err)
	}
	if err := r.validateWorkflowToolPlan(ctx, runID, prepared, definition); err != nil {
		return prepared, nil, fmt.Errorf("PPTX mutation preflight validation failed: %w", err)
	}
	if decision := r.policy.Decide(definition, prepared.Args, app.PolicyExecutionContext{}); !decision.Allowed {
		return prepared, nil, fmt.Errorf("PPTX mutation preflight blocked by Policy: %s", decision.Reason)
	}
	binding, err := r.tools.PreparePPTXCandidate(ctx, prepared.Name, prepared.Args, run.SessionID, run.ID)
	if err != nil {
		switch code := app.ToolErrorCodeFrom(err); code {
		case app.ToolErrorPPTXLayoutFitConflict, app.ToolErrorPPTXParagraphCountConflict:
			return prepared, &workflowSemanticValidationError{
				Codes:  []string{string(code)},
				Digest: workflowSemanticOutputDigest(plan.Args),
			}, nil
		}
		return prepared, nil, fmt.Errorf("PPTX mutation preflight failed: %w", err)
	}
	prepared.Args = toolhub.AttachPPTXSealedCandidate(prepared.Args, binding)
	return prepared, nil, nil
}

func newWorkflowSemanticRepairRequest(projectionID string, invalidOutput any, validationErr *workflowSemanticValidationError) workflowSemanticRepairRequest {
	return workflowSemanticRepairRequest{
		SchemaVersion: workflowSemanticRepairSchema, ProjectionID: projectionID,
		InvalidOutputDigest: validationErr.Digest, ErrorCodes: validationErr.Codes,
		InvalidItemIndexes: validationErr.ItemIndexes, InvalidOutput: invalidOutput,
		OriginalOutputSchemaVersion: "workflow_stage_semantic_output_v1", RepairAttempt: 1,
	}
}

func workflowSemanticRepairObservation(request workflowSemanticRepairRequest) string {
	raw, err := json.Marshal(request)
	if err != nil {
		return "workflow_semantic_repair_required"
	}
	instruction := "Preserve every valid effective mutation from invalid_output, repair or omit only invalid_item_indexes, and return one corrected action against the same projection. Return only actual changes; never copy unchanged current_text or use empty replacement text. Do not reread the source or widen the target scope."
	for _, instruct := range semanticRepairInstructions {
		if text, ok := instruct(request.ErrorCodes); ok {
			instruction = text
			break
		}
	}
	return "WORKFLOW_SEMANTIC_REPAIR_REQUEST\n" + string(raw) + "\n" + instruction
}

func workflowSemanticOutputDigest(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		raw = []byte(fmt.Sprint(value))
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
