// Package medicine is the medicine tool domain: the owner's medicine box
// read and batch write, and named-medicine information.
package medicine

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	medicinesvc "github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Host is the hub a medicine tool runs against: core.Host plus the medicine
// box service, which core does not know.
type Host interface {
	core.Host
	// MedicineService is the backend-owned medicine box service; nil when no
	// medicine repository is wired.
	MedicineService() *medicinesvc.Service
}

// hub is the Host a medicine tool runs against.
type hub struct{ Host }

// Register declares the medicine tools with the hub.
func Register(registrar core.Registrar) {
	registrations := map[string]core.Registration{
		"medicine.box.read":  core.WorkflowRegistration(core.Registration{Run: hubRun(hub.medicineRead)}, app.ToolCapabilityMedicineRead, nil, "Read medicine records.", "Use for an owner-scoped medicine workflow.", "Never infer records.", app.ToolEffectLocalRead),
		"medicine.box.write": core.WorkflowRegistration(core.Registration{Run: hubRun(hub.medicineWrite)}, app.ToolCapabilityMedicineWrite, nil, "Commit one complete medicine batch.", "Use after frozen fields are complete and validated.", "Never write partial or unresolved drafts.", app.ToolEffectLocalWrite),
		"medicine.drug_info": core.WorkflowRegistration(core.Registration{Run: hubRun(hub.medicineDrugInfo)}, app.ToolCapabilityMedicineInfo, nil, "Read named medicine information.", "Use for medicine knowledge and current public facts.", "Never read private inventory.", app.ToolEffectExternalRead),
	}
	for _, definition := range medicineToolDefinitions() {
		registration, ok := registrations[definition.Name]
		if !ok {
			panic("toolhub/medicine: definition " + definition.Name + " has no registration")
		}
		registrar.Register(core.Tool{Definition: definition, Registration: registration})
	}
}

// hubRun lifts a handler that needs the context, arguments, session and run
// into a core.Executor.
func hubRun(fn func(hub, context.Context, map[string]any, string, string) (core.Result, error)) core.Executor {
	return func(host core.Host, ctx context.Context, _ string, args map[string]any, sessionID, runID string) (core.Result, error) {
		return fn(hub{host.(Host)}, ctx, args, sessionID, runID)
	}
}

func medicineToolDefinitions() []app.ToolDefinition {
	return []app.ToolDefinition{
		{Name: "medicine.box.read", Description: "Read the authenticated owner's authoritative medicine inventory.", InputSchema: core.Schema("object", nil, map[string]any{}), OutputSchema: core.ObjectValueSchema(), Idempotent: true, TimeoutMS: 10000, Sandbox: "forbidden", Audit: "always"},
		{Name: "medicine.box.write", Description: "Commit one complete Runtime-bound medicine batch atomically.", InputSchema: core.Schema("object", []string{"batch"}, map[string]any{"batch": core.ObjectValueSchema()}), OutputSchema: core.ObjectValueSchema(), ArgumentsImmutable: true, Idempotent: true, TimeoutMS: 10000, Sandbox: "forbidden", Audit: "always"},
		{Name: "medicine.drug_info", Description: "Answer one named-medicine question using a bounded source decision and current Info evidence when needed.", InputSchema: core.Schema("object", []string{"query", "today"}, map[string]any{"query": core.StringSchema(), "today": core.StringSchema()}), OutputSchema: core.ObjectValueSchema(), Idempotent: true, TimeoutMS: 120000, Sandbox: "forbidden", Audit: "always"},
	}
}
