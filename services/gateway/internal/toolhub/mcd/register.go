// Package mcd is the McDonald's ordering tool domain: selection reads, cart
// drafts, quotes and the approved purchase, callable only by the
// dining.mcd_order Workflow.
package mcd

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Host is the hub a McDonald's tool runs against: core.Host plus the ordering
// resource, which core does not know.
type Host interface {
	core.Host
	// MCDSelection is the McDonald's ordering resource of the run's execution
	// scope or hub; nil when none is bound.
	MCDSelection() *mcddining.Selection
}

// hub is the Host a McDonald's tool runs against.
type hub struct{ Host }

// Register declares the McDonald's tools with the hub.
func Register(registrar core.Registrar) {
	registrations := map[string]core.Registration{
		"mcd.selection.read":  mcdReadRegistration(),
		"mcd.cart.read":       mcdCartRegistration("read"),
		"mcd.cart.write":      mcdCartRegistration("write"),
		"mcd.quote.prepare":   mcdCartRegistration("quote"),
		"mcd.purchase.commit": mcdPurchaseRegistration(true),
		"mcd.purchase.status": mcdPurchaseRegistration(false),
	}
	definitions := append([]app.ToolDefinition{mcdReadDefinition()}, mcdCartDefinitions()...)
	for _, definition := range append(definitions, mcdPurchaseDefinitions()...) {
		registration, ok := registrations[definition.Name]
		if !ok {
			panic("toolhub/mcd: definition " + definition.Name + " has no registration")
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
