package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

const browserHandoffTransitionLease = 2 * time.Minute

func (r Runtime) recordBrowserLoginBlockFromToolCall(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, sessionID, runID, goal string, plan toolPlan, call app.ToolCall) (app.BrowserLoginBlock, bool, error) {
	if !workflowprofile.ToolCallCompleted(call) {
		return app.BrowserLoginBlock{}, false, nil
	}
	assessment, observed, needed, err := handoff.LoginChallenge(call, plan.Args, func() ([]app.ToolCall, error) {
		storedCalls, err := r.store.ListToolCalls(ctx, sessionID)
		return toolCallsForRun(storedCalls, runID), err
	})
	if assessment.Type == "" {
		return app.BrowserLoginBlock{}, false, nil
	}
	assessment.SessionID, assessment.RunID, assessment.Actor = sessionID, runID, "runtime"
	r.addAudit(ctx, assessment)
	if err != nil {
		return app.BrowserLoginBlock{}, false, err
	}
	if !needed || observed.LoginHandoffURL == "" {
		return app.BrowserLoginBlock{}, false, nil
	}
	existing, hasExisting, err := r.store.FindActiveBrowserLoginBlock(ctx, sessionID)
	if err != nil {
		return app.BrowserLoginBlock{}, false, err
	}
	sameRun := hasExisting && existing.RunID == runID
	block := app.BrowserLoginBlock{}
	if sameRun {
		block = existing
	}
	block.SessionID = sessionID
	block.RunID = runID
	block.SchemaVersion = app.BrowserHandoffSchemaVersion
	block.Status = app.BrowserLoginBlockStatusWaiting
	block.OriginalGoal = goal
	block.ResumeTool, block.ResumeArgs, block.LoginHandoffURL = observed.ResumeTool, observed.ResumeArgs, observed.LoginHandoffURL
	block.OwnerID, block.BrowserProfileID = observed.OwnerID, observed.BrowserProfileID
	block.SiteOrigin, block.SiteRealm, block.AccountHint = observed.SiteOrigin, observed.SiteRealm, observed.AccountHint
	block.BrowserAuthStatus, block.LastError = observed.BrowserAuthStatus, observed.LastError
	block.SessionGeneration = observed.SessionGeneration
	block.Reason, block.Detail = observed.Reason, observed.Detail
	block.LastToolCallID = call.ID
	// A challenge while the hidden session revalidates the owner's sign-in
	// means the sign-in did not carry over.
	if sameRun && existing.Status == app.BrowserHandoffStatusValidatingHidden && block.LastError == "" {
		block.LastError = "browser_login_profile_continuity_lost"
	}
	if run, ok, err := r.store.GetRun(ctx, runID); err != nil {
		return app.BrowserLoginBlock{}, false, err
	} else if ok && run.Workflow != nil {
		block.WorkflowID = run.Workflow.Plan.ProfileID
		block.WorkflowRevision = run.Workflow.Plan.ProfileRevision
		if len(run.Workflow.ActiveNodeIDs) == 1 {
			block.WorkflowNodeID = run.Workflow.ActiveNodeIDs[0]
		}
		if run.Workflow.Browser != nil {
			block.Target = run.Workflow.Browser.Target
		}
	}
	block.ResolvedAt = nil
	if sameRun {
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, existing.Version)
	} else {
		block, err = r.store.SaveBrowserLoginBlock(ctx, block)
	}
	if err != nil {
		return app.BrowserLoginBlock{}, false, err
	}
	r.auditLoginBlock(ctx, sessionID, runID, "browser_login_block.created", block.SiteOrigin, block, map[string]any{"tool_call_id": call.ID})
	if run, ok, err := r.store.GetRun(ctx, runID); err != nil {
		return app.BrowserLoginBlock{}, false, err
	} else if ok {
		if block, err = r.ensureBrowserHandoffApproval(ctx, run, block); err != nil {
			return app.BrowserLoginBlock{}, false, err
		}
	}

	return block, true, nil
}

// loginHandoffProfile is the Profile of a Workflow that pauses for a login
// handoff, with its revision: the given revision (the one the run started
// with) while it is registered, the current one when none is given.
func (r Runtime) loginHandoffProfile(id app.WorkflowID, revision ...int) (workflowprofile.LoginHandoffProfile, int, bool) {
	profile, err := r.profiles.Get(id, revision...)
	if err != nil {
		return nil, 0, false
	}
	handoff, ok := profile.(workflowprofile.LoginHandoffProfile)
	return handoff, profile.Revision(), ok
}

// anyLoginHandoffProfile serves a handoff whose run has no Workflow (from
// before Workflows were persisted); every such Profile reads a sign-in the
// same way.
func (r Runtime) anyLoginHandoffProfile() workflowprofile.LoginHandoffProfile {
	for _, profile := range r.profiles.sortedProfiles() {
		if handoff, ok := profile.(workflowprofile.LoginHandoffProfile); ok {
			return handoff
		}
	}
	return nil
}

func (r Runtime) resumeBrowserLoginBlock(ctx context.Context, sessionID, userReply string, emit StreamHandler) (Result, bool, error) {
	return r.resumeBrowserLoginBlockWith(ctx, sessionID, userReply, "", emit)
}

