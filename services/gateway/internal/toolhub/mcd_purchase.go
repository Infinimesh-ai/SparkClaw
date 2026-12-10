package toolhub

import (
	"context"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
)

// The McDonald's ordering Workflow reads the run's bound selection through
// these hub methods; the tools themselves live in toolhub/mcd.

func (h *ToolHub) MCDPurchaseArguments() (map[string]any, error) {
	if h.mcdSelection() == nil {
		return nil, errors.New("mcd_purchase_unavailable")
	}
	return h.mcdSelection().PurchaseArguments()
}
func (h *ToolHub) MCDPreparedQuote() (map[string]any, error) {
	if h.mcdSelection() == nil {
		return nil, errors.New("mcd_purchase_unavailable")
	}
	return h.mcdSelection().PreparedQuote()
}
func (h *ToolHub) MCDOrderingAvailable() bool {
	return h.mcdSelection() != nil && h.requireResource("mcd.purchase.commit") == nil && h.mcdSelection().OrderingAvailable()
}
func (h *ToolHub) MCDStatusAvailable() bool {
	return h.mcdSelection() != nil && h.requireResource("mcd.purchase.status") == nil && h.mcdSelection().StatusAvailable()
}

// MCDRequestsRemaining lets the ordering Workflow keep optional reads within
// the execution's provider-request aggregate; it never reserves or refunds.
func (h *ToolHub) MCDRequestsRemaining(ctx context.Context) (int, error) {
	if h.mcdSelection() == nil {
		return 0, errors.New("mcd_selection_unavailable")
	}
	return h.mcdSelection().RequestsRemaining(ctx)
}
func (h *ToolHub) MCDRequestCosts() mcddining.OrderRequestCosts { return mcddining.OrderRequestCosts{} }
