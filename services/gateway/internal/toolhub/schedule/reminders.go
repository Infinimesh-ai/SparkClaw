package schedule

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

func (h hub) remindersCreate(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	text := strings.TrimSpace(core.StringArg(args, "text", ""))
	if text == "" {
		return core.Result{}, errors.New("text cannot be empty")
	}
	timezone := strings.TrimSpace(core.StringArg(args, "timezone", ""))
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	dueTime, err := parseReminderTimeInTimezone(core.StringArg(args, "due_time", ""), timezone)
	if err != nil {
		return core.Result{}, err
	}
	channel := strings.TrimSpace(core.StringArg(args, "channel", ""))
	if channel == "" {
		chatSession, ok, err := h.Repository().FindExternalChatSessionByLinkedSessionID(ctx, sessionID)
		if err != nil {
			return core.Result{}, err
		}
		if ok {
			channel = chatSession.Channel
			if strings.TrimSpace(channel) == "" {
				if binding, bindingOK, err := h.Repository().GetNotificationBinding(ctx, strings.TrimSpace(chatSession.BindingID)); err != nil {
					return core.Result{}, err
				} else if bindingOK {
					channel = binding.Channel
				}
			}
		}
		if strings.TrimSpace(channel) == "" {
			channel = "web"
		}
	}
	channel = normalizeReminderChannel(channel)
	recipient := strings.TrimSpace(core.StringArg(args, "recipient", ""))
	recipientBinding := ""
	bindingID := ""
	credentialRef := ""
	baseURL := ""
	endpointID := app.EndpointID("session:" + sessionID)
	if channel != "web" {
		resolved, err := h.ReminderTargets().Resolve(ctx, channel, sessionID, recipient)
		if err != nil {
			return core.Result{}, err
		}
		recipient = resolved.Recipient
		recipientBinding = resolved.RecipientBinding
		bindingID = resolved.BindingID
		credentialRef = resolved.CredentialRef
		baseURL = resolved.BaseURL
		endpointID = resolved.EndpointID
	}
	ownerID, err := h.OwnerIDForSession(ctx, sessionID)
	if err != nil {
		return core.Result{}, err
	}
	now := time.Now().UTC()
	reminder := app.Reminder{
		ID:               app.NewID("rem"),
		SessionID:        sessionID,
		RunID:            runID,
		Text:             text,
		TextSummary:      summarizeText(text, 80),
		DueTime:          dueTime.UTC(),
		Timezone:         timezone,
		Channel:          channel,
		Recipient:        recipient,
		RecipientBinding: recipientBinding,
		BindingID:        bindingID,
		CredentialRef:    credentialRef,
		BaseURL:          baseURL,
		Recurrence:       normalizeReminderRecurrence(core.StringArg(args, "recurrence", "")),
		DedupeKey:        strings.TrimSpace(core.StringArg(args, "dedupe_key", "")),
		Status:           "pending",
		CreatedAt:        now,
		UpdatedAt:        now,
		ScheduleSpec: &app.ScheduleSpec{
			SchemaVersion: app.ScheduleSpecSchemaVersion,
			OwnerID:       ownerID,
			ActorID:       ownerID,
			Payload: app.SchedulePayload{
				Content: app.MessageContent{Parts: []app.MessagePart{{ID: "schedule:text", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: text}}},
			},
			ReturnRoute:   app.ReturnRoute{Mode: app.ReturnToEndpoint, EndpointID: endpointID},
			Authorization: app.MessageAuthorization{PrincipalID: ownerID},
		},
	}
	if reminder.DedupeKey == "" {
		reminder.DedupeKey = reminder.ID
	}
	schedule := app.MessageSchedule{
		ID: app.ScheduleID(reminder.ID), SessionID: reminder.SessionID, RunID: reminder.RunID, Spec: *reminder.ScheduleSpec,
		DueTime: reminder.DueTime, Timezone: reminder.Timezone, Recurrence: reminder.Recurrence, DedupeKey: reminder.DedupeKey,
		Status: reminder.Status, CreatedAt: reminder.CreatedAt, UpdatedAt: reminder.UpdatedAt,
	}
	if _, err := h.ScheduleRegistry().Save(ctx, schedule); err != nil {
		return core.Result{}, err
	}
	reminder, ok, err := h.Repository().GetReminder(ctx, reminder.ID)
	if err != nil {
		return core.Result{}, err
	}
	if !ok {
		return core.Result{}, errors.New("saved reminder is unavailable")
	}
	return core.Result{Output: reminderToolOutput(reminder)}, nil
}