// resumeBrowserLoginBlockWith continues the session's active handoff from
// the owner's chat reply or, for a handoff that waits on the approval box,
// from the box's typed decision. A chat message does not answer a handoff
// that waits on the box; it is an ordinary message.
func (r Runtime) resumeBrowserLoginBlockWith(ctx context.Context, sessionID, userReply, decision string, emit StreamHandler) (Result, bool, error) {
	block, ok, err := r.store.FindActiveBrowserLoginBlock(ctx, sessionID)
	if err != nil {
		return Result{}, false, err
	}
	if !ok {
		return Result{}, false, nil
	}
	if decision == "" && block.ApprovalID != "" && block.Status == app.BrowserHandoffStatusWaitingOwner {
		return Result{}, false, nil
	}
	run, ok, err := r.store.GetRun(ctx, block.RunID)
	if err != nil {
		return Result{}, true, fmt.Errorf("load browser handoff run: %w", err)
	}
	if !ok || run.SessionID != sessionID {
		r.finishBrowserLoginBlockTerminal(ctx, block, app.BrowserLoginBlockStatusFailed,
			"original run for browser login block was not found", userReply)
		return Result{}, false, nil
	}
	if guard, ok := ctx.Value(workbenchContinuationKey{}).(WorkbenchContinuation); ok {
		next, beginErr := guard(ctx, run)
		if errors.Is(beginErr, ErrWorkbenchContinuationClosed) {
			if err := r.retireClosedWorkbenchBrowserBlock(ctx, run, block); err != nil {
				return Result{}, true, err
			}
			return Result{}, false, nil
		}
		if beginErr != nil {
			return Result{}, true, beginErr
		}
		ctx = next
	}
	// The integration run stays bound for the whole resume, through every
	// step below.
	ctx, endRun := r.bindIntegrationRun(ctx, run.ID)
	defer endRun()
	if run.Workflow != nil && run.Workflow.Browser != nil &&
		block.WorkflowID == run.Workflow.Plan.ProfileID &&
		block.WorkflowRevision == run.Workflow.Plan.ProfileRevision {
		block.Target = run.Workflow.Browser.Target
	}
	goal := strings.TrimSpace(block.OriginalGoal)
	if goal == "" {
		messages, err := r.store.ListMessages(ctx, sessionID)
		if err != nil {
			return Result{}, true, fmt.Errorf("load browser resume messages: %w", err)
		}
		goal = requestContentForRun(messages, run)
	}
	if goal == "" {
		goal = userReply
	}
	handoff := r.anyLoginHandoffProfile()
	if run.Workflow != nil {
		profile, _, ok := r.loginHandoffProfile(run.Workflow.Plan.ProfileID, run.Workflow.Plan.ProfileRevision)
		if !ok {
			if _, _, current := r.loginHandoffProfile(run.Workflow.Plan.ProfileID); current {
				// The Workflow still runs, but no longer at the revision
				// this run started with.
				return r.finishRetiredBrowserLoginHandoff(ctx, run, block, goal, userReply)
			}
			return r.finishUnexpectedBrowserLoginHandoff(ctx, run, block, goal, userReply)
		}
		handoff = profile
	}
	return r.resumeLoginBlockByStatus(ctx, handoff, run, block, goal, userReply, decision, emit)
}

// resumeLoginBlockByStatus continues a handoff from its persisted status:
// an interrupted transition is claimed and recovered, a waiting one reads
// the owner's reply.
func (r Runtime) resumeLoginBlockByStatus(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, block app.BrowserLoginBlock, goal, userReply, decision string, emit StreamHandler) (Result, bool, error) {
	switch block.Status {
	case app.BrowserHandoffStatusWaitingOwner:
		return r.resumeLoginBlockReply(ctx, handoff, run, block, goal, userReply, decision, emit)
	case app.BrowserHandoffStatusReopeningVisible, app.BrowserHandoffStatusValidatingVisible,
		app.BrowserHandoffStatusTransferring, app.BrowserHandoffStatusValidatingHidden,
		app.BrowserHandoffStatusResumingWorkflow:
	default:
		result, resultErr := r.resultForExistingRun(ctx, run)
		return result, true, resultErr
	}
	block, claimed, claimErr := r.claimBrowserHandoffTransition(ctx, block)
	if claimErr != nil {
		return r.browserHandoffConflictResult(ctx, run, claimErr)
	}
	if !claimed {
		result, resultErr := r.resultForExistingRun(ctx, run)
		return result, true, resultErr
	}
	switch block.Status {
	case app.BrowserHandoffStatusReopeningVisible:
		return r.reopenBrowserLoginBlock(
			ctx, handoff, run.SessionID, run, block, block.LastUserReply, nil, nil,
			workflowprofile.FirstNonEmptyString(block.LastError, "browser_login_recover_reopening_visible"),
		)
	case app.BrowserHandoffStatusValidatingVisible:
		return r.resumeVisibleLogin(ctx, handoff, run, block, goal, workflowprofile.FirstNonEmptyString(block.LastUserReply, userReply), emit)
	}
	interruptedCallID, err := r.browserHandoffInterruptedCallID(ctx, handoff, run, block)
	if err != nil {
		return Result{}, true, err
	}
	result, recoverErr := r.finishMatchedBrowserHandoffResume(ctx, handoff, run, goal, block, interruptedCallID, emit)
	return result, true, recoverErr
}

