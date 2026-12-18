package workflowprofile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// OwnerInputRefKind is the outcome ref of one answer to an OwnerForm: Ref is
// the submitted value, the attributes name its form entry and field.
const OwnerInputRefKind = "owner_input"

// ownerFormContextKind marks the approval of an OwnerForm.
const ownerFormContextKind = "owner_form"

// OwnerForm is one question only the owner can settle. It waits as a
// notify.ask_approval input form; the answer continues the same run.
type OwnerForm struct {
	// Kind names the question, so a resume can tell it from other forms.
	Kind    string
	Summary string
	Reason  string
	Form    app.ApprovalInputForm
	// Context is what the asking side needs to read the answer back. It is
	// stored with the form and never shown to the owner.
	Context map[string]any
	// Authorizes, when set, makes submitting the form the owner's approval of
	// the action it asks about, so that action does not ask again.
	Authorizes *FormAuthorization
}

// FormAuthorization names the action an owner's form answer approves: a call
// of Tool, later in the same run and Workflow, that acts on the value the
// owner chose in Entry/Field. The form's question has to say what happens on
// submit (for example "Which reminder should be cancelled?").
type FormAuthorization struct {
	Tool  string
	Entry string
	Field string
}

const formAuthorizationKey = "authorizes"

// FormAuthorizationContext is the input_context value that stores a.
func FormAuthorizationContext(a FormAuthorization) map[string]any {
	return map[string]any{"tool": a.Tool, "entry": a.Entry, "field": a.Field}
}

// FormAuthorizationOf is the authorization a notify.ask_approval call's form
// carries, if any.
func FormAuthorizationOf(call app.ToolCall) (FormAuthorization, bool) {
	if call.Tool != toolspec.NotifyAskApproval {
		return FormAuthorization{}, false
	}
	inputContext, _ := AnyMap(call.Arguments["input_context"])
	raw, _ := AnyMap(inputContext[formAuthorizationKey])
	a := FormAuthorization{Tool: StringValue(raw["tool"]), Entry: StringValue(raw["entry"]), Field: StringValue(raw["field"])}
	return a, a.Tool != "" && a.Entry != "" && a.Field != ""
}

// OwnerFormProfile is a Profile with stages that ask the owner through a
// form instead of calling a tool or a model.
type OwnerFormProfile interface {
	// OwnerFormStage returns the active stage's form. unavailable is the
	// reason code that blocks the node when the owner cannot fill in a form
	// where the request came from. ok is false for every other stage.
	OwnerFormStage(*app.WorkflowState) (form OwnerForm, unavailable string, ok bool)
}

// OwnerFormAvailable reports whether the owner can fill in a form where the
// run came from. Otherwise the run answers in text.
func OwnerFormAvailable(run app.AgentRun, tools StageTools) bool {
	return run.MessageContext != nil && run.MessageContext.Source.ShowsInputForms()
}

// QueueOwnerForm persists the form as a pending approval of the run. stage is
// the Workflow stage that asks; a run without a Workflow passes nil.
func QueueOwnerForm(ctx context.Context, r StageRuntime, run app.AgentRun, stage *StageContext, ask OwnerForm) (app.ToolCall, app.Approval, error) {
	fail := func(err error) (app.ToolCall, app.Approval, error) { return app.ToolCall{}, app.Approval{}, err }
	if err := app.ValidateApprovalInputForm(&ask.Form); err != nil {
		return fail(err)
	}
	def, ok := r.Tools().Definition(toolspec.NotifyAskApproval)
	if !ok || !r.MayExpose(def).Allowed {
		return fail(errors.New("owner input form is unavailable"))
	}
	inputContext := map[string]any{}
	for key, value := range ask.Context {
		inputContext[key] = value
	}
	inputContext["kind"], inputContext["question"] = ownerFormContextKind, ask.Kind
	if ask.Authorizes != nil {
		inputContext[formAuthorizationKey] = FormAuthorizationContext(*ask.Authorizes)
	}
	args := map[string]any{"summary": ask.Summary, "reason": ask.Reason, "input_context": inputContext}
	if err := r.Tools().Validate(def.Name, args); err != nil {
		return fail(err)
	}
	now := time.Now().UTC()
	call := app.ToolCall{
		ID: app.NewID("tc"), SessionID: run.SessionID, RunID: run.ID, Tool: def.Name, Risk: app.RiskDraft,
		Status: app.ToolCallStatusApprovalPending, Arguments: args, StartedAt: now, ObservationSummary: ask.Summary,
	}
	if stage != nil {
		capability, err := r.MaterializedCapability(ctx, run.ID, stage.WorkflowNodeID, stage.ScopeRevision, def.Name)
		if err != nil {
			return fail(err)
		}
		call.WorkflowID, call.WorkflowNodeID, call.ScopeRevision, call.Capability = stage.WorkflowID, stage.WorkflowNodeID, stage.ScopeRevision, capability
	}
	form := ask.Form
	approval := app.Approval{
		ID: app.NewID("ap"), Source: app.ApprovalSourceTool, SessionID: run.SessionID, RunID: run.ID, ToolCallID: call.ID,
		Tool: def.Name, Risk: app.RiskDraft, Status: app.ApprovalStatusPending, Summary: ask.Summary, Reason: ask.Reason,
		Arguments: args, ArgumentsImmutable: true, CreatedAt: now, InputForm: &form,
	}
	call.ApprovalID = approval.ID
	call, err := r.PersistToolCall(ctx, call)
	if err != nil {
		return fail(fmt.Errorf("persist owner form call: %w", err))
	}
	if approval, err = r.PersistApproval(ctx, approval); err != nil {
		return fail(fmt.Errorf("persist owner form: %w", err))
	}
	return call, approval, nil
}

// OwnerFormQuestion is the Kind of the OwnerForm a call or its approval
// asked, or empty for any other call.
func OwnerFormQuestion(tool string, arguments map[string]any) string {
	if tool != toolspec.NotifyAskApproval {
		return ""
	}
	inputContext, _ := AnyMap(arguments["input_context"])
	if StringValue(inputContext["kind"]) != ownerFormContextKind {
		return ""
	}
	return strings.TrimSpace(StringValue(inputContext["question"]))
}

// OwnerFormAnswerRefs are the text and choice answers of a submitted
// OwnerForm call.
func OwnerFormAnswerRefs(call app.ToolCall) []app.ResourceRef {
	if OwnerFormQuestion(call.Tool, call.Arguments) == "" || call.Status != app.ToolCallStatusCompletedAfterApproval {
		return nil
	}
	result, _ := AnyMap(call.Result)
	var values map[string]map[string]any
	switch raw := result["input_values"].(type) {
	case app.ApprovalInputValues:
		values = raw
	default:
		entries, _ := AnyMap(raw)
		values = map[string]map[string]any{}
		for entry, fields := range entries {
			values[entry], _ = AnyMap(fields)
		}
	}
	refs := []app.ResourceRef{}
	for entry, fields := range values {
		for field, value := range fields {
			if text, ok := value.(string); ok && text != "" {
				refs = append(refs, app.ResourceRef{Kind: OwnerInputRefKind, Ref: text, Provenance: call.ID, Attributes: map[string]string{"entry": entry, "field": field}})
			}
		}
	}
	return refs
}