// TargetsOtherConversation reports whether a reminders.create or
// reminders.update call would deliver to a conversation other than the one it
// was created from. Policy uses it to require approval of that target when the
// schedule is created, so due-time delivery needs no further approval.
func TargetsOtherConversation(host Host, ctx context.Context, tool string, args map[string]any, sessionID string) (bool, error) {
	channel := strings.TrimSpace(core.StringArg(args, "channel", ""))
	switch tool {
	case "reminders.create":
	case "reminders.update":
		channelValue, channelChanged := optionalStringArg(args, "channel")
		_, recipientChanged := optionalStringArg(args, "recipient")
		if !channelChanged && !recipientChanged {
			return false, nil
		}
		channel = channelValue
		if !channelChanged {
			reminder, ok, err := host.Repository().GetReminder(ctx, strings.TrimSpace(core.StringArg(args, "reminder_id", "")))
			if err != nil || !ok {
				// An unknown reminder fails in the tool itself; still ask first.
				return true, err
			}
			channel = reminder.Channel
		}
	default:
		return false, nil
	}
	channel = normalizeReminderChannel(channel)
	if channel == "" || channel == "web" {
		return false, nil
	}
	// The current external chat only accepts its own active binding, so the
	// same channel always returns to this conversation.
	chatSession, ok, err := host.Repository().FindExternalChatSessionByLinkedSessionID(ctx, sessionID)
	if err != nil || !ok {
		return true, err
	}
	current := chatSession.Channel
	if strings.TrimSpace(current) == "" {
		binding, bindingOK, err := host.Repository().GetNotificationBinding(ctx, strings.TrimSpace(chatSession.BindingID))
		if err != nil {
			return true, err
		}
		if bindingOK {
			current = binding.Channel
		}
	}
	return normalizeReminderChannel(current) != channel, nil
}

func normalizeReminderChannel(channel string) string {
	channel = strings.ToLower(strings.TrimSpace(channel))
	switch channel {
	case "vx", "wechat":
		return "weixin"
	case "tg":
		return "telegram"
	default:
		return channel
	}
}

func normalizeReminderRecurrence(value string) string {
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case "none", "one-time", "one_time", "once", "单次", "不重复":
		return ""
	default:
		return value
	}
}

func (h hub) remindersList(ctx context.Context, args map[string]any, sessionID string) (core.Result, error) {
	filter := app.ReminderFilter{
		Status: strings.TrimSpace(core.StringArg(args, "status", "")),
		Limit:  core.IntArg(args, "limit", 20),
	}
	if from := strings.TrimSpace(core.StringArg(args, "from_time", "")); from != "" {
		t, err := parseReminderTime(from)
		if err != nil {
			return core.Result{}, fmt.Errorf("from_time %w", err)
		}
		filter.From = &t
	}
	if to := strings.TrimSpace(core.StringArg(args, "to_time", "")); to != "" {
		t, err := parseReminderTime(to)
		if err != nil {
			return core.Result{}, fmt.Errorf("to_time %w", err)
		}
		filter.To = &t
	}
	reminders, err := h.Repository().ListReminders(ctx, filter)
	if err != nil {
		return core.Result{}, err
	}
	ownerID, err := h.OwnerIDForSession(ctx, sessionID)
	if err != nil {
		return core.Result{}, err
	}
	items := make([]map[string]any, 0, len(reminders))
	for _, reminder := range reminders {
		if reminder.ScheduleSpec == nil || reminder.ScheduleSpec.SchemaVersion != app.ScheduleSpecSchemaVersion || goal.IsCheckReminder(reminder.Text) {
			// A goal's daily check is shown only through its goal.
			continue
		}
		visible, err := h.SessionVisibleToOwner(ctx, reminder.SessionID, ownerID)
		if err != nil {
			return core.Result{}, err
		}
		if !visible {
			continue
		}
		items = append(items, reminderToolOutput(reminder))
	}
	return core.Result{Output: map[string]any{
		"reminders": items,
		"count":     len(items),
	}}, nil
}