// resumeLoginBlockReply applies the owner's reply to a waiting handoff.
func (r Runtime) resumeLoginBlockReply(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, block app.BrowserLoginBlock, goal, userReply, decision string, emit StreamHandler) (Result, bool, error) {
	var replyStatus string
	switch decision {
	case browserHandoffDecisionCompleted:
		// The approval box's typed signal: the owner did the step.
		replyStatus = app.BrowserHandoffStatusValidatingVisible
		userReply = "approval:" + block.ApprovalID
	case browserHandoffDecisionCanceled:
		replyStatus = app.BrowserHandoffStatusCanceled
		userReply = "approval:" + block.ApprovalID
	default:
		_, replyStatus, _ = handoff.LoginReply(block, userReply, firstURL(userReply))
	}
	block.LastUserReply = userReply
	var err error
	switch replyStatus {
	case app.BrowserHandoffStatusWaitingOwner:
		block.LastError = "browser_login_explicit_confirmation_required"
		if block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version); err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
		summary := handoff.LoginMessage("confirm", block, "", "")
		result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, nil, nil)
		return result, true, resultErr
	case app.BrowserHandoffStatusCanceled:
		now := time.Now().UTC()
		block.Status = app.BrowserHandoffStatusCanceled
		block.LastError = "browser_login_canceled_by_owner"
		block.ResolvedAt = &now
		if block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version); err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
		result, resultErr := r.finishBrowserLoginCanceledRun(ctx, handoff, run, block)
		return result, true, resultErr
	case app.BrowserHandoffStatusReopeningVisible:
		block.Status = app.BrowserHandoffStatusReopeningVisible
		block.LastError = "user_reported_wrong_page"
		beginBrowserHandoffTransition(&block, r.instanceID)
		if block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version); err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
		return r.reopenBrowserLoginBlock(ctx, handoff, run.SessionID, run, block, userReply, nil, nil, "user_reported_wrong_page")
	}
	block.Status = app.BrowserHandoffStatusValidatingVisible
	block.LastError = ""
	beginBrowserHandoffTransition(&block, r.instanceID)
	if block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version); err != nil {
		return r.browserHandoffConflictResult(ctx, run, err)
	}
	return r.resumeVisibleLogin(ctx, handoff, run, block, goal, userReply, emit)
}

// resumeVisibleLogin checks the page the owner signed in on: its tab, the
// Workflow's frozen target, then its visible snapshot.
func (r Runtime) resumeVisibleLogin(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, block app.BrowserLoginBlock, goal, userReply string, emit StreamHandler) (Result, bool, error) {
	sessionID := run.SessionID
	_, _, intent := handoff.LoginReply(block, userReply, firstURL(userReply))
	r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.resume_requested", intent, block, map[string]any{"reply_intent": intent})
	run.State = "executing"
	run.CompletedAt = nil
	run, err := r.saveRun(ctx, run)
	if err != nil {
		return Result{}, true, fmt.Errorf("persist browser handoff resume: %w", err)
	}
	interruptedWorkflowCallID := ""
	if run.Workflow != nil {
		interruptedWorkflowCallID, err = r.browserHandoffInterruptedCallID(ctx, handoff, run, block)
		if err != nil {
			return Result{}, true, fmt.Errorf("load interrupted browser workflow call: %w", err)
		}
	}

	resumeCalls := []app.ToolCall{}
	resumeApprovals := []app.Approval{}
	// Device browser leases belong to the message that opened them. On an
	// explicit confirmation, navigate the new lease to the frozen target in
	// the same browser profile. Personal tabs stay outside the controller.
	// Only a sign-in carries over to a fresh page; any other step is read
	// on the page the owner handed back.
	reacquire := r.deviceBrowserBound && block.BrowserProfileID == "client_embedded" && block.HandoffReason() == app.BrowserHandoffReasonLogin &&
		run.Workflow != nil && run.Workflow.Browser != nil && run.Workflow.Route.Slots.TargetKind != string(app.TargetKindBrowserCurrentTab)
	pagePlanBlock := block
	if reacquire {
		target := run.Workflow.Browser.Target.CanonicalURL
		_, _, matches, err := handoff.LoginTarget(run.Workflow, block, target, "")
		reacquire = target != "" && err == nil && matches
		if reacquire {
			pagePlanBlock.LoginHandoffURL = target
		}
	}
	tabTool, tabArgs, _ := handoff.LoginPagePlan(pagePlanBlock, "", "browser_login_block_resume", "", reacquire)
	tabPlan := toolPlan{Name: tabTool, Args: tabArgs}
	// Tab discovery and the authenticated read are Runtime login preflight.
	// They must not consume or replace the persisted Workflow stage scope.
	tabCall, tabApproval, _, err := r.runToolPlan(ctx, sessionID, run.ID, tabPlan)
	if err != nil {
		return Result{}, true, err
	}
	resumeCalls = append(resumeCalls, tabCall)
	if tabApproval != nil {
		resumeApprovals = append(resumeApprovals, *tabApproval)
	}
	targetURL, targetPageID, noTabs, targetSelected := handoff.LoginPage(tabCall, block.LastVisiblePageID, block.LoginHandoffPageID)
	r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.current_tabs_checked", string(tabCall.Status), block, map[string]any{
		"tool_call_id": tabCall.ID,
		"status":       tabCall.Status,
		"no_tabs":      noTabs,
	})

	if noTabs {
		block.LastError = "browser_login_block_missing_tab"
		return r.reopenBrowserLoginBlock(ctx, handoff, sessionID, run, block, userReply, resumeCalls, resumeApprovals, "browser_login_block_missing_tab")
	}
	if !targetSelected {
		block.Status = app.BrowserHandoffStatusWaitingOwner
		block.LastError = "browser_login_post_login_target_unavailable"
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return Result{}, true, err
		}
		r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.post_login_target_rejected", block.LastError, block, map[string]any{"reason": block.LastError})

		summary := handoff.LoginMessage("rejected", block, "", "")
		result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, resumeCalls, resumeApprovals)
		return result, true, resultErr
	}

	expectedTarget, safeTargetURL, matchesTarget, targetErr := handoff.LoginTarget(run.Workflow, block, targetURL, targetPageID)
	if run.Workflow != nil {
		if targetErr != nil {
			result, resultErr := r.blockPersistedWorkflowResume(ctx, run, goal, targetErr)
			return result, true, resultErr
		}
		if !matchesTarget {
			block.Status = app.BrowserHandoffStatusWaitingOwner
			block.LastError = "browser_login_post_login_target_mismatch"
			block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
			if err != nil {
				return Result{}, true, err
			}
			r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.post_login_target_rejected", targetURL, block, map[string]any{
				"reason":          block.LastError,
				"expected_target": expectedTarget,
				"post_login_url":  targetURL,
				"page_id":         targetPageID,
			})

			summary := handoff.LoginMessage("rejected", block, expectedTarget, targetURL)
			result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, resumeCalls, resumeApprovals)
			return result, true, resultErr
		}
		r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.post_login_target_validated", safeTargetURL, block, map[string]any{
			"expected_target": expectedTarget,
			"post_login_url":  safeTargetURL,
			"page_id":         targetPageID,
		})

	}

	previousOrigin := block.SiteOrigin
	block.LastVisiblePageID = targetPageID
	if block.LoginHandoffPageID == "" {
		block.LoginHandoffPageID = targetPageID
	}
	block.SiteOrigin = app.BrowserURLOrigin(targetURL)
	block.LoginHandoffURL = safeTargetURL
	resumeArgs := workflowprofile.ClonePlanArgs(block.ResumeArgs)
	resumeArgs["url"] = safeTargetURL
	block.ResumeArgs = resumeArgs
	block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return Result{}, true, err
	}
	r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.post_login_target_selected", targetURL, block, map[string]any{
		"page_id":              targetPageID,
		"previous_site_origin": previousOrigin,
		"post_login_url":       safeTargetURL,
	})
	return r.validateVisibleLoginSnapshot(ctx, handoff, run, block, goal, targetPageID, interruptedWorkflowCallID, resumeCalls, resumeApprovals, emit)
}

