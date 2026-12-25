package main

import (
	"context"
	"fmt"
	"io"

	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// What chat does when its run waits for an approval.
const (
	approvalReturn  = "return"  // print the pending approvals and exit
	approvalWait    = "wait"    // print them and keep following the run
	approvalApprove = "approve" // approve them and keep following the run
	approvalReject  = "reject"  // reject them and keep following the run
)

func validApprovalMode(mode string) bool {
	switch mode {
	case approvalReturn, approvalWait, approvalApprove, approvalReject:
		return true
	}
	return false
}

// requester is the part of the link client the approval step uses.
type requester interface {
	Request(ctx context.Context, op string, params, out any) error
}

// approvalPending handles a run that reported approval_pending. A domain
// backend reports that state in a "state" event or in a "final" one, and a
// probe that only waited for the last "final" never returned. It prints each
// pending approval of the run once, decides it when mode says so, and reports
// whether chat should stop following the run.
func approvalPending(ctx context.Context, c requester, mode, sessionID, runID string, seen map[string]bool, out io.Writer) (bool, error) {
	var list contract.ApprovalListResult
	if err := c.Request(ctx, contract.OpApprovalList, contract.ApprovalListParams{SessionID: sessionID, Pending: true}, &list); err != nil {
		return false, err
	}
	for _, a := range list.Approvals {
		if (a.RunID != "" && a.RunID != runID) || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		fmt.Fprintf(out, "approval pending %s: %s (tool %s, risk %s)\n", a.ID, a.Title, a.ToolName, a.Risk)
		if mode != approvalApprove && mode != approvalReject {
			continue
		}
		var decided contract.ApprovalResolveResult
		if err := c.Request(ctx, contract.OpApprovalResolve, contract.ApprovalResolveParams{
			ApprovalID: a.ID, Decision: mode, IdempotencyKey: "link-probe-" + a.ID + "-" + mode,
		}, &decided); err != nil {
			return false, err
		}
		fmt.Fprintf(out, "approval %s: %s\n", a.ID, decided.Approval.Status)
	}
	if mode == approvalReturn {
		fmt.Fprintf(out, "run %s waits for approval; decide with -approval approve|reject, or approval.resolve from a device\n", runID)
		return true, nil
	}
	return false, nil
}