func (h hub) remindersUpdate(ctx context.Context, args map[string]any, sessionID string) (core.Result, error) {
	id := strings.TrimSpace(core.StringArg(args, "reminder_id", ""))
	if id == "" {
		return core.Result{}, errors.New("reminder_id cannot be empty")
	}
	expectedUpdatedAt, err := parseExpectedUpdatedAt(args)
	if err != nil {
		return core.Result{}, err
	}
	registry := h.ScheduleRegistry()
	schedule, ok, err := registry.Get(ctx, app.ScheduleID(id))
	if err != nil {
		return core.Result{}, err
	}
	if !ok || goal.IsCheckReminder(firstScheduleText(schedule.Spec.Payload.Content)) {
		return core.Result{}, errors.New("reminder not found")
	}
	patch := messagecontrol.SchedulePatch{}
	if text, ok := optionalStringArg(args, "text"); ok {
		text = strings.TrimSpace(text)
		if text == "" {
			return core.Result{}, errors.New("text cannot be empty")
		}
		content := app.MessageContent{Parts: []app.MessagePart{{ID: "schedule:text", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: text}}}
		patch.Content = &content
	}
	effectiveTimezone := schedule.Timezone
	if timezone, ok := optionalStringArg(args, "timezone"); ok {
		timezone = strings.TrimSpace(timezone)
		effectiveTimezone = timezone
		patch.Timezone = &timezone
	}
	if dueValue, ok := optionalStringArg(args, "due_time"); ok {
		parsed, err := parseReminderTimeInTimezone(dueValue, effectiveTimezone)
		if err != nil {
			return core.Result{}, err
		}
		due := parsed.UTC()
		patch.DueTime = &due
	}
	channelValue, channelChanged := optionalStringArg(args, "channel")
	recipientValue, recipientChanged := optionalStringArg(args, "recipient")
	if channelChanged || recipientChanged {
		reminder, reminderOK, err := h.Repository().GetReminder(ctx, id)
		if err != nil {
			return core.Result{}, err
		}
		if !reminderOK {
			return core.Result{}, errors.New("reminder not found")
		}
		channel := reminder.Channel
		if channelChanged {
			channel = normalizeReminderChannel(channelValue)
		}
		requestedRecipient := reminder.Recipient
		if recipientChanged {
			requestedRecipient = strings.TrimSpace(recipientValue)
		}
		endpointID := app.EndpointID("session:" + schedule.SessionID)
		if channel == "web" {
		} else {
			resolved, err := h.ReminderTargets().Resolve(ctx, channel, schedule.SessionID, requestedRecipient)
			if err != nil {
				return core.Result{}, err
			}
			endpointID = resolved.EndpointID
		}
		route := app.ReturnRoute{Mode: app.ReturnToEndpoint, EndpointID: endpointID}
		patch.ReturnRoute = &route
	}
	if recurrence, ok := optionalStringArg(args, "recurrence"); ok {
		recurrence = normalizeReminderRecurrence(recurrence)
		patch.Recurrence = &recurrence
	}
	ownerID, err := h.OwnerIDForSession(ctx, sessionID)
	if err != nil {
		return core.Result{}, err
	}
	updated, err := registry.UpdatePending(ctx, app.ScheduleID(id), ownerID, ownerID, expectedUpdatedAt, patch)
	if err != nil {
		return core.Result{}, err
	}
	reminder, ok, err := h.Repository().GetReminder(ctx, string(updated.ID))
	if err != nil {
		return core.Result{}, err
	}
	if !ok {
		return core.Result{}, errors.New("updated reminder is unavailable")
	}
	return core.Result{Output: reminderToolOutput(reminder)}, nil
}