// validateVisibleLoginSnapshot reads the signed-in page and, when it shows
// the owner signed in, hands the session back to the run.
func (r Runtime) validateVisibleLoginSnapshot(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, block app.BrowserLoginBlock, goal, targetPageID, interruptedWorkflowCallID string, resumeCalls []app.ToolCall, resumeApprovals []app.Approval, emit StreamHandler) (Result, bool, error) {
	sessionID := run.SessionID
	snapshotTool, snapshotArgs, _ := handoff.LoginPagePlan(block, targetPageID, "browser_login_block_validate_visible", goal, false)
	snapshotCall, snapshotApproval, _, err := r.runToolPlan(ctx, sessionID, run.ID, toolPlan{Name: snapshotTool, Args: snapshotArgs})
	if err != nil {
		return Result{}, true, err
	}
	resumeCalls = append(resumeCalls, snapshotCall)
	if snapshotApproval != nil {
		resumeApprovals = append(resumeApprovals, *snapshotApproval)
	}
	assessment, visibleEvidence, waiting := handoff.LoginVisibleEvidence(run.Workflow, block, snapshotCall, r.loginSnapshotOutcome(snapshotCall, block.WorkflowNodeID))
	assessment.SessionID, assessment.RunID, assessment.Actor = sessionID, run.ID, "runtime"
	assessment.Fields = browserLoginBlockRuntimeFields(block, assessment.Fields)
	r.addAudit(ctx, assessment)

	if visibleEvidence == nil {
		block, err = r.store.UpdateBrowserLoginBlock(ctx, waiting, waiting.Version)
		if err != nil {
			return Result{}, true, err
		}
		r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.still_waiting", block.LastError, block, map[string]any{"tool_call_id": snapshotCall.ID})

		summary := handoff.LoginMessage("waiting", block, "", "")
		result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, resumeCalls, resumeApprovals)
		return result, true, resultErr
	}

	block.Status = app.BrowserHandoffStatusTransferring
	block.VisibleEvidence = visibleEvidence
	block.SessionGeneration = visibleEvidence.VisibleSession.Generation
	block.LastToolCallID = snapshotCall.ID
	block.LastError = ""
	block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return Result{}, true, err
	}
	r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.visible_validated", block.SiteOrigin, block, map[string]any{"tool_call_id": snapshotCall.ID})

	if run.Workflow != nil {
		result, transitionErr := r.finishMatchedBrowserHandoffResume(ctx, handoff, run, goal, block, interruptedWorkflowCallID, emit)
		return result, true, transitionErr
	}

	// The retired-legacy run completion below is the user-visible outcome; the
	// block must still leave the active set or it would hijack every later
	// message in this session into the resume flow.
	r.finishBrowserLoginBlockTerminal(ctx, block, app.BrowserHandoffStatusResolved, "", "")
	result, resultErr := r.completeRetiredLegacyRun(ctx, run, goal, "workflow.legacy_login_resume_retired",
		"Resolved a browser login block for a run without a persisted workflow plan")
	return result, true, resultErr
}

