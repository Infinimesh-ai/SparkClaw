package browser

import (
	"context"
	"slices"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// Host is the hub a browser tool runs against: core.Host plus the managed
// browser adapter, which core does not know.
type Host interface {
	core.Host
	// BrowserAutomation is the managed browser adapter; nil when none is wired.
	BrowserAutomation() browserautomation.Adapter
}

// hub is the Host a browser tool runs against.
type hub struct{ Host }

func hubOf(host core.Host) hub { return hub{host.(Host)} }

// Register declares the browser tools with the hub.
func Register(registrar core.Registrar) {
	registrations := map[string]core.Registration{
		"browser.read":                   browserReadRegistration(),
		"browser.identify_public_target": browserPublicTargetRegistration(),
		"browser.visual_inspect":         browserVisualRegistration(),
		"browser.status": core.WorkflowRegistration(core.Registration{Enabled: browserAutomationEnabled, Run: func(host core.Host, ctx context.Context, _ string, args map[string]any, sessionID, _ string) (core.Result, error) {
			return hubOf(host).browserAutomationHealth(ctx, args, sessionID)
		}}, app.ToolCapabilityBrowserHealth, nil, "Check browser automation availability.", "Use before interaction when provider health is unknown.", "Do not use for public search.", app.ToolEffectExternalRead),
		"browser.list_tabs":  browserAutomationRegistration(app.ToolCapabilityBrowserListTabs, "List tabs in the managed browser session.", app.ToolEffectExternalRead),
		"browser.open":       browserAutomationRegistration(app.ToolCapabilityBrowserOpen, "Open a URL in a managed browser tab.", app.ToolEffectExternalRead),
		"browser.focus":      browserAutomationRegistration(app.ToolCapabilityBrowserFocus, "Focus a managed browser tab.", app.ToolEffectExternalRead),
		"browser.close":      browserAutomationRegistration(app.ToolCapabilityBrowserClose, "Close a managed browser tab opened by the active Workflow.", app.ToolEffectExternalInteract),
		"browser.navigate":   browserAutomationRegistration(app.ToolCapabilityBrowserNavigate, "Navigate a managed browser tab.", app.ToolEffectExternalRead),
		"browser.snapshot":   browserAutomationRegistration(app.ToolCapabilityBrowserSnapshot, "Capture structured browser page state.", app.ToolEffectExternalRead),
		"browser.screenshot": browserScreenshotRegistration(),
		"browser.wait":       browserAutomationRegistration(app.ToolCapabilityBrowserWait, "Wait for observable browser state.", app.ToolEffectExternalRead),
		"browser.click":      browserInteractionClickRegistration(),
		"browser.validate_transition": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.validateBrowserTransition)},
			app.ToolCapabilityBrowserTransitionValidate, nil,
			"Validate one ordered browser state transition.",
			"Use as the Runtime-owned deterministic stage after every browser action and fresh snapshot.",
			"Do not decide semantic goal satisfaction.", app.ToolEffectLocalCompute),
		"browser.assess_goal": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.assessBrowserGoal)},
			app.ToolCapabilityBrowserGoalAssess, nil,
			"Assess a frozen browser interaction goal from current cited snapshot evidence.",
			"Use only after target validation in browser.interaction.",
			"Do not execute actions or cite an earlier snapshot.", app.ToolEffectLocalCompute),
		"browser.type": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.typeBrowserFormDraft)},
			app.ToolCapabilityBrowserFormType, nil,
			"Fill one ordinary form field.", "Use only in browser.interaction with a current bound snapshot and an exact owner value.",
			"Do not enter credentials, codes, or payment data.", app.ToolEffectExternalInteract),
		"browser.select": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.selectBrowserFormDraft)},
			app.ToolCapabilityBrowserFormSelect, nil,
			"Select one ordinary form option.", "Use only in browser.interaction with a current bound snapshot and an exact owner value.",
			"Do not select payment, credential, or consequential controls.", app.ToolEffectExternalInteract),
		"browser.finish": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.finishBrowserInteraction)},
			app.ToolCapabilityBrowserInteractionFinish, nil,
			"End a browser.interaction step loop on the latest snapshot.",
			"Use when the latest snapshot shows the owner request is done or holds the answer.",
			"Do not use while a further page action is still needed.", app.ToolEffectLocalCompute),
		"browser.request_user": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.requestBrowserOwner)},
			app.ToolCapabilityBrowserRequestUser, nil,
			"Hand the next browser step to the owner.",
			"Use when the next step is a sign-in, a captcha, a password, code or payment field, an action that cannot be undone, or a choice the request does not settle.",
			"Do not use for an ordinary field or link the request already settles.", app.ToolEffectLocalCompute),
		"browser.visual_locate": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.locateBrowserVisual)},
			app.ToolCapabilityBrowserVisualLocate, nil,
			"Find a target the latest snapshot does not list on a screenshot of the page.",
			"Use in the browser.interaction step loop when the control the next step needs is not in the snapshot, such as a button drawn on a canvas.",
			"Do not use for a control the snapshot lists or to read the page.", app.ToolEffectExternalRead),
		"browser.click_point": core.WorkflowRegistration(
			core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.clickBrowserPoint)},
			app.ToolCapabilityBrowserClickPoint, nil,
			"Click the page point browser.visual_locate found where no snapshot control is.",
			"Use only as the Runtime-owned step after a located point on the latest snapshot.",
			"Do not use without a located point on the latest snapshot.", app.ToolEffectExternalInteract),
	}
	for _, definition := range definitions() {
		registration, ok := registrations[definition.Name]
		if !ok {
			panic("toolhub/browser: definition " + definition.Name + " has no registration")
		}
		registrar.Register(core.Tool{Definition: definition, Registration: registration})
	}
}

