package agent

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// clarificationSelection is the choice the owner made on a clarification
// card. It travels in the context of the run that replays the original
// request; startedAt keeps that run's history boundary.
type clarificationSelectionKey struct{}
type clarificationSelection struct {
	choice    clarificationChoice
	startedAt time.Time
}

func selectedClarification(ctx context.Context) *clarificationSelection {
	selected, _ := ctx.Value(clarificationSelectionKey{}).(*clarificationSelection)
	return selected
}

// askClarification puts the proposal's choices on a card for the owner and
// leaves the run waiting for the answer. ok is false when the owner cannot
// fill in a form where the request came from; the run then answers in text.
func (r Runtime) askClarification(ctx context.Context, run app.AgentRun, proposal *clarificationProposal) (app.ToolCall, app.Approval, bool, error) {
	if proposal == nil || len(proposal.Choices) == 0 || proposal.SourceMessageID == "" || !workflowprofile.OwnerFormAvailable(run, r.tools) {
		return app.ToolCall{}, app.Approval{}, false, nil
	}
	zh := textlang.IsChinese(proposal.Text)
	pick := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	field := app.ApprovalInputField{Name: clarificationFormField, Label: pick("请选择", "Choose one"), Type: app.ApprovalInputSelect, Required: true}
	choices := make([]any, 0, len(proposal.Choices))
	for i, choice := range proposal.Choices {
		field.Options = append(field.Options, app.ApprovalInputOption{Value: strconv.Itoa(i + 1), Label: choice.Label})
		choices = append(choices, map[string]any{"kind": choice.Kind, "candidate_id": choice.CandidateID, "file_id": choice.FileID})
	}
	call, approval, err := workflowprofile.QueueOwnerForm(ctx, r, run, nil, workflowprofile.OwnerForm{
		Kind: clarificationQuestion, Summary: proposal.Text, Reason: pick("这个请求有不止一种理解", "The request could mean more than one thing"),
		Context: map[string]any{"source_message_id": proposal.SourceMessageID, "choices": choices},
		Form: app.ApprovalInputForm{
			SchemaVersion: app.ApprovalInputSchemaVersion, SubmitLabel: pick("选好了，继续", "Continue"),
			Entries: []app.ApprovalInputEntry{{ID: clarificationFormEntry, Label: proposal.Text, Fields: []app.ApprovalInputField{field}}},
		},
	})
	if err != nil {
		return app.ToolCall{}, app.Approval{}, false, err
	}
	return call, approval, true, nil
}

// chosenClarification is the choice and owner message of an answered
// clarification card; ok is false for any other or undecided approval.
func chosenClarification(approval app.Approval) (clarificationChoice, string, bool) {
	if approval.Status != app.ApprovalStatusApproved || workflowprofile.OwnerFormQuestion(approval.Tool, approval.Arguments) != clarificationQuestion {
		return clarificationChoice{}, "", false
	}
	inputContext, _ := workflowprofile.AnyMap(approval.Arguments["input_context"])
	source := workflowprofile.StringValue(inputContext["source_message_id"])
	value, _ := approval.InputValues[clarificationFormEntry][clarificationFormField].(string)
	number, err := strconv.Atoi(value)
	choices, _ := inputContext["choices"].([]any)
	if source == "" || err != nil || number < 1 || number > len(choices) {
		return clarificationChoice{}, "", false
	}
	raw, _ := workflowprofile.AnyMap(choices[number-1])
	choice := clarificationChoice{Kind: workflowprofile.StringValue(raw["kind"]), CandidateID: workflowprofile.StringValue(raw["candidate_id"]), FileID: workflowprofile.StringValue(raw["file_id"])}
	switch {
	case choice.Kind == "route" && choice.CandidateID != "":
	case choice.Kind == "file" && choice.FileID != "":
	default:
		return clarificationChoice{}, "", false
	}
	return choice, source, true
}

// isClarificationCard reports whether the approval is a clarification card.
func isClarificationCard(approval app.Approval) bool {
	return workflowprofile.OwnerFormQuestion(approval.Tool, approval.Arguments) == clarificationQuestion
}

var errClarificationStale = errors.New("clarification is no longer current")

// clarificationNow is the clock a card's lifetime is checked against.
var clarificationNow = time.Now