func (r Runtime) finishRetiredBrowserLoginHandoff(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock, goal, userReply string) (Result, bool, error) {
	now := time.Now().UTC()
	block.Status = app.BrowserHandoffStatusResolved
	block.LastUserReply = userReply
	block.LastError = "browser_login_workflow_revision_retired"
	block.ResolvedAt = &now
	block.TransitionOwnerID = ""
	block.TransitionLeaseUntil = nil
	if _, err := r.store.UpdateBrowserLoginBlock(ctx, block, block.Version); err != nil {
		return Result{}, true, err
	}
	run.Workflow.Status = app.WorkflowStatusBlocked
	result, err := r.completeRetiredLegacyRun(
		ctx,
		run,
		goal,
		"workflow.legacy_login_resume_retired",
		fmt.Sprintf("Retired persisted browser login handoff for %s r%d", run.Workflow.Plan.ProfileID, run.Workflow.Plan.ProfileRevision),
	)
	return result, true, err
}

func (r Runtime) finishUnexpectedBrowserLoginHandoff(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock, goal, userReply string) (Result, bool, error) {
	now := time.Now().UTC()
	block.Status = app.BrowserHandoffStatusFailed
	block.LastUserReply = userReply
	block.LastError = "browser_login_workflow_ownership_mismatch"
	block.ResolvedAt = &now
	block.TransitionOwnerID = ""
	block.TransitionLeaseUntil = nil
	if _, err := r.store.UpdateBrowserLoginBlock(ctx, block, block.Version); err != nil {
		return Result{}, true, err
	}
	run.Workflow.Status = app.WorkflowStatusBlocked
	result, resultErr := r.blockPersistedWorkflowResume(ctx, run, goal, errors.New("browser login handoff is not owned by a browser workflow"))
	return result, true, resultErr
}

func (r Runtime) reopenBrowserLoginBlock(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, sessionID string, run app.AgentRun, block app.BrowserLoginBlock, userReply string, calls []app.ToolCall, approvals []app.Approval, reason string) (Result, bool, error) {
	block, _, _ = handoff.LoginReply(block, userReply, firstURL(userReply))
	tool, args, target := handoff.LoginPagePlan(block, "", reason, "", true)
	if tool != "" {
		openCall, approval, _, err := r.runToolPlan(ctx, sessionID, run.ID, toolPlan{Name: tool, Args: args})
		if err != nil {
			return Result{}, true, err
		}
		calls = append(calls, openCall)
		if approval != nil {
			approvals = append(approvals, *approval)
		}
		if url, pageID, _, ok := handoff.LoginPage(openCall); ok {
			block.LoginHandoffURL = url
			block.LoginHandoffPageID = pageID
			block.LastVisiblePageID = pageID
			block.SiteOrigin = app.BrowserURLOrigin(url)
		}
	}
	block.Status = app.BrowserHandoffStatusWaitingOwner
	block.LastUserReply = userReply
	block.LastError = reason
	var err error
	block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return Result{}, true, err
	}
	r.auditLoginBlock(ctx, sessionID, run.ID, "browser_login_block.reopened", target, block, map[string]any{"reason": reason})

	summary := handoff.LoginMessage("reopened", block, target, "")
	result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, calls, approvals)
	return result, true, resultErr
}

func (r Runtime) finishBrowserLoginBlockedRun(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock, summary string, calls []app.ToolCall, approvals []app.Approval) (Result, error) {
	// A handoff that waits on the approval box again gets a fresh box.
	if _, err := r.ensureBrowserHandoffApproval(ctx, run, block); err != nil {
		return Result{}, err
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: "browser login blocked", State: "browser_login_blocked", Summary: summary, Now: time.Now().UTC(),
		Goal: block.OriginalGoal, Result: r.browserLoginRunResult, Message: runMessageProjected,
	})
	if err != nil {
		return Result{}, err
	}
	if len(calls) == 0 {
		calls = finished.ToolCalls
	}
	if len(approvals) == 0 {
		approvals = finished.Approvals
	}
	result := Result{Run: finished.Run, Message: finished.Message, ToolCalls: calls, Approvals: approvals}
	if finished.Run.Workflow != nil {
		route := finished.Run.Workflow.Route
		result.RouteDecision = &route
		result.WorkflowResult = finished.WorkflowResult
	}
	return result, nil
}

// browserLoginRunResult is the workflow result of a run that a browser login
// handoff paused or ended; a run without a workflow has none.
func (r Runtime) browserLoginRunResult(ctx context.Context, run app.AgentRun) (*app.WorkflowResult, error) {
	if run.Workflow == nil {
		return nil, nil
	}
	return r.workflowResultForRun(ctx, run, run.Workflow.Route, run.Workflow.ReturnRoute, run.Summary)
}