// hubRun lifts a browser handler that needs the context, arguments, session
// and run into a core.Executor.
func hubRun(fn func(hub, context.Context, map[string]any, string, string) (core.Result, error)) core.Executor {
	return func(host core.Host, ctx context.Context, _ string, args map[string]any, sessionID, runID string) (core.Result, error) {
		return fn(hubOf(host), ctx, args, sessionID, runID)
	}
}

func browserAutomationEnabled(cfg config.Config) bool {
	return cfg.Tools.BrowserAutomation.Enabled
}

func infoEnabled(cfg config.Config) bool {
	return cfg.Tools.Web.Search.Enabled
}

func browserAutomationPassthrough() core.Executor {
	return func(host core.Host, ctx context.Context, name string, args map[string]any, sessionID, _ string) (core.Result, error) {
		return hubOf(host).browserAutomationTool(ctx, name, args, sessionID)
	}
}

func browserAutomationRegistration(capability string, summary string, riskEffect app.ToolEffect) core.Registration {
	return core.WorkflowRegistration(
		core.Registration{Enabled: browserAutomationEnabled, Run: browserAutomationPassthrough()},
		capability, nil,
		summary, "Use only inside a registered managed-browser Workflow.", "Do not use for public discovery or local document work.", riskEffect,
	)
}

func browserInteractionClickRegistration() core.Registration {
	return core.WorkflowRegistration(
		core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.clickBrowserInteraction)},
		app.ToolCapabilityBrowserClick, nil,
		"Click a referenced page control.", "Use only inside browser.interaction after a current structured snapshot.",
		"Do not use for unsafe consequential controls or outside a registered managed-browser Workflow.", app.ToolEffectExternalInteract,
	)
}

func browserScreenshotRegistration() core.Registration {
	registration := browserAutomationRegistration("browser.legacy", "Capture a browser screenshot.", app.ToolEffectExternalRead)
	registration.Directory.OutputKinds = []app.OutputKind{app.OutputKindImage}
	return registration
}

func browserReadRegistration() core.Registration {
	registration := core.WorkflowRegistration(
		core.Registration{Run: hubRun(hub.browserRead)}, app.ToolCapabilityBrowserPageRead,
		map[string]string{app.CapabilityQualifierOperation: app.CapabilityOperationRead},
		"Read the already opened managed browser page and extract bounded source-page evidence.",
		"Use in browser.page_read after browser.status and browser.open have completed.",
		"Do not use for public discovery or local document work.", app.ToolEffectExternalRead,
	)
	registration.Capabilities = append(registration.Capabilities,
		app.CapabilityDescriptor{Name: "web.page.read", Qualifiers: map[string]string{app.CapabilityQualifierOperation: app.CapabilityOperationRead}},
		app.CapabilityDescriptor{Name: "browser.legacy"},
	)
	return registration
}