func (h hub) remindersCancel(ctx context.Context, args map[string]any, sessionID string) (core.Result, error) {
	id := strings.TrimSpace(core.StringArg(args, "reminder_id", ""))
	if id == "" {
		return core.Result{}, errors.New("reminder_id cannot be empty")
	}
	expectedUpdatedAt, err := parseExpectedUpdatedAt(args)
	if err != nil {
		return core.Result{}, err
	}
	ownerID, err := h.OwnerIDForSession(ctx, sessionID)
	if err != nil {
		return core.Result{}, err
	}
	if existing, ok, err := h.Repository().GetReminder(ctx, id); err != nil {
		return core.Result{}, err
	} else if ok && goal.IsCheckReminder(existing.Text) {
		return core.Result{}, errors.New("reminder not found")
	}
	canceled, err := h.ScheduleRegistry().CancelPending(ctx, app.ScheduleID(id), ownerID, ownerID, expectedUpdatedAt)
	if err != nil {
		return core.Result{}, err
	}
	reminder, ok, err := h.Repository().GetReminder(ctx, string(canceled.ID))
	if err != nil {
		return core.Result{}, err
	}
	if !ok {
		return core.Result{}, errors.New("canceled reminder is unavailable")
	}
	return core.Result{Output: reminderToolOutput(reminder)}, nil
}

func parseReminderTime(value string) (time.Time, error) {
	return parseReminderTimeInTimezone(value, "UTC")
}

func parseReminderTimeInTimezone(value, timezone string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, errors.New("due_time cannot be empty")
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	location, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timezone %q", timezone)
	}
	// Models write local wall-clock times with or without seconds; both name
	// the same minute in the given timezone.
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, value, location); err == nil {
			return t, nil
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", value, location); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("due_time must be RFC3339 or YYYY-MM-DD HH:MM in %s, got %q", timezone, value)
}

func reminderToolOutput(reminder app.Reminder) map[string]any {
	out := map[string]any{
		"reminder_id":      reminder.ID,
		"text":             reminder.Text,
		"text_summary":     reminder.TextSummary,
		"due_time":         reminder.DueTime.UTC().Format(time.RFC3339),
		"timezone":         reminder.Timezone,
		"channel":          reminder.Channel,
		"recurrence":       reminder.Recurrence,
		"recipient":        reminder.Recipient,
		"binding_id":       reminder.BindingID,
		"status":           reminder.Status,
		"created_at":       reminder.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at":       reminder.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"last_delivery_id": reminder.LastDeliveryID,
		"last_error":       reminder.LastError,
	}
	if reminder.CanceledAt != nil {
		out["canceled_at"] = reminder.CanceledAt.UTC().Format(time.RFC3339)
	} else {
		out["canceled_at"] = ""
	}
	return out
}

func parseExpectedUpdatedAt(args map[string]any) (time.Time, error) {
	value := strings.TrimSpace(core.StringArg(args, "expected_updated_at", ""))
	if value == "" {
		return time.Time{}, errors.New("expected_updated_at cannot be empty")
	}
	expected, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("expected_updated_at must be RFC3339: %w", err)
	}
	return expected.UTC(), nil
}

func optionalStringArg(args map[string]any, key string) (string, bool) {
	value, ok := args[key]
	if !ok || value == nil {
		return "", false
	}
	switch v := value.(type) {
	case string:
		return v, true
	default:
		return fmt.Sprint(v), true
	}
}

func summarizeText(content string, limit int) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return "Reminder"
	}
	runes := []rune(content)
	if limit > 0 && len(runes) > limit {
		return string(runes[:limit]) + "..."
	}
	return content
}

// firstScheduleText is the text of a schedule's payload.
func firstScheduleText(content app.MessageContent) string {
	for _, part := range content.Parts {
		if part.Kind == app.MessagePartText {
			return part.Text
		}
	}
	return ""
}

// CancelSummary describes the reminder a cancel would remove, for
// the owner's approval prompt. Goal check-in reminders are not exposed.
func CancelSummary(host Host, ctx context.Context, reminderID string) (string, bool) {
	reminder, ok, err := host.Repository().GetReminder(ctx, strings.TrimSpace(reminderID))
	if err != nil || !ok || goal.IsCheckReminder(reminder.Text) {
		return "", false
	}
	due := reminder.DueTime
	if location, err := time.LoadLocation(strings.TrimSpace(reminder.Timezone)); err == nil {
		due = due.In(location)
	}
	summary := strings.TrimSpace(reminder.TextSummary)
	if summary == "" {
		summary = strings.TrimSpace(reminder.Text)
	}
	return fmt.Sprintf("取消定时任务：%s（%s）", summary, due.Format("2006-01-02 15:04")), true
}
