package toolhub

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/schedule"
)

// The schedule domain lives in toolhub/schedule. These two entry points stay
// on the hub because the Runtime asks them of any tool call while it builds
// the policy context and the approval prompt, and the core does not import a
// domain package.

// ReminderTargetsOtherConversation reports whether a reminders.create or
// reminders.update call would deliver to a conversation other than the one it
// was created from. Policy uses it to require approval of that target when the
// schedule is created, so due-time delivery needs no further approval.
func (h *ToolHub) ReminderTargetsOtherConversation(ctx context.Context, tool string, args map[string]any, sessionID string) (bool, error) {
	return schedule.TargetsOtherConversation(h, ctx, tool, args, sessionID)
}

// ReminderCancelSummary describes the reminder a cancel would remove, for
// the owner's approval prompt. Goal check-in reminders are not exposed.
func (h *ToolHub) ReminderCancelSummary(ctx context.Context, reminderID string) (string, bool) {
	return schedule.CancelSummary(h, ctx, reminderID)
}