func browserPublicTargetRegistration() core.Registration {
	return core.WorkflowRegistration(
		core.Registration{Enabled: func(cfg config.Config) bool { return browserAutomationEnabled(cfg) && infoEnabled(cfg) }, Run: hubRun(hub.identifyPublicBrowserTarget)},
		app.ToolCapabilityBrowserPublicTarget, nil,
		"Bind the first Info-ranked structured URL that passes public HTTPS safety validation.",
		"Use only after a registered browser target misses and web.search has completed in the active browser Workflow.",
		"Do not parse answer prose, rescore results, write the destination registry, or accept a model-authored URL.", app.ToolEffectLocalCompute,
	)
}

func browserVisualRegistration() core.Registration {
	registration := core.WorkflowRegistration(
		core.Registration{Enabled: browserAutomationEnabled, Run: hubRun(hub.inspectBrowserVisual)},
		app.ToolCapabilityBrowserVisualInspect, nil,
		"Inspect one generation-bound browser screenshot with the Fast image lane.",
		"Use only in the optional visual stage of an active managed-browser Workflow with a frozen typed reason.",
		"Do not return coordinates or executable element refs, and do not use outside a fresh structured snapshot.", app.ToolEffectExternalRead,
	)
	registration.Directory.OutputKinds = []app.OutputKind{app.OutputKindImage}
	return registration
}