func (r Runtime) finishBrowserLoginCanceledRun(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, block app.BrowserLoginBlock) (Result, error) {
	if run.Workflow != nil {
		run.Workflow.Status = app.WorkflowStatusBlocked
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: "canceled browser", State: "cancelled", Summary: handoff.LoginMessage("canceled", block, "", ""),
		Now: time.Now().UTC(), Goal: block.OriginalGoal,
		AfterSave: func(ctx context.Context, run app.AgentRun) context.Context {
			r.addAudit(ctx, app.AuditEvent{
				SessionID: run.SessionID, RunID: run.ID, Actor: "owner",
				Type: "browser_login_block.canceled", Summary: block.LastError,
				Fields: browserLoginBlockRuntimeFields(block, nil),
			})
			return ctx
		},
		Result: r.browserLoginRunResult, Message: runMessageProjected,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{
		Run: finished.Run, Message: finished.Message, ToolCalls: finished.ToolCalls, Approvals: finished.Approvals,
		WorkflowResult: finished.WorkflowResult,
	}, nil
}

func (r Runtime) finishMatchedBrowserHandoffResume(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, goal string, block app.BrowserLoginBlock, interruptedCallID string, emit StreamHandler) (Result, error) {
	if run.Workflow == nil {
		return Result{}, errors.New("browser handoff revision does not match the persisted workflow")
	}
	if _, revision, ok := r.loginHandoffProfile(run.Workflow.Plan.ProfileID, run.Workflow.Plan.ProfileRevision); !ok || revision != run.Workflow.Plan.ProfileRevision {
		return Result{}, errors.New("browser handoff revision does not match the persisted workflow")
	}
	if block.WorkflowID != run.Workflow.Plan.ProfileID ||
		block.WorkflowRevision != run.Workflow.Plan.ProfileRevision ||
		block.WorkflowNodeID == "" {
		return Result{}, errors.New("browser handoff ownership does not match the persisted workflow")
	}
	if interruptedCallID != "" {
		call, ok, err := r.store.GetToolCall(ctx, interruptedCallID)
		if err != nil {
			return Result{}, fmt.Errorf("load interrupted browser tool call: %w", err)
		}
		if !ok || call.RunID != run.ID || call.WorkflowID != run.Workflow.Plan.ProfileID ||
			call.WorkflowNodeID != block.WorkflowNodeID {
			return Result{}, errors.New("browser handoff could not recover its interrupted workflow call")
		}
	}
	switch block.Status {
	case app.BrowserHandoffStatusTransferring:
		if block.VisibleEvidence == nil {
			return Result{}, errors.New("browser handoff lost its validated visible evidence")
		}
		if !browserHandoffResetPersisted(run, block.WorkflowNodeID, handoff) {
			if err := resetBrowserWorkflowAfterHandoff(&run, block.WorkflowNodeID, handoff); err != nil {
				return Result{}, err
			}
			if reason := block.HandoffReason(); reason != app.BrowserHandoffReasonLogin && run.Workflow.Browser != nil {
				run.Workflow.Browser.OwnerSteps = append(run.Workflow.Browser.OwnerSteps, app.BrowserOwnerStep{Reason: reason, Detail: block.Detail})
			}
			run.State = "executing"
			run.CompletedAt = nil
			saved, saveErr := r.saveRun(ctx, run)
			if saveErr != nil {
				return Result{}, fmt.Errorf("persist reset browser run: %w", saveErr)
			}
			run = saved
			r.auditLoginBlock(ctx, run.SessionID, run.ID, "browser_login_block.pre_login_refs_discarded", "Reset managed browser workflow to hidden target reacquisition using a new session generation", block, map[string]any{
				"interrupted_tool_call_id": interruptedCallID,
				"visible_generation":       block.SessionGeneration,
			})

		}
		block.Status = app.BrowserHandoffStatusValidatingHidden
		var err error
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return Result{}, err
		}
	case app.BrowserHandoffStatusValidatingHidden:
		// The transition to validating_hidden is persisted only after the reset
		// run state, so a restart can resume whatever hidden stage was last saved.
	case app.BrowserHandoffStatusResumingWorkflow:
		if browserWorkflowRunSucceeded(run) {
			return r.resolveRecoveredBrowserHandoff(ctx, run, block)
		}
	default:
		return Result{}, fmt.Errorf("browser handoff status %q cannot transfer profile", block.Status)
	}

	run.State = "executing"
	run.CompletedAt = nil
	saved, err := r.saveRun(ctx, run)
	if err != nil {
		return Result{}, fmt.Errorf("persist resumed browser run: %w", err)
	}
	run = saved
	result, _, resumeErr := r.resumeMatchedWorkflow(ctx, run, goal, nil, "workflow.resumed_after_browser_handoff")
	if resumeErr != nil {
		return Result{}, resumeErr
	}
	current, ok, err := r.store.GetBrowserLoginBlock(ctx, block.ID)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		return Result{}, errors.New("browser handoff disappeared during hidden validation")
	}
	if current.Status == app.BrowserHandoffStatusWaitingOwner {
		setRunState(&result.Run, "browser_login_blocked", time.Now().UTC())
		if result.Run.Workflow != nil {
			result.Run.Workflow.Status = app.WorkflowStatusRunning
		}
		if _, err := r.saveRun(ctx, result.Run); err != nil {
			return Result{}, fmt.Errorf("persist browser validation result: %w", err)
		}
		return result, nil
	}
	if result.Run.State != "completed" || result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		// The run result already reports the failure to the user; the block
		// still has to be marked failed or it would stay active and keep
		// capturing this session's messages.
		r.finishBrowserLoginBlockTerminal(ctx, current, app.BrowserLoginBlockStatusFailed,
			"browser_login_hidden_validation_failed", "")
		return result, nil
	}
	current.Status = app.BrowserHandoffStatusResumingWorkflow
	current.LastError = ""
	current, err = r.store.UpdateBrowserLoginBlock(ctx, current, current.Version)
	if err != nil {
		return Result{}, err
	}
	return r.resolveBrowserHandoffResult(ctx, result, current)
}

