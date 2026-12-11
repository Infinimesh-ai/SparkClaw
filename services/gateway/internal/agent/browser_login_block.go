package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

const browserHandoffTransitionLease = 2 * time.Minute

func (r Runtime) recordBrowserLoginBlockFromToolCall(ctx context.Context, sessionID, runID, goal string, plan toolPlan, call app.ToolCall) (app.BrowserLoginBlock, bool, error) {
	if !browserworkflow.BrowserToolMayCreateLoginBlock(call.Tool) || !toolCallCompleted(call) {
		return app.BrowserLoginBlock{}, false, nil
	}
	output := browserworkflow.BrowserLoginToolFields(call)
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     runID,
		Actor:     "runtime",
		Type:      "browser_auth.assessed",
		Summary:   firstNonEmptyString(output["auth_evidence_state"], "unknown"),
		Fields: map[string]any{
			"tool_call_id": call.ID,
			"tool":         call.Tool,
			"state":        output["auth_evidence_state"],
			"confidence":   output["auth_evidence_confidence"],
			"signals":      output["auth_evidence_signals"],
		},
	})

	if !browserworkflow.BrowserOutputNeedsLoginBlock(output) {
		return app.BrowserLoginBlock{}, false, nil
	}
	resumeArgs := workflowprofile.ClonePlanArgs(plan.Args)
	targetURL := firstNonEmptyString(resumeArgs["url"], output["url"], output["final_url"], output["login_handoff_url"])
	if targetURL == "" {
		var err error
		targetURL, err = r.recentBrowserURLForLoginBlock(ctx, sessionID, runID, call.ID)
		if err != nil {
			return app.BrowserLoginBlock{}, false, err
		}
	}
	if targetURL == "" {
		return app.BrowserLoginBlock{}, false, nil
	}
	resumeArgs["url"] = targetURL
	if firstNonEmptyString(output["url"]) == "" {
		output["url"] = targetURL
	}
	if firstNonEmptyString(output["final_url"]) == "" {
		output["final_url"] = targetURL
	}
	if firstNonEmptyString(output["login_handoff_url"]) == "" {
		output["login_handoff_url"] = targetURL
	}
	if firstNonEmptyString(output["auth_site_origin"]) == "" {
		output["auth_site_origin"] = browserworkflow.BrowserLoginURLOrigin(targetURL)
	}
	existing, hasExisting, err := r.store.FindActiveBrowserLoginBlock(ctx, sessionID)
	if err != nil {
		return app.BrowserLoginBlock{}, false, err
	}
	revalidatingHidden := hasExisting && existing.RunID == runID &&
		existing.Status == app.BrowserHandoffStatusValidatingHidden
	block := app.BrowserLoginBlock{}
	if hasExisting && existing.RunID == runID {
		block = existing
	}
	block.SessionID = sessionID
	block.RunID = runID
	block.SchemaVersion = app.BrowserHandoffSchemaVersion
	block.Status = app.BrowserLoginBlockStatusWaiting
	block.OriginalGoal = goal
	block.ResumeTool = toolspec.BrowserRead
	block.ResumeArgs = resumeArgs
	block.LastToolCallID = call.ID
	block.LoginHandoffURL = firstNonEmptyString(output["login_handoff_url"], output["final_url"], output["url"], resumeArgs["url"])
	block.OwnerID = firstNonEmptyString(output["owner_id"], resumeArgs["owner_id"])
	block.BrowserProfileID = firstNonEmptyString(output["browser_profile_id"], resumeArgs["browser_profile_id"])
	block.SiteOrigin = firstNonEmptyString(output["auth_site_origin"])
	block.SiteRealm = firstNonEmptyString(output["auth_site_realm"], resumeArgs["site_realm"])
	block.AccountHint = firstNonEmptyString(output["account_hint"], resumeArgs["account_hint"])
	block.BrowserAuthStatus = firstNonEmptyString(output["browser_auth_status"])
	block.LastError = firstNonEmptyString(output["login_handoff_error"], output["browser_session_error"])
	if revalidatingHidden && block.LastError == "" {
		block.LastError = "browser_login_profile_continuity_lost"
	}
	block.SessionGeneration = uint64(intLikeValue(output["session_generation"]))
	if run, ok, err := r.store.GetRun(ctx, runID); err != nil {
		return app.BrowserLoginBlock{}, false, err
	} else if ok && run.Workflow != nil {
		block.WorkflowID = run.Workflow.Plan.ProfileID
		block.WorkflowRevision = run.Workflow.Plan.ProfileRevision
		if browserworkflow.IsManagedBrowserWorkflow(block.WorkflowID) {
			block.ResumeTool = toolspec.BrowserSnapshot
		}
		if len(run.Workflow.ActiveNodeIDs) == 1 {
			block.WorkflowNodeID = run.Workflow.ActiveNodeIDs[0]
		}
		if run.Workflow.Browser != nil {
			block.Target = run.Workflow.Browser.Target
		}
	}
	block.ResolvedAt = nil
	if hasExisting && existing.RunID == runID {
		var err error
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, existing.Version)
		if err != nil {
			return app.BrowserLoginBlock{}, false, err
		}
	} else {
		block, err = r.store.SaveBrowserLoginBlock(ctx, block)
		if err != nil {
			return app.BrowserLoginBlock{}, false, err
		}
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     runID,
		Actor:     "runtime",
		Type:      "browser_login_block.created",
		Summary:   block.SiteOrigin,
		Fields:    browserLoginBlockRuntimeFields(block, map[string]any{"tool_call_id": call.ID}),
	})

	return block, true, nil
}

