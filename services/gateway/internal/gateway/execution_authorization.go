package gateway

import (
	"slices"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
)

// executionAuthorization is trusted local state derived only from the
// device the link connector authenticated (its Principal and declared
// conditions). It is never decoded from a request.
type executionAuthorization struct {
	AllowMCDSelection bool
	AllowMCDPrepare   bool
	AllowMCDPurchase  bool
	AllowMCDStatus    bool
}

// The McDonald's reverse operations a desktop serves from its built-in
// browser (link contract section 7).
const (
	linkReverseMCDAccountEnsure   = "mcd.account.ensure"
	linkReverseMCDCheckoutPrepare = "mcd.checkout.prepare"
	linkReverseMCDCheckoutCommit  = "mcd.checkout.commit"
	linkReverseMCDCheckoutAbort   = "mcd.checkout.abort"
	linkReverseMCDOperationStatus = "mcd.operation.status"
	linkReverseMCDOrdersQuery     = "mcd.orders.query"
)

// linkExecutionAuthorization is the McDonald's ordering a run started by
// this device may use (design 3.9: every feature is open unless the device
// lacks the condition). Ordering needs the browser surface and the reverse
// operations the device declared at hello, and stays behind the backend's
// own configuration switches.
func (s *Server) linkExecutionAuthorization(p link.Principal, reverse []string) executionAuthorization {
	var a executionAuthorization
	serves := func(ops ...string) bool {
		for _, op := range ops {
			if !slices.Contains(reverse, op) {
				return false
			}
		}
		return true
	}
	mcd := s.cfg.MCDSelection.Enabled && s.mcdSelection != nil && p.Conditions.BrowserSurface
	a.AllowMCDStatus = mcd && serves(linkReverseMCDOperationStatus, linkReverseMCDOrdersQuery)
	a.AllowMCDSelection = mcd && serves(linkReverseMCDAccountEnsure)
	a.AllowMCDPrepare = a.AllowMCDSelection && s.cfg.MCDSelection.CartEnabled && serves(linkReverseMCDCheckoutPrepare, linkReverseMCDCheckoutAbort, linkReverseMCDOperationStatus)
	a.AllowMCDPurchase = a.AllowMCDPrepare && s.cfg.MCDSelection.PurchaseEnabled && serves(linkReverseMCDCheckoutCommit, linkReverseMCDOrdersQuery)
	return a
}

// linkDeviceReverse lists the reverse operations the device serves on its
// open connections.
func (s *Server) linkDeviceReverse(req *link.Request) []string {
	if req.Conn != nil {
		return slices.Clone(req.Conn.Reverse)
	}
	if s.link == nil {
		return nil
	}
	var out []string
	for _, conn := range s.link.service.Connections(req.Principal.DeviceID) {
		for _, op := range conn.Reverse {
			if !slices.Contains(out, op) {
				out = append(out, op)
			}
		}
	}
	return out
}