func browserHandoffResetPersisted(run app.AgentRun, nodeID app.WorkflowNodeID, handoff workflowprofile.LoginHandoffProfile) bool {
	if run.Workflow == nil || len(run.Workflow.ActiveNodeIDs) != 1 || run.Workflow.ActiveNodeIDs[0] != nodeID {
		return false
	}
	node, ok := run.Workflow.Nodes[nodeID]
	stage, _ := handoff.LoginHandoffReset()
	return ok && node.Stage == stage && len(node.OutcomeRefs) == 0 &&
		run.Workflow.Browser != nil && run.Workflow.Browser.Result == nil
}

func browserWorkflowRunSucceeded(run app.AgentRun) bool {
	return run.State == "completed" && run.Workflow != nil && run.Workflow.Status == app.WorkflowStatusSucceeded
}

func (r Runtime) resolveRecoveredBrowserHandoff(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock) (Result, error) {
	result, err := r.resultForExistingRun(ctx, run)
	if err != nil {
		return Result{}, err
	}
	return r.resolveBrowserHandoffResult(ctx, result, block)
}

func (r Runtime) resolveBrowserHandoffResult(ctx context.Context, result Result, block app.BrowserLoginBlock) (Result, error) {
	now := time.Now().UTC()
	block.Status = app.BrowserHandoffStatusResolved
	block.LastError = ""
	block.ResolvedAt = &now
	block, err := r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return Result{}, err
	}
	r.auditLoginBlock(ctx, block.SessionID, block.RunID, "browser_login_block.resolved", block.SiteOrigin, block, nil)

	return result, nil
}

// A terminal request fence can never authorize its old tools. Retire its
// review state before admitting this fresh message to the ordinary workflow.
// Persistence failures keep the session closed rather than bypassing the block.
func (r Runtime) retireClosedWorkbenchBrowserBlock(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock) error {
	now := time.Now().UTC()
	if runStateWaitsForOwner(run.State) {
		if run.Workflow != nil {
			run.Workflow.Status = app.WorkflowStatusBlocked
		}
		if _, err := r.finishRun(ctx, run, runFinish{
			Label: "closed workbench", State: "blocked", Summary: run.Summary, Now: now, Trail: runTrailNone,
		}); err != nil {
			return err
		}
	}
	block.Status = app.BrowserLoginBlockStatusCanceled
	block.LastError = "workbench_request_closed"
	block.ResolvedAt = &now
	_, err := r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if errors.Is(err, store.ErrBrowserHandoffConflict) {
		current, found, readErr := r.store.GetBrowserLoginBlock(ctx, block.ID)
		if readErr != nil {
			return readErr
		}
		if found && !app.BrowserHandoffStatusActive(current.Status) {
			return nil
		}
	}
	return err
}

// finishBrowserLoginBlockTerminal persists a terminal (resolved/canceled/
// failed) transition for a block whose run outcome is already decided, so the
// caller has no user-facing channel left for a CAS error. On conflict it
// retries once against a freshly read copy — unless another writer already
// made the block terminal — and audits an update that still cannot be
// persisted, so a silently-still-active block never goes unnoticed.
func (r Runtime) finishBrowserLoginBlockTerminal(ctx context.Context, block app.BrowserLoginBlock, status, lastError, lastUserReply string) {
	now := time.Now().UTC()
	apply := func(target app.BrowserLoginBlock) app.BrowserLoginBlock {
		target.Status = status
		target.LastError = lastError
		if lastUserReply != "" {
			target.LastUserReply = lastUserReply
		}
		target.ResolvedAt = &now
		return target
	}
	_, err := r.store.UpdateBrowserLoginBlock(ctx, apply(block), block.Version)
	if errors.Is(err, store.ErrBrowserHandoffConflict) {
		current, ok, getErr := r.store.GetBrowserLoginBlock(ctx, block.ID)
		if getErr != nil {
			err = getErr
		} else if ok && !app.BrowserHandoffStatusActive(current.Status) {
			return
		} else if ok {
			_, err = r.store.UpdateBrowserLoginBlock(ctx, apply(current), current.Version)
		}
	}
	if err != nil {
		r.auditLoginBlock(ctx, block.SessionID, block.RunID, "browser_login_block.terminal_update_failed", err.Error(), block, map[string]any{"target_status": status})

	}
}

func beginBrowserHandoffTransition(block *app.BrowserLoginBlock, runtimeID string) {
	if block == nil {
		return
	}
	now := time.Now().UTC()
	block.TransitionOwnerID = workflowprofile.FirstNonEmptyString(runtimeID, "runtime")
	leaseUntil := now.Add(browserHandoffTransitionLease)
	block.TransitionLeaseUntil = &leaseUntil
}