func (r Runtime) recentBrowserURLForLoginBlock(ctx context.Context, sessionID, runID, currentCallID string) (string, error) {
	storedCalls, err := r.store.ListToolCalls(ctx, sessionID)
	if err != nil {
		return "", err
	}
	calls := toolCallsForRun(storedCalls, runID)
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.ID == currentCallID || !toolCallCompleted(call) || !strings.HasPrefix(call.Tool, "browser.") {
			continue
		}
		fields := browserworkflow.BrowserLoginToolFields(call)
		if target := firstNonEmptyString(call.Arguments["url"], fields["login_handoff_url"], fields["final_url"], fields["url"], fields["current_url"]); target != "" {
			return target, nil
		}
	}
	return "", nil
}

func browserLoginBlockedMessage(block app.BrowserLoginBlock) string {
	target := firstNonEmptyString(block.LoginHandoffURL, block.ResumeArgs["url"])
	if target == "" {
		target = block.SiteOrigin
	}
	lines := []string{
		"任务已暂停在浏览器登录步骤，原任务还没有完成。",
		"我已经打开了需要登录的页面：" + target,
	}
	if block.LastError == "browser_login_profile_continuity_lost" {
		lines = append(lines, "登录状态没有从可见浏览器连续传递到新的隐藏会话，因此我没有继续原任务。")
	}
	lines = append(lines, "请在可见浏览器里完成登录。完成后回复“登录完成”；如果页面不对，告诉我页面错了或直接发正确链接。")
	return strings.Join(lines, "\n")
}

