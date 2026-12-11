package toolhub

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/remindertarget"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/schedule"
)

// ScheduleRegistry builds the schedule registry with the connector-gated
// endpoint registry so schedule admission honors the owner's opt-out; with no
// gate wired, third-party return routes fail closed (schedule.Host).
func (h *ToolHub) ScheduleRegistry() *messagecontrol.ScheduleRegistry {
	endpoints := messagecontrol.NewEndpointRegistry(h.store)
	if h.connectorGate != nil {
		endpoints.WithChannelEnabled(h.connectorGate)
	}
	return messagecontrol.NewScheduleRegistry(h.store).WithEndpoints(endpoints)
}

// ReminderTargets resolves external reminder targets (schedule.Host).
func (h *ToolHub) ReminderTargets() *remindertarget.Resolver {
	return h.reminders
}

// SessionVisibleToOwner reports whether a session belongs to an owner (schedule.Host).
func (h *ToolHub) SessionVisibleToOwner(ctx context.Context, sessionID, ownerID string) (bool, error) {
	return h.sessionVisibleToOwner(ctx, sessionID, ownerID)
}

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