// resumeClarificationChoice continues a run once the owner answered its
// clarification card: the same run handles the original owner message again
// with the chosen candidate or file. A card may be answered only while it is
// the conversation's latest question and within its lifetime. handled is
// false for every other run.
func (r Runtime) resumeClarificationChoice(ctx context.Context, run app.AgentRun, approvals []app.Approval, messages []app.Message) (Result, bool, error) {
	if run.Workflow != nil || run.MessageContext == nil {
		return Result{}, false, nil
	}
	for _, approval := range approvalsForRun(approvals, run.ID) {
		if !isClarificationCard(approval) || approval.Status != app.ApprovalStatusApproved {
			continue
		}
		choice, sourceID, ok := chosenClarification(approval)
		original, current := clarificationSource(messages, sourceID, run.SessionID)
		if !ok || !current || clarificationNow().After(approval.CreatedAt.Add(clarificationLifetime)) {
			result, err := r.closeStaleClarification(ctx, run)
			return result, true, err
		}
		run.State = "received"
		if _, err := r.saveRun(ctx, run); err != nil {
			return Result{}, true, fmt.Errorf("persist clarified run: %w", err)
		}
		mc := run.MessageContext
		ingress := app.MessageIngressContext{Source: mc.Source, OwnerID: mc.OwnerID, Authorization: mc.Authorization, ReturnRoute: mc.ReturnRoute, ClientTimezone: mc.ClientTimezone, ProvidedConversation: mc.ProvidedConversation, OwnerName: mc.OwnerName}
		ctx = context.WithValue(ctx, clarificationSelectionKey{}, &clarificationSelection{choice: choice, startedAt: run.StartedAt})
		ctx = WithSourceMessageFilesUnavailable(ctx, original.FilesUnavailable)
		result, err := r.handleMessageWithMediaLocators(ctx, run.SessionID, original.Content, original.Attachments, nil, original.ID, run.ID, &ingress, nil, original.RequestedMedia, mc.MCP, mc.AuthorizedContextData)
		if err != nil {
			// Errors before the replay saves the run would leave it received.
			r.closeRunLeftOpen(ctx, run.ID, original.Content, err)
		}
		return result, true, err
	}
	return Result{}, false, nil
}

// clarificationSource finds the owner message a card asked about. current is
// false once the owner has written anything after it.
func clarificationSource(messages []app.Message, id, sessionID string) (app.Message, bool) {
	for i, m := range messages {
		if m.ID != id {
			continue
		}
		if m.Role != "user" || m.SessionID != sessionID {
			return app.Message{}, false
		}
		for _, later := range messages[i+1:] {
			if later.Role == "user" {
				return m, false
			}
		}
		return m, true
	}
	return app.Message{}, false
}

func (r Runtime) closeStaleClarification(ctx context.Context, run app.AgentRun) (Result, error) {
	text := "This choice is no longer current. Send the request again."
	if textlang.IsChinese(run.Summary) {
		text = "这个选择已经失效，请重新发送请求。"
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: "stale clarification", State: "blocked", Summary: text, Now: time.Now().UTC(), Trail: runTrailNone,
		Result: func(ctx context.Context, run app.AgentRun) (*app.WorkflowResult, error) {
			return r.workflowResultForUnmatched(ctx, run, run.MessageContext.Route, run.MessageContext.ReturnRoute, run.Summary)
		},
		Message: runMessageText,
	})
	if err != nil {
		return Result{}, err
	}
	route := run.MessageContext.Route
	return Result{Run: finished.Run, Message: finished.Message, RouteDecision: &route, WorkflowResult: finished.WorkflowResult, ToolCalls: []app.ToolCall{}, Approvals: []app.Approval{}}, nil
}

// supersedeClarificationCards withdraws the conversation's unanswered
// clarification cards once the owner writes a new message: only the latest
// question may be answered.
func (r Runtime) supersedeClarificationCards(ctx context.Context, sessionID string) error {
	pending, err := r.store.ListApprovals(ctx, app.ApprovalStatusPending)
	if err != nil {
		return fmt.Errorf("load pending clarifications: %w", err)
	}
	for _, approval := range pending {
		if approval.SessionID != sessionID || !isClarificationCard(approval) {
			continue
		}
		candidate, resolveErr := r.store.ResolveApproval(ctx, approval.ID, app.ApprovalStatusResolvedElsewhere, errClarificationStale.Error())
		if _, resolveErr = store.ReconcileApprovalWrite(ctx, r.store, candidate, resolveErr); resolveErr != nil {
			return fmt.Errorf("withdraw clarification: %w", resolveErr)
		}
		if call, ok, err := r.store.GetToolCall(ctx, approval.ToolCallID); err != nil {
			return fmt.Errorf("load clarification call: %w", err)
		} else if ok && call.Status == app.ToolCallStatusApprovalPending {
			now := time.Now().UTC()
			call.Status, call.CompletedAt, call.Error = app.ToolCallStatusBlocked, &now, errClarificationStale.Error()
			if _, err := r.saveToolCall(ctx, call); err != nil {
				return fmt.Errorf("withdraw clarification call: %w", err)
			}
		}
		run, ok, err := r.store.GetRun(ctx, approval.RunID)
		if err != nil {
			return fmt.Errorf("load clarification run: %w", err)
		}
		if ok && run.State == "approval_pending" {
			if _, err := r.finishRun(ctx, run, runFinish{Label: "superseded clarification", State: "cancelled", Summary: run.Summary, Now: time.Now().UTC(), Trail: runTrailNone}); err != nil {
				return err
			}
		}
	}
	return nil
}