func (r Runtime) claimBrowserHandoffTransition(ctx context.Context, block app.BrowserLoginBlock) (app.BrowserLoginBlock, bool, error) {
	now := time.Now().UTC()
	if block.TransitionOwnerID == workflowprofile.FirstNonEmptyString(r.instanceID, "runtime") &&
		block.TransitionLeaseUntil != nil && block.TransitionLeaseUntil.After(now) {
		return block, false, nil
	}
	beginBrowserHandoffTransition(&block, r.instanceID)
	updated, err := r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return app.BrowserLoginBlock{}, false, err
	}
	return updated, true, nil
}

func (r Runtime) browserHandoffConflictResult(ctx context.Context, run app.AgentRun, err error) (Result, bool, error) {
	if !errors.Is(err, store.ErrBrowserHandoffConflict) {
		return Result{}, true, err
	}
	if current, ok, loadErr := r.store.GetRun(ctx, run.ID); loadErr != nil {
		return Result{}, true, loadErr
	} else if ok {
		run = current
	}
	result, resultErr := r.resultForExistingRun(ctx, run)
	return result, true, resultErr
}

func (r Runtime) browserHandoffInterruptedCallID(ctx context.Context, handoff workflowprofile.LoginHandoffProfile, run app.AgentRun, block app.BrowserLoginBlock) (string, error) {
	if call, ok, err := r.store.GetToolCall(ctx, block.LastToolCallID); err != nil {
		return "", err
	} else if ok &&
		call.RunID == run.ID && call.WorkflowNodeID == block.WorkflowNodeID {
		return call.ID, nil
	}
	storedCalls, err := r.store.ListToolCalls(ctx, run.SessionID)
	if err != nil {
		return "", err
	}
	calls := toolCallsForRun(storedCalls, run.ID)
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.WorkflowID == block.WorkflowID && call.WorkflowNodeID == block.WorkflowNodeID &&
			loginHandoffRequested(handoff, call) {
			return call.ID, nil
		}
	}
	return "", nil
}

func resetBrowserWorkflowAfterHandoff(run *app.AgentRun, nodeID app.WorkflowNodeID, handoff workflowprofile.LoginHandoffProfile) error {
	if run == nil || run.Workflow == nil || workflowPlanDigest(run.Workflow.Plan) != run.Workflow.PlanDigest {
		return errors.New("persisted workflow plan digest mismatch during browser handoff")
	}
	if len(run.Workflow.ActiveNodeIDs) != 1 || run.Workflow.ActiveNodeIDs[0] != nodeID {
		return errors.New("browser handoff does not own the active workflow node")
	}
	nodePlan, ok := workflowprofile.PlanNode(run.Workflow.Plan, nodeID)
	if !ok {
		return errors.New("browser handoff workflow node is missing from the frozen plan")
	}
	node, ok := run.Workflow.Nodes[nodeID]
	if !ok || node.Status != app.WorkflowNodeActive || node.Attempts >= nodePlan.MaxAttempts {
		return errors.New("browser handoff workflow node is not resumable")
	}
	stage, preserved := handoff.LoginHandoffReset()
	node.Stage = stage
	node.CurrentScope = nodePlan.InitialScope
	node.ScopeRevision++
	node.LastDirectory = nil
	node.SelectedEntries = nil
	node.OutcomeRefs = nil
	node.LastAssessment = nil
	for _, transition := range nodePlan.Transitions {
		if preserved[transition.ID] {
			continue
		}
		delete(node.TransitionActivations, transition.ID)
	}
	run.Workflow.Nodes[nodeID] = node
	run.Workflow.Status = app.WorkflowStatusRunning
	if run.Workflow.Browser != nil {
		run.Workflow.Browser.Result = nil
	}
	return nil
}

func browserLoginBlockRuntimeFields(block app.BrowserLoginBlock, extra map[string]any) map[string]any {
	fields := map[string]any{
		"block_id":              block.ID,
		"run_id":                block.RunID,
		"status":                block.Status,
		"resume_tool":           block.ResumeTool,
		"owner_id":              block.OwnerID,
		"browser_profile_id":    block.BrowserProfileID,
		"site_origin":           block.SiteOrigin,
		"site_realm":            block.SiteRealm,
		"account_hint":          block.AccountHint,
		"login_handoff_url":     block.LoginHandoffURL,
		"login_handoff_page_id": block.LoginHandoffPageID,
		"last_visible_page_id":  block.LastVisiblePageID,
	}
	for key, value := range extra {
		fields[key] = value
	}
	return fields
}

// loginHandoffRequested reports a tool call that asked for a login handoff.
func loginHandoffRequested(handoff workflowprofile.LoginHandoffProfile, call app.ToolCall) bool {
	_, _, requested, _ := handoff.LoginChallenge(call, nil, nil)
	return requested
}

// loginSnapshotOutcome is the outcome of a resume snapshot for the
// interrupted node, adapted as the snapshot tool's definition says.
func (r Runtime) loginSnapshotOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	definition, ok := r.tools.Definition(call.Tool)
	if !ok {
		return app.ToolOutcome{}
	}
	call.WorkflowNodeID = nodeID
	outcome, _ := adaptWorkflowOutcome(definition, call)
	return outcome
}

// auditLoginBlock records a login handoff event with the block's fields.
func (r Runtime) auditLoginBlock(ctx context.Context, sessionID, runID, typ, summary string, block app.BrowserLoginBlock, extra map[string]any) {
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID, RunID: runID, Actor: "runtime", Type: typ, Summary: summary,
		Fields: browserLoginBlockRuntimeFields(block, extra),
	})
}
