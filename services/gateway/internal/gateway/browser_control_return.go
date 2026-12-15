package gateway

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
)

const (
	browserControlReturnInterval = 2 * time.Second
	browserControlReturnTimeout  = 20 * time.Second
)

// StartBrowserControlReturnWatch continues a run that waits because the
// owner took the backend browser's page with the browser's control swap
// button, once the owner hands the page back with the same button: the hand
// back is the approval box's 已完成. The desktop's built-in browser decides
// that approval itself, so only backend handoffs are watched. The goroutine
// ends with ctx and is awaited by WaitForBackgroundWork.
func (s *Server) StartBrowserControlReturnWatch(ctx context.Context) {
	if s.tools == nil {
		return
	}
	s.streamWG.Add(1)
	go func() {
		defer s.streamWG.Done()
		ticker := time.NewTicker(browserControlReturnInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.checkBrowserControlReturns(ctx)
			}
		}
	}()
}

func (s *Server) checkBrowserControlReturns(ctx context.Context) {
	reporter, ok := s.tools.BrowserAutomation().(browserautomation.OwnerControlReporter)
	if !ok {
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, browserControlReturnTimeout)
	defer cancel()
	blocks, err := s.store.ListBrowserLoginBlocks(checkCtx, "", app.BrowserHandoffStatusWaitingOwner)
	if err != nil {
		return
	}
	for _, block := range blocks {
		if !browserControlReturned(checkCtx, reporter, block) {
			continue
		}
		principal := requestPrincipal{OwnerID: block.OwnerID, ActorID: block.OwnerID, Authenticated: true}
		if principal.OwnerID == "" {
			principal = defaultRequestPrincipal()
		}
		if _, err := s.resolveApprovalFor(checkCtx, principal, block.ApprovalID, app.ApprovalStatusApproved, approvalDecisionInput{}, nil); err != nil {
			var happy *happyPlanApprovalPending
			if asHappy(err, &happy) {
				happy.unlock()
			}
			slog.Warn("browser control return did not continue the run", "approval_id", block.ApprovalID, "error", err)
		}
	}
}

// browserControlReturned reports whether the owner handed back the backend
// browser page of a takeover handoff: the session the run used is still the
// backend's current session and its pages are the task's again.
func browserControlReturned(ctx context.Context, reporter browserautomation.OwnerControlReporter, block app.BrowserLoginBlock) bool {
	if block.Reason != app.BrowserHandoffReasonOwnerTakeover || block.ApprovalID == "" ||
		block.BrowserProfileID == browserhost.EmbeddedProfileID {
		return false
	}
	args := map[string]any{"owner_id": block.OwnerID}
	if block.BrowserProfileID != "" {
		args["browser_profile_id"] = block.BrowserProfileID
	}
	held, generation, err := reporter.OwnerHoldsControl(ctx, args)
	if err != nil {
		if !errors.Is(err, browserautomation.ErrNoBrowserSession) {
			slog.Debug("backend browser control status unavailable", "error", err)
		}
		return false
	}
	return !held && block.SessionGeneration != 0 && uint64(generation) == block.SessionGeneration
}
