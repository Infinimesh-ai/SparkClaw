package mcd

import (
	"context"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
)

// OrderingHost is what the ordering Workflow reads of the hub: the selection
// bound to the run and whether the run's execution scope can run a tool.
type OrderingHost interface {
	MCDSelection() *mcddining.Selection
	ToolResourceAvailable(name string) bool
}

// PurchaseArguments are the arguments of the purchase the selection prepared.
func PurchaseArguments(host OrderingHost) (map[string]any, error) {
	if selection := host.MCDSelection(); selection != nil {
		return selection.PurchaseArguments()
	}
	return nil, errors.New("mcd_purchase_unavailable")
}

// PreparedQuote is the quote of the purchase the selection prepared.
func PreparedQuote(host OrderingHost) (map[string]any, error) {
	if selection := host.MCDSelection(); selection != nil {
		return selection.PreparedQuote()
	}
	return nil, errors.New("mcd_purchase_unavailable")
}

// OrderingAvailable reports whether the run can commit a purchase.
func OrderingAvailable(host OrderingHost) bool {
	selection := host.MCDSelection()
	return selection != nil && host.ToolResourceAvailable("mcd.purchase.commit") && selection.OrderingAvailable()
}

// StatusAvailable reports whether the run can read a purchase's status.
func StatusAvailable(host OrderingHost) bool {
	selection := host.MCDSelection()
	return selection != nil && host.ToolResourceAvailable("mcd.purchase.status") && selection.StatusAvailable()
}

// RequestsRemaining lets the ordering Workflow keep optional reads within the
// execution's provider-request aggregate; it never reserves or refunds.
func RequestsRemaining(ctx context.Context, host OrderingHost) (int, error) {
	if selection := host.MCDSelection(); selection != nil {
		return selection.RequestsRemaining(ctx)
	}
	return 0, errors.New("mcd_selection_unavailable")
}
