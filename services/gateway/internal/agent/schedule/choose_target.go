package schedule

import (
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// When several scheduled tasks could be meant, the owner picks one in a form
// and the same run goes on to change it.

const (
	chooseTargetStage = "choose_target"

	scheduleTargetAmbiguous = "schedule_target_ambiguous"
	scheduleTargetChosen    = "schedule_target_chosen"

	// scheduleChoiceRefKind is a schedule the owner may choose. Only the
	// chosen one becomes the "schedule" ref the mutation binds.
	scheduleChoiceRefKind = "schedule_choice"

	scheduleFormEntry = "schedule"
	scheduleFormField = "target"

	scheduleDiscoverLimit = 100
	// scheduleChoiceTextRunes keeps a full page of choices inside the form's
	// byte limit.
	scheduleChoiceTextRunes = 40
)

func scheduleChoiceRefs(choices []app.ResourceRef) []app.ResourceRef {
	out := make([]app.ResourceRef, 0, len(choices))
	for _, choice := range choices {
		choice.Kind = scheduleChoiceRefKind
		out = append(out, choice)
	}
	return out
}

// chosenScheduleTarget is the offered schedule the owner's answer names.
func chosenScheduleTarget(offered, answers []app.ResourceRef) *app.ResourceRef {
	for _, answer := range answers {
		if answer.Kind != workflowprofile.OwnerInputRefKind || answer.Attributes["entry"] != scheduleFormEntry || answer.Attributes["field"] != scheduleFormField {
			continue
		}
		for _, choice := range offered {
			if choice.Kind == scheduleChoiceRefKind && choice.Ref == answer.Ref {
				choice.Kind = "schedule"
				return &choice
			}
		}
	}
	return nil
}

// OwnerFormStage asks which schedule the request means.
func (ManageProfile) OwnerFormStage(state *app.WorkflowState) (workflowprofile.OwnerForm, string, bool) {
	if scheduleActiveStage(state) != chooseTargetStage {
		return workflowprofile.OwnerForm{}, "", false
	}
	zh := textlang.IsChinese(state.Route.Slots.Query)
	pick := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	summary, submit := pick("要修改哪一条提醒？", "Which reminder should be changed?"), pick("选好了，继续", "Continue")
	// Picking the reminder to cancel is the decision to cancel it: the
	// answer approves that cancel, so it does not ask a second time.
	var authorizes *workflowprofile.FormAuthorization
	if state.Route.Slots.Operation == app.RouteOperationDelete {
		summary, submit = pick("要取消哪一条提醒？", "Which reminder should be cancelled?"), pick("取消这条提醒", "Cancel this reminder")
		authorizes = &workflowprofile.FormAuthorization{Tool: toolspec.RemindersCancel, Entry: scheduleFormEntry, Field: scheduleFormField}
	}
	field := app.ApprovalInputField{Name: scheduleFormField, Label: pick("选择提醒", "Choose a reminder"), Type: app.ApprovalInputSelect, Required: true}
	for _, ref := range state.Nodes[scheduleNodeID].OutcomeRefs {
		if ref.Kind == scheduleChoiceRefKind {
			field.Options = append(field.Options, app.ApprovalInputOption{Value: ref.Ref, Label: scheduleChoiceLabel(ref, zh)})
		}
	}
	return workflowprofile.OwnerForm{
		Kind: scheduleTargetAmbiguous, Summary: summary, Reason: pick("有多条提醒都可能符合", "Several reminders could match"), Authorizes: authorizes,
		Form: app.ApprovalInputForm{
			SchemaVersion: app.ApprovalInputSchemaVersion, SubmitLabel: submit,
			Entries: []app.ApprovalInputEntry{{ID: scheduleFormEntry, Label: summary, Fields: []app.ApprovalInputField{field}}},
		},
	}, scheduleTargetAmbiguous, true
}

func scheduleChoiceText(ref app.ResourceRef) string {
	text := strings.TrimSpace(ref.Attributes["text_summary"])
	if text == "" {
		text = strings.TrimSpace(ref.Attributes["text"])
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ref.Ref
	}
	if runes := []rune(text); len(runes) > scheduleChoiceTextRunes {
		text = string(runes[:scheduleChoiceTextRunes]) + "…"
	}
	return text
}

// scheduleLocalDue is the due time on the schedule's own clock.
func scheduleLocalDue(ref app.ResourceRef) string {
	due, err := time.Parse(time.RFC3339, ref.Attributes["due_time"])
	if err != nil {
		return ref.Attributes["due_time"]
	}
	if location, err := time.LoadLocation(strings.TrimSpace(ref.Attributes["timezone"])); err == nil {
		due = due.In(location)
	}
	return due.Format("2006-01-02 15:04")
}

func scheduleChoiceLabel(ref app.ResourceRef, zh bool) string {
	parts := []string{scheduleChoiceText(ref)}
	if due := scheduleLocalDue(ref); due != "" {
		parts = append(parts, due)
	}
	if recurrence := strings.TrimSpace(ref.Attributes["recurrence"]); recurrence != "" {
		if label, ok := map[string]string{"hourly": "每小时", "daily": "每天", "weekly": "每周", "monthly": "每月", "yearly": "每年"}[strings.ToLower(recurrence)]; ok && zh {
			recurrence = label
		}
		parts = append(parts, recurrence)
	}
	return strings.Join(parts, " · ")
}

// scheduleChoiceFacts are the chosen schedule's current values, for the model
// step that works out the new ones.
func scheduleChoiceFacts(ref app.ResourceRef) string {
	facts := []string{}
	for _, key := range []string{"text", "due_time", "timezone", "recurrence"} {
		if value := strings.TrimSpace(ref.Attributes[key]); value != "" {
			facts = append(facts, key+"="+value)
		}
	}
	return strings.Join(facts, ", ")
}
