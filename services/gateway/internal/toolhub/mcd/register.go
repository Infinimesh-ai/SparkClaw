// Package mcd is the McDonald's ordering tool domain: selection reads, cart
// drafts, quotes and the approved purchase, callable only by the
// dining.mcd_order Workflow.
package mcd

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// hub is the Host a McDonald's tool runs against.
type hub struct{ core.Host }

// Register declares the McDonald's tools with the hub.
func Register(registrar core.Registrar) {
	registrations := map[string]core.Registration{
		"mcd.selection.read":  mcdBacked(mcdReadRegistration()),
		"mcd.cart.read":       mcdBacked(mcdCartRegistration("read")),
		"mcd.cart.write":      mcdBacked(mcdCartRegistration("write")),
		"mcd.quote.prepare":   mcdBacked(mcdCartRegistration("quote")),
		"mcd.purchase.commit": mcdBacked(mcdPurchaseRegistration(true)),
		"mcd.purchase.status": mcdBacked(mcdPurchaseRegistration(false)),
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

// mcdBacked binds a McDonald's tool to the selection backend it needs; its
// authorization bit is the toolspec Grant.
func mcdBacked(registration core.Registration) core.Registration {
	registration.Available = func(host core.Host) bool { return host.MCDSelection() != nil }
	return registration
}

// hubRun lifts a handler that needs the context, arguments, session and run
// into a core.Executor.
func hubRun(fn func(hub, context.Context, map[string]any, string, string) (core.Result, error)) core.Executor {
	return func(host core.Host, ctx context.Context, _ string, args map[string]any, sessionID, runID string) (core.Result, error) {
		return fn(hub{host}, ctx, args, sessionID, runID)
	}
}
