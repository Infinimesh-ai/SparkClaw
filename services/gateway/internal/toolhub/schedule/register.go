// Package schedule is the schedule tool domain: creating, listing, updating
// and cancelling the owner's scheduled tasks (reminders) in the Schedule
// Registry.
package schedule

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/remindertarget"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Resource is the execution-scope resource the schedule tools need. Execution
// scopes have no admitted schedule repository, so they refuse these tools.
const Resource = "workbench schedule repository"

// Host is the hub a schedule tool runs against: core.Host plus the schedule
// registry, the reminder target resolver and the session visibility check.
type Host interface {
	core.Host
	// ScheduleRegistry is the schedule registry with the connector-gated
	// endpoint registry.
	ScheduleRegistry() *messagecontrol.ScheduleRegistry
	// ReminderTargets resolves an external reminder channel and recipient.
	ReminderTargets() *remindertarget.Resolver
	// SessionVisibleToOwner reports whether a session belongs to an owner.
	SessionVisibleToOwner(ctx context.Context, sessionID, ownerID string) (bool, error)
}

// hub is the Host a schedule tool runs against.
type hub struct{ Host }

// Register declares the schedule tools with the hub.
func Register(registrar core.Registrar) {
	registrations := map[string]core.Registration{
		"reminders.create": core.WorkflowRegistration(scheduleRegistration(hubRun(func(h hub, ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
			return h.remindersCreate(ctx, args, sessionID, runID)
		})), app.ToolCapabilityScheduleManage,
			map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationCreate)},
			"Create a scheduled task in the existing Schedule Registry.", "Use only for schedule.manage create operations.", "Do not use to list, update, or cancel schedules.", app.ToolEffectLocalWrite),
		"reminders.list": listRegistration(),
		"reminders.update": core.WorkflowRegistration(scheduleRegistration(hubRun(func(h hub, ctx context.Context, args map[string]any, sessionID, _ string) (core.Result, error) {
			return h.remindersUpdate(ctx, args, sessionID)
		})), app.ToolCapabilityScheduleManage,
			map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationEdit), "stage": "mutate"},
			"Update an existing scheduled task through the Schedule Registry.", "Use only for schedule.manage edit operations.", "Do not create or cancel schedules.", app.ToolEffectLocalWrite),
		"reminders.cancel": core.WorkflowRegistration(scheduleRegistration(hubRun(func(h hub, ctx context.Context, args map[string]any, sessionID, _ string) (core.Result, error) {
			return h.remindersCancel(ctx, args, sessionID)
		})), app.ToolCapabilityScheduleManage,
			map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationDelete), "stage": "mutate"},
			"Cancel an existing scheduled task.", "Use only for schedule.manage delete operations.", "Do not permanently remove schedule history.", app.ToolEffectLocalWrite),
	}
	for _, definition := range definitions() {
		registration, ok := registrations[definition.Name]
		if !ok {
			panic("toolhub/schedule: definition " + definition.Name + " has no registration")
		}
		registrar.Register(core.Tool{Definition: definition, Registration: registration})
	}
}

func remindersEnabled(cfg config.Config) bool {
	return cfg.Tools.Reminders.Enabled
}

func scheduleRegistration(run core.Executor) core.Registration {
	return core.Registration{Resource: Resource, Enabled: remindersEnabled, Run: run}
}

func listRegistration() core.Registration {
	registration := core.WorkflowRegistration(
		scheduleRegistration(hubRun(func(h hub, ctx context.Context, args map[string]any, sessionID, _ string) (core.Result, error) {
			return h.remindersList(ctx, args, sessionID)
		})),
		app.ToolCapabilityScheduleManage, map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationRead)},
		"List scheduled tasks visible to the current session owner.",
		"Use for schedule.manage reads and as the required discovery stage before edit or delete.",
		"Do not mutate schedule state.", app.ToolEffectLocalRead,
	)
	registration.Capabilities = []app.CapabilityDescriptor{
		{Name: app.ToolCapabilityScheduleManage, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationRead)}},
		{Name: app.ToolCapabilityScheduleManage, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationEdit), "stage": "discover"}},
		{Name: app.ToolCapabilityScheduleManage, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(app.RouteOperationDelete), "stage": "discover"}},
	}
	return registration
}

// hubRun lifts a handler that needs the context, arguments, session and run
// into a core.Executor.
func hubRun(fn func(hub, context.Context, map[string]any, string, string) (core.Result, error)) core.Executor {
	return func(host core.Host, ctx context.Context, _ string, args map[string]any, sessionID, runID string) (core.Result, error) {
		return fn(hub{host.(Host)}, ctx, args, sessionID, runID)
	}
}
