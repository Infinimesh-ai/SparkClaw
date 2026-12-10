package agent

import (
	"errors"
	"reflect"
	"time"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (s *mcdOrderStage) ask(kind string, entries []app.ApprovalInputEntry, candidates map[string]map[string]any) error {
	if s.run.MessageContext == nil || s.run.MessageContext.Source.Kind != app.MessageSourceWeb || s.runtime.tools.ExecutionTextOnly() {
		s.state.StopReply = "请在 SparkX 客户端点餐"
		return nil
	}
	form := &app.ApprovalInputForm{SchemaVersion: app.ApprovalInputSchemaVersion, SubmitLabel: "Confirm order details", Entries: entries}
	if textlang.IsChinese(s.run.Workflow.Route.Slots.Query) {
		form.SubmitLabel = "确认点餐信息"
	}
	if err := app.ValidateApprovalInputForm(form); err != nil {
		return err
	}
	capability, err := s.runtime.materializedWorkflowCapability(s.ctx, s.run.ID, s.stage.WorkflowNodeID, s.stage.ScopeRevision, toolspec.NotifyAskApproval)
	if err != nil {
		return err
	}
	def, ok := s.runtime.tools.Definition(toolspec.NotifyAskApproval)
	if !ok || !s.runtime.policy.MayExpose(def).Allowed {
		return errors.New("mcd_form_unavailable")
	}
	now := time.Now().UTC()
	id := app.NewID("ap")
	s.state.PendingApproval = id
	s.state.PendingKind = kind
	s.state.Candidates = candidates
	s.state.Answers = nil
	snapshotDigest, err := mcdworkflow.McdStateDigest(s.state)
	if err != nil {
		return err
	}
	args := map[string]any{"summary": "请确认点餐信息", "reason": "确认本次订单的准确选择", "input_context": map[string]any{"mcd_state_digest": snapshotDigest, "candidate_form": form}}
	if err = s.runtime.tools.Validate(toolspec.NotifyAskApproval, args); err != nil {
		return err
	}
	call := app.ToolCall{ID: app.NewID("tc"), SessionID: s.run.SessionID, RunID: s.run.ID, Tool: toolspec.NotifyAskApproval, Risk: app.RiskDraft, Status: app.ToolCallStatusApprovalPending, Arguments: args, StartedAt: now, WorkflowID: s.stage.WorkflowID, WorkflowNodeID: s.stage.WorkflowNodeID, ScopeRevision: s.stage.ScopeRevision, Capability: capability, ApprovalID: id, ObservationSummary: "Waiting for ordering details"}
	approval := app.Approval{ID: id, Source: app.ApprovalSourceTool, SessionID: s.run.SessionID, RunID: s.run.ID, ToolCallID: call.ID, Tool: call.Tool, Risk: app.RiskDraft, Status: app.ApprovalStatusPending, Summary: "请确认点餐信息", Reason: "确认本次订单的准确选择", Arguments: args, ArgumentsImmutable: true, CreatedAt: now, InputForm: form}
	if _, err = s.runtime.saveToolCall(s.ctx, call); err != nil {
		return err
	}
	approval, err = s.runtime.saveApproval(s.ctx, approval)
	if err != nil {
		return err
	}
	s.budget.ObserveToolCall(call)
	s.result.ToolCalls = append(s.result.ToolCalls, call)
	s.result.Approvals = append(s.result.Approvals, approval)
	return nil
}

func (s *mcdOrderStage) resumeForm() error {
	if s.state.PendingApproval == "" {
		return nil
	}
	approval, ok, err := s.runtime.store.GetApproval(s.ctx, s.state.PendingApproval)
	if err != nil {
		return err
	}
	if !ok || approval.RunID != s.run.ID || approval.SessionID != s.run.SessionID || approval.InputForm == nil || !approval.ArgumentsImmutable {
		return errors.New("mcd_original_form_missing")
	}
	if approval.Status == app.ApprovalStatusRejected {
		s.state.StopReply = mcdworkflow.McdCancelled
		s.state.PendingApproval = ""
		return nil
	}
	if approval.Status != app.ApprovalStatusApproved {
		return errors.New("mcd_form_pending")
	}
	call, ok, err := s.runtime.store.GetToolCall(s.ctx, approval.ToolCallID)
	if err != nil {
		return err
	}
	if !ok || call.ApprovalID != approval.ID || call.WorkflowNodeID != s.stage.WorkflowNodeID || !toolCallCompleted(call) || !reflect.DeepEqual(call.Arguments, approval.Arguments) {
		return errors.New("mcd_form_changed")
	}
	if err = app.ValidateApprovalInputs(approval.InputForm, approval.InputValues); err != nil {
		return err
	}
	digest, err := app.ApprovalInputsDigest(approval.InputValues)
	if err != nil || digest != approval.InputsDigest {
		return errors.New("mcd_answers_changed")
	}
	stateDigest, err := mcdworkflow.McdStateDigest(s.state)
	if err != nil || stateDigest != mcdworkflow.McdText(mcdworkflow.McdMap(approval.Arguments["input_context"])["mcd_state_digest"]) {
		return errors.New("mcd_form_snapshot_changed")
	}
	s.state.PendingApproval = ""
	s.state.Answers = approval.InputValues
	for _, entry := range approval.InputValues {
		for _, value := range entry {
			if value == mcdworkflow.McdCancelOption {
				s.state.StopReply = mcdworkflow.McdCancelled
			}
		}
	}
	return nil
}

func (s *mcdOrderStage) answer(entry, field string) string {
	return mcdworkflow.McdText(s.state.Answers[entry][field])
}

func (s *mcdOrderStage) consumeAnswers() {
	s.state.PendingKind = ""
	s.state.Answers = nil
	s.state.Candidates = nil
}