// definitions are the browser tool schemas.
func definitions() []app.ToolDefinition {
	return []app.ToolDefinition{
		{
			Name:        "browser.read",
			Description: "Read a public HTTP(S) page through the mode-safe access path. Browser sessions use Playwright-rendered task-tab text and typed page evidence; use browser.snapshot separately for executable controls.",
			InputSchema: core.Schema("object", []string{"url"}, map[string]any{
				"url":                     map[string]any{"type": "string"},
				"max_bytes":               map[string]any{"type": "number"},
				"timeout_ms":              map[string]any{"type": "number"},
				"browser_mode":            core.StringSchema(),
				"presentation":            core.StringSchema(),
				"surface_visible":         core.BooleanSchema(),
				"force_browser_session":   core.BooleanSchema(),
				"browser_session":         core.BooleanSchema(),
				"require_browser_session": core.BooleanSchema(),
				"reuse_active_page":       core.BooleanSchema(),
				"disable_hidden_browser":  core.BooleanSchema(),
				"visible_browser":         core.BooleanSchema(),
				"owner_id":                core.StringSchema(),
				"browser_profile_id":      core.StringSchema(),
				"site_realm":              core.StringSchema(),
				"account_hint":            core.StringSchema(),
				"login_handoff_completed": core.BooleanSchema(),
			}),
			OutputSchema: core.ObjectSchema([]string{"url", "status_code", "content_type", "title", "text", "bytes", "truncated", "untrusted", "untrusted_external_content", "warning"}, map[string]any{
				"url":                          core.StringSchema(),
				"status_code":                  core.IntegerSchema(),
				"status_code_source":           core.StringSchema(),
				"content_type":                 core.StringSchema(),
				"title":                        core.StringSchema(),
				"text":                         core.StringSchema(),
				"bytes":                        core.IntegerSchema(),
				"truncated":                    core.BooleanSchema(),
				"untrusted":                    core.BooleanSchema(),
				"untrusted_external_content":   core.BooleanSchema(),
				"warning":                      core.StringSchema(),
				"extractor":                    core.StringSchema(),
				"readability_status":           core.StringSchema(),
				"readability_error":            core.StringSchema(),
				"readability_length":           core.IntegerSchema(),
				"readability_readerable":       core.BooleanSchema(),
				"needs_structure_snapshot":     core.BooleanSchema(),
				"structure_snapshot_reasons":   core.StringArraySchema(),
				"excerpt":                      core.StringSchema(),
				"byline":                       core.StringSchema(),
				"site_name":                    core.StringSchema(),
				"lang":                         core.StringSchema(),
				"published_time":               core.StringSchema(),
				"snapshot_ref":                 core.StringSchema(),
				"snapshot_object_key":          core.StringSchema(),
				"snapshot_error":               core.StringSchema(),
				"read_mode":                    core.StringSchema(),
				"browser_mode":                 core.StringSchema(),
				"presentation":                 core.StringSchema(),
				"surface_visible":              core.BooleanSchema(),
				"rendered":                     core.BooleanSchema(),
				"browser_provider":             core.StringSchema(),
				"browser_duration_ms":          core.IntegerSchema(),
				"browser_actions":              core.StringArraySchema(),
				"browser_read_source":          core.StringSchema(),
				"browser_ready_state":          core.StringSchema(),
				"browser_lang":                 core.StringSchema(),
				"browser_html_length":          core.IntegerSchema(),
				"browser_html_truncated":       core.BooleanSchema(),
				"browser_text_length":          core.IntegerSchema(),
				"browser_text_truncated":       core.BooleanSchema(),
				"browser_scroll_height":        core.IntegerSchema(),
				"browser_snapshot_text":        core.StringSchema(),
				"browser_session_error":        core.StringSchema(),
				"browser_session_warnings":     core.ObjectValueSchema(),
				"browser_page_auth_state":      core.StringSchema(),
				"browser_page_auth_confidence": core.StringSchema(),
				"browser_page_auth_signals":    core.StringArraySchema(),
				"auth_challenge_detected":      core.BooleanSchema(),
				"auth_challenge_kind":          core.StringSchema(),
				"auth_site_origin":             core.StringSchema(),
				"auth_site_realm":              core.StringSchema(),
				"browser_auth_status":          core.StringSchema(),
				"browser_auth_strategy":        core.StringSchema(),
				"browser_profile_id":           core.StringSchema(),
				"owner_id":                     core.StringSchema(),
				"account_hint":                 core.StringSchema(),
				"login_surface":                core.StringSchema(),
				"login_handoff_required":       core.BooleanSchema(),
				"login_handoff_opened":         core.BooleanSchema(),
				"login_handoff_url":            core.StringSchema(),
				"login_handoff_provider":       core.StringSchema(),
				"login_handoff_error":          core.StringSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  30000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "browser.identify_public_target",
			Description: "Select the first provider-ranked structured Info result URL that passes mandatory public HTTPS and redirect validation.",
			InputSchema: core.Schema("object", nil, map[string]any{}),
			OutputSchema: core.ObjectSchema([]string{"status", "evidence_id", "resolution_source", "owner_target_phrase", "requested_surface_kind", "info_result_index", "source_result_ref", "canonical_entry_url", "normalized_final_url", "safety_gate_status", "created_at", "untrusted"}, map[string]any{
				"status":                  core.StringSchema(),
				"evidence_id":             core.StringSchema(),
				"resolution_source":       core.StringSchema(),
				"owner_target_phrase":     core.StringSchema(),
				"requested_surface_kind":  core.StringSchema(),
				"info_request_id":         core.StringSchema(),
				"info_result_index":       core.IntegerSchema(),
				"source_result_ref":       core.StringSchema(),
				"canonical_entry_url":     core.StringSchema(),
				"normalized_final_url":    core.StringSchema(),
				"observed_redirect_chain": core.StringArraySchema(),
				"safety_gate_status":      core.StringSchema(),
				"created_at":              core.StringSchema(),
				"untrusted":               core.BooleanSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  10000, Sandbox: "forbidden", Audit: "always",
		},
		{
			Name:        "browser.visual_inspect",
			Description: "Capture and inspect one fresh generation-bound browser screenshot, then revalidate structured page identity after Fast inference.",
			InputSchema: core.Schema("object", []string{"page_id", "snapshot_id", "session_generation", "page_generation", "snapshot_digest", "reason"}, map[string]any{
				"page_id": map[string]any{"type": []any{"string", "number"}}, "snapshot_id": core.StringSchema(),
				"session_generation": map[string]any{"type": []any{"string", "number"}},
				"page_generation":    map[string]any{"type": []any{"string", "number"}},
				"snapshot_digest":    core.StringSchema(), "reason": core.StringSchema(), "question": core.StringSchema(),
				"browser_mode": core.StringSchema(), "presentation": core.StringSchema(), "surface_visible": core.BooleanSchema(),
			}),
			OutputSchema: core.ObjectSchema([]string{"status", "evidence_id", "reason", "session_generation", "page_generation", "page_id", "snapshot_id", "snapshot_digest", "post_snapshot_id", "normalized_url", "screenshot_ref", "screenshot_digest", "summary", "model", "profile", "lane", "created_at", "untrusted"}, map[string]any{
				"status": core.StringSchema(), "evidence_id": core.StringSchema(), "reason": core.StringSchema(),
				"session_generation": core.IntegerSchema(), "page_generation": core.IntegerSchema(), "page_id": core.StringSchema(),
				"snapshot_id": core.StringSchema(), "snapshot_digest": core.StringSchema(), "post_snapshot_id": core.StringSchema(),
				"normalized_url": core.StringSchema(), "screenshot_ref": core.StringSchema(), "screenshot_digest": core.StringSchema(),
				"summary": core.StringSchema(), "model": core.StringSchema(), "profile": core.StringSchema(), "lane": core.StringSchema(),
				"created_at": core.StringSchema(), "untrusted": core.BooleanSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  125000, Sandbox: "forbidden", Audit: "always",
		},
		browserAutomationDefinition("browser.status", "Check whether the managed Playwright browser adapter is available.", nil, nil, []string{"tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.list_tabs", "List task-owned tabs in the managed SparkClaw Chromium session.", nil, nil, []string{"tool", "output", "pages", "untrusted", "provider"}),
		browserAutomationDefinition("browser.open", "Open a URL in a managed task-owned Chromium tab.", []string{"url"}, nil, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.focus", "Focus/select a browser page/tab by stable page identifier.", []string{"page_id"}, nil, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.close", "Close a managed Chromium tab opened by the active Workflow, using its stable page identifier.", []string{"page_id"}, nil, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.navigate", "Navigate the current or selected tab to a URL while preserving browser context.", []string{"url"}, []string{"page_id"}, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.snapshot", "Take a structured page snapshot for reading and stable element refs.", nil, []string{"page_id", "interaction_goal", "url", "browser_page_ref", "verbose", "filePath", "all_controls", "boxes"}, []string{"tool", "raw_tool", "output", "text", "untrusted", "provider"}),
		browserAutomationDefinition("browser.screenshot", "Take a browser screenshot for visual confirmation.", nil, nil, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.wait", "Wait for visible text or observable page state before continuing.", nil, []string{"page_id", "text"}, []string{"tool", "raw_tool", "output", "text", "untrusted", "provider"}),
		browserAutomationDefinition("browser.click", "Click a clear element ref from the latest browser snapshot.", []string{"uid"}, []string{"page_id", "snapshot_id", "expected_effect"}, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		{
			Name:        "browser.validate_transition",
			Description: "Deterministically validate one before/click/after browser transition without deciding whether the owner goal is satisfied.",
			InputSchema: core.Schema("object", []string{"before_snapshot_id", "after_snapshot_id", "element_ref"}, map[string]any{
				"schema_version":     core.IntegerSchema(),
				"before_snapshot_id": core.StringSchema(),
				"after_snapshot_id":  core.StringSchema(),
				"element_ref":        core.StringSchema(),
			}),
			OutputSchema: core.ObjectSchema([]string{"schema_version", "status", "code", "before_snapshot_id", "after_snapshot_id", "state_changed", "session_generation"}, map[string]any{
				"schema_version":     core.IntegerSchema(),
				"status":             core.StringSchema(),
				"code":               core.StringSchema(),
				"before_snapshot_id": core.StringSchema(),
				"after_snapshot_id":  core.StringSchema(),
				"page_id":            core.StringSchema(),
				"element_ref":        core.StringSchema(),
				"session_generation": core.IntegerSchema(),
				"state_changed":      core.BooleanSchema(),
				"before_digest":      core.StringSchema(),
				"after_digest":       core.StringSchema(),
				"click_count":        core.IntegerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  5000, Sandbox: "forbidden", Audit: "always",
		},
		{
			Name:        "browser.assess_goal",
			Description: "Assess the frozen browser goal against one current snapshot using explicit snapshot-owned evidence citations. A matching clickable control proves only that a next action is available, so use progress until current page state proves the requested effect. Use satisfied, success, or succeeded only when the cited snapshot proves the frozen goal is met.",
			InputSchema: core.Schema("object", []string{"snapshot_id", "verdict", "evidence_refs"}, map[string]any{
				"snapshot_id":   core.StringSchema(),
				"verdict":       map[string]any{"type": "string", "enum": []any{"satisfied", "success", "succeeded", "progress", "failure"}},
				"evidence_refs": core.StringArraySchema(),
				"reason":        core.StringSchema(),
			}),
			OutputSchema: core.ObjectSchema([]string{"schema_version", "status", "code", "snapshot_id", "goal_satisfied", "evidence_refs", "reason_code"}, map[string]any{
				"schema_version":     core.IntegerSchema(),
				"status":             core.StringSchema(),
				"code":               core.StringSchema(),
				"snapshot_id":        core.StringSchema(),
				"page_id":            core.StringSchema(),
				"session_generation": core.IntegerSchema(),
				"goal_satisfied":     core.BooleanSchema(),
				"evidence_refs":      core.StringArraySchema(),
				"reason":             core.StringSchema(),
				"reason_code":        core.StringSchema(),
				"click_count":        core.IntegerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  5000, Sandbox: "forbidden", Audit: "always",
		},
		browserAutomationDefinition("browser.type", "Fill one ordinary field with an exact owner-supplied value using a ref from the latest bound snapshot; submit=true presses Enter afterwards.", []string{"uid", "page_id", "snapshot_id", "session_generation", "page_generation", "text"}, []string{"submit"}, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		{
			Name:        "browser.finish",
			Description: "End the browser step loop: the latest snapshot shows the owner request is done, or holds the answer to it.",
			InputSchema: core.Schema("object", []string{"snapshot_id"}, map[string]any{
				"snapshot_id": core.StringSchema(),
			}),
			OutputSchema: core.ObjectSchema([]string{"schema_version", "status", "snapshot_id"}, map[string]any{
				"schema_version":     core.IntegerSchema(),
				"status":             core.StringSchema(),
				"snapshot_id":        core.StringSchema(),
				"page_id":            core.StringSchema(),
				"url":                core.StringSchema(),
				"session_generation": core.IntegerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  5000, Sandbox: "forbidden", Audit: "always",
		},
		{
			Name:        "browser.request_user",
			Description: "Stop and ask the owner to do or decide the next step on the page: a sign-in, a captcha, a password, verification code or payment field, an action that cannot be undone (send, delete, pay, purchase, publish, authorize), or a choice the request does not settle.",
			InputSchema: core.Schema("object", []string{"snapshot_id", "reason", "message"}, map[string]any{
				"snapshot_id": core.StringSchema(),
				"reason":      map[string]any{"type": "string", "enum": browserRequestUserReasons()},
				"message":     core.StringSchema(),
			}),
			OutputSchema: core.ObjectSchema([]string{"schema_version", "status", "reason", "snapshot_id"}, map[string]any{
				"schema_version":     core.IntegerSchema(),
				"status":             core.StringSchema(),
				"reason":             core.StringSchema(),
				"message":            core.StringSchema(),
				"control":            core.StringSchema(),
				"snapshot_id":        core.StringSchema(),
				"page_id":            core.StringSchema(),
				"url":                core.StringSchema(),
				"session_generation": core.IntegerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  5000, Sandbox: "forbidden", Audit: "always",
		},
		{
			Name:        "browser.visual_locate",
			Description: "Look for the control the next step needs on a screenshot of the page when the latest snapshot does not list it, for example a button drawn on a canvas or a custom control without an accessible name. Runtime clicks the target it finds and takes a fresh snapshot.",
			InputSchema: core.Schema("object", []string{"snapshot_id", "target"}, map[string]any{
				"snapshot_id": core.StringSchema(),
				"target":      map[string]any{"type": "string", "description": "The text on the target, or what it looks like and means when it shows no text."},
			}),
			OutputSchema: core.ObjectSchema([]string{"schema_version", "status", "snapshot_id"}, map[string]any{
				"schema_version": core.IntegerSchema(), "status": core.StringSchema(), "target": core.StringSchema(),
				"label": core.StringSchema(), "snapshot_id": core.StringSchema(), "page_id": core.StringSchema(),
				"url": core.StringSchema(), "session_generation": core.IntegerSchema(), "page_generation": core.IntegerSchema(),
				"point_space": core.StringSchema(), "x": map[string]any{"type": "number"}, "y": map[string]any{"type": "number"}, "viewport": core.ObjectValueSchema(),
				"hit_ref": core.StringSchema(), "hit_short_ref": core.StringSchema(), "hit_role": core.StringSchema(), "hit_name": core.StringSchema(),
				"screenshots": core.IntegerSchema(), "full_page": core.BooleanSchema(), "screenshot_digest": core.StringSchema(),
				"model_calls": core.IntegerSchema(), "prompt_tokens": core.IntegerSchema(),
				"reason": core.StringSchema(), "message": core.StringSchema(), "control": core.StringSchema(),
				"owner_id": core.StringSchema(), "browser_profile_id": core.StringSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  125000, Sandbox: "forbidden", Audit: "always",
		},
		browserAutomationDefinition("browser.click_point", "Click the page point the latest browser.visual_locate found on the latest bound snapshot, where no snapshot control is.", []string{"page_id", "snapshot_id", "session_generation", "page_generation"}, nil, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
		browserAutomationDefinition("browser.select", "Select one ordinary option with an exact owner-supplied value using a ref from the latest bound snapshot.", []string{"uid", "page_id", "snapshot_id", "session_generation", "page_generation", "value"}, nil, []string{"tool", "raw_tool", "output", "untrusted", "provider"}),
	}
}

func browserAutomationDefinition(name, description string, required []string, extraInput []string, outputRequired []string) app.ToolDefinition {
	spec, _ := toolspec.Lookup(name)
	return app.ToolDefinition{
		Name:        name,
		Description: description,
		InputSchema: core.Schema("object", required, browserAutomationInputProperties(required, extraInput)),
		OutputSchema: core.ObjectSchema(outputRequired, map[string]any{
			"tool":            core.StringSchema(),
			"raw_tool":        core.StringSchema(),
			"arguments":       core.ObjectValueSchema(),
			"output":          core.ObjectValueSchema(),
			"text":            core.StringSchema(),
			"pages":           core.ArraySchema(core.ObjectValueSchema()),
			"browser_mode":    core.StringSchema(),
			"presentation":    core.StringSchema(),
			"surface_visible": core.BooleanSchema(),
			"untrusted":       core.BooleanSchema(),
			"provider":        core.StringSchema(),
			"duration_ms":     core.IntegerSchema(),
		}),
		Idempotent: spec.Risk == app.RiskRead,
		TimeoutMS:  30000,
		Sandbox:    "forbidden",
		Audit:      "always",
	}
}

func browserAutomationInputProperties(required []string, extra []string) map[string]any {
	all := slices.Clone(required)
	all = append(all, extra...)
	all = append(all, "mode", "target_kind", "focused", "current_focus", "rich_text", "timeout_ms", "reason", "browser_mode", "presentation", "surface_visible", "disable_hidden_browser", "visible_browser")
	out := map[string]any{}
	for _, field := range all {
		switch field {
		case "page_id":
			out[field] = map[string]any{"type": []any{"string", "number"}}
		case "uid", "url", "text", "value", "mode", "target_kind", "reason", "browser_mode", "presentation", "browser_page_ref", "filePath", "snapshot_id", "expected_effect", "interaction_goal":
			out[field] = core.StringSchema()
		case "focused", "current_focus", "rich_text", "surface_visible", "disable_hidden_browser", "visible_browser", "verbose", "submit", "all_controls":
			out[field] = core.BooleanSchema()
		case "session_generation", "page_generation":
			out[field] = map[string]any{"type": []any{"string", "number"}}
		case "timeout_ms":
			out[field] = map[string]any{"type": "number"}
		}
	}
	return out
}
