package mcd

import (
	"errors"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolmcd "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (s *mcdOrderStage) guard() error {
	if !workflowprofile.OwnerFormAvailable(s.run, s.hub) {
		s.state.StopReply = "请在 SparkX 客户端点餐"
		return nil
	}
	if toolmcd.StatusAvailable(s.hub) {
		status, err := s.tool(toolspec.MCDPurchaseStatus, nil)
		if err != nil {
			s.state.StopReply = "上一单付款结果尚未确认，暂不能再次下单"
			if err.Error() == "mcd_status_unavailable_without_pending_purchase" {
				s.state.StopReply = McdUnavailable
			}
			return nil
		}
		state := McdText(status["state"])
		if state != "" {
			if reply, verified := McdTerminalReply(status); verified {
				s.state.PriorReply = "上一单已确认：" + reply
			} else if status["non_dispatch_proven"] != true {
				s.state.StopReply = "上一单付款结果尚未确认，暂不能再次下单"
				return nil
			}
		}
		policy := McdMap(status["policy"])
		if len(policy) == 0 {
			snapshot, err := s.tool(toolspec.MCDPurchaseStatus, map[string]any{"operation": "policy"})
			if err != nil {
				s.state.StopReply = McdUnavailable
				return nil
			}
			policy = McdMap(snapshot["policy"])
		}
		s.state.MaxOrderCents = McdInt(policy["max_order_cents"])
	}
	if !toolmcd.OrderingAvailable(s.hub) || s.state.MaxOrderCents <= 0 {
		s.state.StopReply = McdUnavailable
	}
	return nil
}

func (s *mcdOrderStage) lastPaymentCall() (*app.ToolCall, int, error) {
	calls, err := s.runtime.Store().ListToolCalls(s.ctx, s.run.SessionID)
	if err != nil {
		return nil, 0, err
	}
	var last *app.ToolCall
	count := 0
	for i := range calls {
		c := &calls[i]
		if c.RunID == s.run.ID && c.WorkflowNodeID == "pay" && c.Tool == toolspec.MCDPurchaseCommit {
			count++
			if last == nil || c.StartedAt.After(last.StartedAt) {
				last = c
			}
		}
	}
	return last, count, nil
}

func (s *mcdOrderStage) pay() error {
	if s.state.PaymentQueued {
		last, count, err := s.lastPaymentCall()
		if err != nil {
			return err
		}
		if last == nil {
			return errors.New("mcd_payment_call_missing")
		}
		if last.ApprovalID != "" {
			approval, ok, err := s.runtime.Store().GetApproval(s.ctx, last.ApprovalID)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("mcd_payment_approval_missing")
			}
			if approval.Status == app.ApprovalStatusRejected {
				s.state.StopReply = McdCancelled
				return nil
			}
			if approval.Status == app.ApprovalStatusPending {
				return errors.New("mcd_payment_pending")
			}
		}
		if last.Error == "mcd_changed_quote_requires_new_approval" && count < McdMaxPaymentApprovals {
			// Refresh has aborted the old epoch and changed the immutable review. Only
			// a newly displayed approval can authorize this new content.
			s.state.PaymentQueued = false
		} else {
			s.state.PaymentFinished = true
			return nil
		}
	}
	args, err := toolmcd.PurchaseArguments(s.hub)
	if err != nil {
		return err
	}
	quote, err := toolmcd.PreparedQuote(s.hub)
	if err != nil || !McdQuoteMatchesPlan(s.state, quote) || !McdCouponQuoteValid(s.state.Lines, quote, s.state.LimitCents) {
		return errors.New("mcd_payment_quote_changed")
	}
	s.state.Quote = quote
	if args["payment_method"] != "ARCHCARD" || McdInt(args["amount_cents"]) > s.state.LimitCents {
		return errors.New("mcd_payment_limit_changed")
	}
	s.state.PaymentQueued = true
	_, err = s.tool(toolspec.MCDPurchaseCommit, args)
	return err
}

func (s *mcdOrderStage) settle() error {
	if !s.state.PaymentQueued || s.state.StopReply == McdCancelled {
		if s.state.QuoteCount > 0 {
			result, err := s.tool(toolspec.MCDQuotePrepare, map[string]any{"operation": "checkout_abort"})
			if err != nil || result["non_dispatch_proven"] != true {
				s.state.StopReply = "订单准备状态尚未确认，暂不能再次下单"
				return nil
			}
		}
		if s.state.StopReply == "" {
			s.state.StopReply = McdCancelled
		}
		return nil
	}
	if reply, settled, err := s.settleUndispatchedPayment(); err != nil || settled {
		s.state.StopReply = reply
		return err
	}
	var paid map[string]any
	for i, delay := range McdSettleDelays {
		if i > 0 {
			if deadline, ok := s.ctx.Deadline(); ok && time.Until(deadline) <= delay {
				break
			}
			timer := time.NewTimer(delay)
			select {
			case <-s.ctx.Done():
				timer.Stop()
				s.state.StopReply = McdUnknown
				return nil
			case <-timer.C:
			}
		}
		status, err := s.tool(toolspec.MCDPurchaseStatus, nil)
		if err != nil {
			continue
		}
		if status["non_dispatch_proven"] == true {
			s.state.StopReply = McdUserActionReason(McdText(status["stop_reason"]))
			return nil
		}
		if reply, verified := McdTerminalReply(status); verified {
			if status["state"] == "CANCELLED" || McdText(status["pickup_code"]) != "" {
				s.state.StopReply = reply
				return nil
			}
			paid = status
		}
	}
	if paid != nil {
		s.state.StopReply, _ = McdTerminalReply(paid)
	} else {
		s.state.StopReply = McdUnknown
	}
	return nil
}

// settleUndispatchedPayment handles a commit call that failed before it could
// dispatch: an expired quote whose refresh was not possible, changed content
// after the last allowed approval, or an authority mismatch. The selection
// refuses to abort once a commit started, and an abort succeeds only after
// both ledgers record the preparation as aborted before any write. Any other
// outcome falls through to bounded status reconciliation.
func (s *mcdOrderStage) settleUndispatchedPayment() (string, bool, error) {
	last, _, err := s.lastPaymentCall()
	if err != nil || last == nil || last.Error == "" || toolCallCompleted(*last) {
		return "", false, err
	}
	result, err := s.tool(toolspec.MCDQuotePrepare, map[string]any{"operation": "checkout_abort"})
	if err != nil || result["non_dispatch_proven"] != true {
		return "", false, nil
	}
	switch last.Error {
	case "mcd_quote_refresh_limit_or_deadline", "mcd_pickup_refresh_requires_recovery", "mcd_refresh_snapshot_missing", "mcd_refresh_receipt_missing", "mcd_pickup_refresh_invalid":
		return "未下单：报价已过期，请重新点餐", true, nil
	case "mcd_changed_quote_requires_new_approval":
		return "未下单：报价已变化，请重新点餐", true, nil
	}
	return "未下单：付款未发起，请重新点餐", true, nil
}