func (r Runtime) resumeBrowserLoginBlock(ctx context.Context, sessionID, userReply string, emit StreamHandler) (Result, bool, error) {
	block, ok, err := r.store.FindActiveBrowserLoginBlock(ctx, sessionID)
	if err != nil {
		return Result{}, false, err
	}
	if !ok {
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
	if run.Workflow != nil {
		if !browserworkflow.IsManagedBrowserWorkflow(run.Workflow.Plan.ProfileID) {
			return r.finishUnexpectedBrowserLoginHandoff(ctx, run, block, goal, userReply)
		}
		if !browserworkflow.BrowserHandoffProfileRevisionSupported(run.Workflow.Plan.ProfileID, run.Workflow.Plan.ProfileRevision) {
			return r.finishRetiredBrowserLoginHandoff(ctx, run, block, goal, userReply)
		}
	}
	recoveringVisibleValidation := false
	switch block.Status {
	case app.BrowserHandoffStatusReopeningVisible:
		var claimed bool
		var claimErr error
		block, claimed, claimErr = r.claimBrowserHandoffTransition(ctx, block)
		if claimErr != nil {
			return r.browserHandoffConflictResult(ctx, run, claimErr)
		}
		if !claimed {
			result, resultErr := r.resultForExistingRun(ctx, run)
			return result, true, resultErr
		}
		return r.reopenBrowserLoginBlock(
			ctx, sessionID, run, block, block.LastUserReply, nil, nil,
			firstNonEmptyString(block.LastError, "browser_login_recover_reopening_visible"),
		)
	case app.BrowserHandoffStatusValidatingVisible:
		var claimed bool
		var claimErr error
		block, claimed, claimErr = r.claimBrowserHandoffTransition(ctx, block)
		if claimErr != nil {
			return r.browserHandoffConflictResult(ctx, run, claimErr)
		}
		if !claimed {
			result, resultErr := r.resultForExistingRun(ctx, run)
			return result, true, resultErr
		}
		recoveringVisibleValidation = true
		userReply = firstNonEmptyString(block.LastUserReply, userReply)
	case app.BrowserHandoffStatusTransferring,
		app.BrowserHandoffStatusValidatingHidden,
		app.BrowserHandoffStatusResumingWorkflow:
		var claimed bool
		var claimErr error
		block, claimed, claimErr = r.claimBrowserHandoffTransition(ctx, block)
		if claimErr != nil {
			return r.browserHandoffConflictResult(ctx, run, claimErr)
		}
		if !claimed {
			result, resultErr := r.resultForExistingRun(ctx, run)
			return result, true, resultErr
		}
		interruptedCallID, err := r.browserHandoffInterruptedCallID(ctx, run, block)
		if err != nil {
			return Result{}, true, err
		}
		result, recoverErr := r.finishMatchedBrowserHandoffResume(ctx, run, goal, block, interruptedCallID, emit)
		return result, true, recoverErr
	case app.BrowserHandoffStatusWaitingOwner:
	default:
		result, resultErr := r.resultForExistingRun(ctx, run)
		return result, true, resultErr
	}
	intent := browserworkflow.BrowserLoginReplyIntent(userReply, firstURL(userReply))
	if !recoveringVisibleValidation && intent == browserworkflow.BrowserLoginReplyAmbiguous {
		block.LastUserReply = userReply
		block.LastError = "browser_login_explicit_confirmation_required"
		var err error
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
		summary := browserworkflow.BrowserLoginExplicitConfirmationMessage(block)
		result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, nil, nil)
		return result, true, resultErr
	}
	if !recoveringVisibleValidation && intent == browserworkflow.BrowserLoginReplyCancel {
		now := time.Now().UTC()
		block.Status = app.BrowserHandoffStatusCanceled
		block.LastUserReply = userReply
		block.LastError = "browser_login_canceled_by_owner"
		block.ResolvedAt = &now
		var err error
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
		result, resultErr := r.finishBrowserLoginCanceledRun(ctx, run, block)
		return result, true, resultErr
	}
	if !recoveringVisibleValidation && intent == browserworkflow.BrowserLoginReplyWrongPage {
		block.Status = app.BrowserHandoffStatusReopeningVisible
		block.LastUserReply = userReply
		block.LastError = "user_reported_wrong_page"
		beginBrowserHandoffTransition(&block, r.instanceID)
		var err error
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
		return r.reopenBrowserLoginBlock(ctx, sessionID, run, block, userReply, nil, nil, "user_reported_wrong_page")
	}

	if !recoveringVisibleValidation {
		block.Status = app.BrowserHandoffStatusValidatingVisible
		block.LastUserReply = userReply
		block.LastError = ""
		beginBrowserHandoffTransition(&block, r.instanceID)
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return r.browserHandoffConflictResult(ctx, run, err)
		}
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     run.ID,
		Actor:     "runtime",
		Type:      "browser_login_block.resume_requested",
		Summary:   intent,
		Fields:    browserLoginBlockRuntimeFields(block, map[string]any{"reply_intent": intent}),
	})

	run.State = "executing"
	run.CompletedAt = nil
	if saved, err := r.saveRun(ctx, run); err != nil {
		return Result{}, true, fmt.Errorf("persist browser handoff resume: %w", err)
	} else {
		run = saved
	}
	interruptedWorkflowCallID := ""
	if run.Workflow != nil {
		interruptedWorkflowCallID, err = r.browserHandoffInterruptedCallID(ctx, run, block)
		if err != nil {
			return Result{}, true, fmt.Errorf("load interrupted browser workflow call: %w", err)
		}
	}

	resumeCalls := []app.ToolCall{}
	resumeApprovals := []app.Approval{}
	tabPlan := toolPlan{
		Name: toolspec.BrowserListTabs,
		Args: browserworkflow.VisibleBrowserResumeArgs(block, "browser_login_block_resume"),
	}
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
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     run.ID,
		Actor:     "runtime",
		Type:      "browser_login_block.current_tabs_checked",
		Summary:   string(tabCall.Status),
		Fields: browserLoginBlockRuntimeFields(block, map[string]any{
			"tool_call_id": tabCall.ID,
			"status":       tabCall.Status,
			"no_tabs":      browserworkflow.BrowserListTabsReturnedNoPages(tabCall),
		}),
	})

	if browserworkflow.BrowserListTabsReturnedNoPages(tabCall) {
		block.LastError = "browser_login_block_missing_tab"
		return r.reopenBrowserLoginBlock(ctx, sessionID, run, block, userReply, resumeCalls, resumeApprovals, "browser_login_block_missing_tab")
	}
	target, targetSelected := browserworkflow.BrowserSelectedTabTarget(tabCall, block.LastVisiblePageID, block.LoginHandoffPageID)
	if !targetSelected {
		block.Status = app.BrowserHandoffStatusWaitingOwner
		block.LastError = "browser_login_post_login_target_unavailable"
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return Result{}, true, err
		}
		r.addAudit(ctx, app.AuditEvent{
			SessionID: sessionID,
			RunID:     run.ID,
			Actor:     "runtime",
			Type:      "browser_login_block.post_login_target_rejected",
			Summary:   block.LastError,
			Fields:    browserLoginBlockRuntimeFields(block, map[string]any{"reason": block.LastError}),
		})

		summary := browserworkflow.BrowserLoginTargetMismatchMessage("", "")
		result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, resumeCalls, resumeApprovals)
		return result, true, resultErr
	}

	expectedTarget := ""
	if run.Workflow != nil {
		matchesTarget := false
		switch run.Workflow.Route.Slots.TargetKind {
		case string(app.TargetKindBrowserCurrentTab):
			expectedTarget = "当前任务标签页"
			expectedPageID := firstNonEmptyString(block.LastVisiblePageID, block.LoginHandoffPageID)
			matchesTarget = expectedPageID == "" || target.PageID == expectedPageID
		case "url":
			expectedTarget = browserworkflow.NormalizeBrowserURL(run.Workflow.Route.Slots.TargetRef)
			if !browserworkflow.BrowserLoginResumeURLUsable(expectedTarget) {
				result, resultErr := r.blockPersistedWorkflowResume(ctx, run, goal, errors.New("browser resume lost the frozen workflow target"))
				return result, true, resultErr
			}
			matchesTarget = browserworkflow.BrowserTargetMatchesURL(expectedTarget, run.Workflow.Route.Facts["browser_destination"], target.URL)
		case string(app.TargetKindPublicNamedTarget):
			if run.Workflow.Browser != nil {
				expectedTarget = browserworkflow.NormalizeBrowserURL(run.Workflow.Browser.Target.CanonicalURL)
			}
			if !browserworkflow.BrowserLoginResumeURLUsable(expectedTarget) {
				result, resultErr := r.blockPersistedWorkflowResume(ctx, run, goal, errors.New("browser resume lost the identified public target"))
				return result, true, resultErr
			}
			matchesTarget = browserworkflow.BrowserPresentationURLMatchesRoute(run.Workflow, target.URL)
		default:
			result, resultErr := r.blockPersistedWorkflowResume(ctx, run, goal, errors.New("browser resume has an unsupported frozen workflow target"))
			return result, true, resultErr
		}
		if !matchesTarget {
			block.Status = app.BrowserHandoffStatusWaitingOwner
			block.LastError = "browser_login_post_login_target_mismatch"
			block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
			if err != nil {
				return Result{}, true, err
			}
			r.addAudit(ctx, app.AuditEvent{
				SessionID: sessionID,
				RunID:     run.ID,
				Actor:     "runtime",
				Type:      "browser_login_block.post_login_target_rejected",
				Summary:   target.URL,
				Fields: browserLoginBlockRuntimeFields(block, map[string]any{
					"reason":          block.LastError,
					"expected_target": expectedTarget,
					"post_login_url":  target.URL,
					"page_id":         target.PageID,
				}),
			})

			summary := browserworkflow.BrowserLoginTargetMismatchMessage(expectedTarget, target.URL)
			result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, resumeCalls, resumeApprovals)
			return result, true, resultErr
		}
		r.addAudit(ctx, app.AuditEvent{
			SessionID: sessionID,
			RunID:     run.ID,
			Actor:     "runtime",
			Type:      "browser_login_block.post_login_target_validated",
			Summary:   browserworkflow.BrowserSafeHandoffURL(block.Target, target.URL),
			Fields: browserLoginBlockRuntimeFields(block, map[string]any{
				"expected_target": expectedTarget,
				"post_login_url":  browserworkflow.BrowserSafeHandoffURL(block.Target, target.URL),
				"page_id":         target.PageID,
			}),
		})

	}

	previousOrigin := block.SiteOrigin
	block.LastVisiblePageID = target.PageID
	if block.LoginHandoffPageID == "" {
		block.LoginHandoffPageID = target.PageID
	}
	block.SiteOrigin = browserworkflow.BrowserLoginURLOrigin(target.URL)
	safeTargetURL := browserworkflow.BrowserSafeHandoffURL(block.Target, target.URL)
	block.LoginHandoffURL = safeTargetURL
	resumeArgs := workflowprofile.ClonePlanArgs(block.ResumeArgs)
	resumeArgs["url"] = safeTargetURL
	block.ResumeArgs = resumeArgs
	block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return Result{}, true, err
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     run.ID,
		Actor:     "runtime",
		Type:      "browser_login_block.post_login_target_selected",
		Summary:   target.URL,
		Fields: browserLoginBlockRuntimeFields(block, map[string]any{
			"page_id":              target.PageID,
			"previous_site_origin": previousOrigin,
			"post_login_url":       safeTargetURL,
		}),
	})

	snapshotArgs := browserworkflow.VisibleBrowserResumeArgs(block, "browser_login_block_validate_visible")
	snapshotArgs["page_id"] = target.PageID
	if strings.TrimSpace(goal) != "" {
		snapshotArgs["interaction_goal"] = goal
	}
	snapshotCall, snapshotApproval, _, err := r.runToolPlan(ctx, sessionID, run.ID, toolPlan{
		Name: toolspec.BrowserSnapshot,
		Args: snapshotArgs,
	})
	if err != nil {
		return Result{}, true, err
	}
	resumeCalls = append(resumeCalls, snapshotCall)
	if snapshotApproval != nil {
		resumeApprovals = append(resumeApprovals, *snapshotApproval)
	}
	visibleAssessment := browserworkflow.AssessBrowserAuthentication(snapshotCall, browserworkflow.BrowserLoginToolFields(snapshotCall))
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     run.ID,
		Actor:     "runtime",
		Type:      "browser_auth.visible_confirmation",
		Summary:   string(visibleAssessment.State),
		Fields: browserLoginBlockRuntimeFields(block, map[string]any{
			"phase":        "visible_snapshot",
			"tool_call_id": snapshotCall.ID,
			"state":        string(visibleAssessment.State),
			"confidence":   visibleAssessment.Confidence,
			"signals":      visibleAssessment.Signals,
		}),
	})

	visibleEvidence, evidenceReason := browserworkflow.BrowserHandoffVisibleEvidence(run.Workflow, block, snapshotCall, workflowOutcomeAdapters[app.OutcomeAdapterBrowserSnapshot](snapshotCall, block.WorkflowNodeID))
	if visibleAssessment.State != browserauth.Authenticated || evidenceReason != "" {
		block = browserworkflow.UpdateBrowserLoginBlockFromResumeCall(block, snapshotCall)
		block.Status = app.BrowserHandoffStatusWaitingOwner
		if block.LastError == "" {
			switch {
			case evidenceReason != "":
				block.LastError = evidenceReason
			case visibleAssessment.State == browserauth.Unknown:
				block.LastError = "browser_login_auth_evidence_inconclusive"
			default:
				block.LastError = "browser_login_block_still_unauthenticated"
			}
		}
		block, err = r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
		if err != nil {
			return Result{}, true, err
		}
		r.addAudit(ctx, app.AuditEvent{
			SessionID: sessionID,
			RunID:     run.ID,
			Actor:     "runtime",
			Type:      "browser_login_block.still_waiting",
			Summary:   block.LastError,
			Fields:    browserLoginBlockRuntimeFields(block, map[string]any{"tool_call_id": snapshotCall.ID}),
		})

		summary := browserworkflow.BrowserLoginStillWaitingMessage(block)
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
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     run.ID,
		Actor:     "runtime",
		Type:      "browser_login_block.visible_validated",
		Summary:   block.SiteOrigin,
		Fields:    browserLoginBlockRuntimeFields(block, map[string]any{"tool_call_id": snapshotCall.ID}),
	})

	if run.Workflow != nil {
		result, transitionErr := r.finishMatchedBrowserHandoffResume(ctx, run, goal, block, interruptedWorkflowCallID, emit)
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

func (r Runtime) reopenBrowserLoginBlock(ctx context.Context, sessionID string, run app.AgentRun, block app.BrowserLoginBlock, userReply string, calls []app.ToolCall, approvals []app.Approval, reason string) (Result, bool, error) {
	target := firstNonEmptyString(firstURL(userReply), block.LoginHandoffURL, block.ResumeArgs["url"])
	if target != "" && firstURL(userReply) != "" {
		args := workflowprofile.ClonePlanArgs(block.ResumeArgs)
		args["url"] = target
		block.ResumeArgs = args
		block.LoginHandoffURL = target
	}
	if target != "" {
		openPlan := toolPlan{
			Name: toolspec.BrowserOpen,
			Args: map[string]any{
				"url":                target,
				"browser_mode":       "collaborative",
				"presentation":       "visible",
				"surface_visible":    true,
				"reason":             reason,
				"owner_id":           block.OwnerID,
				"browser_profile_id": block.BrowserProfileID,
			},
		}
		openCall, approval, _, err := r.runToolPlan(ctx, sessionID, run.ID, openPlan)
		if err != nil {
			return Result{}, true, err
		}
		calls = append(calls, openCall)
		if approval != nil {
			approvals = append(approvals, *approval)
		}
		if opened, ok := browserworkflow.BrowserSelectedTabTarget(openCall); ok {
			block.LoginHandoffURL = opened.URL
			block.LoginHandoffPageID = opened.PageID
			block.LastVisiblePageID = opened.PageID
			block.SiteOrigin = browserworkflow.BrowserLoginURLOrigin(opened.URL)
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
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     run.ID,
		Actor:     "runtime",
		Type:      "browser_login_block.reopened",
		Summary:   target,
		Fields:    browserLoginBlockRuntimeFields(block, map[string]any{"reason": reason}),
	})

	summary := browserworkflow.BrowserLoginReopenedMessage(block, target)
	result, resultErr := r.finishBrowserLoginBlockedRun(ctx, run, block, summary, calls, approvals)
	return result, true, resultErr
}

func (r Runtime) finishBrowserLoginBlockedRun(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock, summary string, calls []app.ToolCall, approvals []app.Approval) (Result, error) {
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

func (r Runtime) finishBrowserLoginCanceledRun(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock) (Result, error) {
	if run.Workflow != nil {
		run.Workflow.Status = app.WorkflowStatusBlocked
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: "canceled browser", State: "cancelled", Summary: "已取消浏览器登录交接，原任务没有继续执行。可见浏览器页面保持打开。",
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

func (r Runtime) finishMatchedBrowserHandoffResume(ctx context.Context, run app.AgentRun, goal string, block app.BrowserLoginBlock, interruptedCallID string, emit StreamHandler) (Result, error) {
	if run.Workflow == nil || !browserworkflow.BrowserHandoffProfileRevisionSupported(run.Workflow.Plan.ProfileID, run.Workflow.Plan.ProfileRevision) {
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
		if !browserHandoffResetPersisted(run, block.WorkflowNodeID) {
			if err := resetBrowserWorkflowAfterHandoff(&run, block.WorkflowNodeID); err != nil {
				return Result{}, err
			}
			run.State = "executing"
			run.CompletedAt = nil
			saved, saveErr := r.saveRun(ctx, run)
			if saveErr != nil {
				return Result{}, fmt.Errorf("persist reset browser run: %w", saveErr)
			}
			run = saved
			r.addAudit(ctx, app.AuditEvent{
				SessionID: run.SessionID, RunID: run.ID, Actor: "runtime",
				Type:    "browser_login_block.pre_login_refs_discarded",
				Summary: "Reset managed browser workflow to hidden target reacquisition using a new session generation",
				Fields: browserLoginBlockRuntimeFields(block, map[string]any{
					"interrupted_tool_call_id": interruptedCallID,
					"visible_generation":       block.SessionGeneration,
				}),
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

func browserHandoffResetPersisted(run app.AgentRun, nodeID app.WorkflowNodeID) bool {
	if run.Workflow == nil || len(run.Workflow.ActiveNodeIDs) != 1 || run.Workflow.ActiveNodeIDs[0] != nodeID {
		return false
	}
	node, ok := run.Workflow.Nodes[nodeID]
	return ok && node.Stage == browserworkflow.BrowserHandoffResetStage(run.Workflow.Plan.ProfileID) && len(node.OutcomeRefs) == 0 &&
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
	r.addAudit(ctx, app.AuditEvent{
		SessionID: block.SessionID, RunID: block.RunID, Actor: "runtime",
		Type: "browser_login_block.resolved", Summary: block.SiteOrigin,
		Fields: browserLoginBlockRuntimeFields(block, nil),
	})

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
		r.addAudit(ctx, app.AuditEvent{
			SessionID: block.SessionID, RunID: block.RunID, Actor: "runtime",
			Type:    "browser_login_block.terminal_update_failed",
			Summary: err.Error(),
			Fields:  browserLoginBlockRuntimeFields(block, map[string]any{"target_status": status}),
		})

	}
}

func beginBrowserHandoffTransition(block *app.BrowserLoginBlock, runtimeID string) {
	if block == nil {
		return
	}
	now := time.Now().UTC()
	block.TransitionOwnerID = firstNonEmptyString(runtimeID, "runtime")
	leaseUntil := now.Add(browserHandoffTransitionLease)
	block.TransitionLeaseUntil = &leaseUntil
}

func (r Runtime) claimBrowserHandoffTransition(ctx context.Context, block app.BrowserLoginBlock) (app.BrowserLoginBlock, bool, error) {
	now := time.Now().UTC()
	if block.TransitionOwnerID == firstNonEmptyString(r.instanceID, "runtime") &&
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

func (r Runtime) browserHandoffInterruptedCallID(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock) (string, error) {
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
			browserworkflow.BrowserOutputNeedsLoginBlock(browserworkflow.BrowserLoginToolFields(call)) {
			return call.ID, nil
		}
	}
	return "", nil
}

func resetBrowserWorkflowAfterHandoff(run *app.AgentRun, nodeID app.WorkflowNodeID) error {
	if run == nil || run.Workflow == nil || workflowPlanDigest(run.Workflow.Plan) != run.Workflow.PlanDigest {
		return errors.New("persisted workflow plan digest mismatch during browser handoff")
	}
	if len(run.Workflow.ActiveNodeIDs) != 1 || run.Workflow.ActiveNodeIDs[0] != nodeID {
		return errors.New("browser handoff does not own the active workflow node")
	}
	nodePlan, ok := workflowPlanNode(run.Workflow.Plan, nodeID)
	if !ok {
		return errors.New("browser handoff workflow node is missing from the frozen plan")
	}
	node, ok := run.Workflow.Nodes[nodeID]
	if !ok || node.Status != app.WorkflowNodeActive || node.Attempts >= nodePlan.MaxAttempts {
		return errors.New("browser handoff workflow node is not resumable")
	}
	node.Stage = browserworkflow.BrowserHandoffResetStage(run.Workflow.Plan.ProfileID)
	node.CurrentScope = nodePlan.InitialScope
	node.ScopeRevision++
	node.LastDirectory = nil
	node.SelectedEntries = nil
	node.OutcomeRefs = nil
	node.LastAssessment = nil
	for _, transition := range nodePlan.Transitions {
		if browserworkflow.BrowserHandoffPreservedTransitions[transition.ID] {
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
