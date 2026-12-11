# Architecture refactor report — 2026-12-10

Language: English | [简体中文](../../zh-cn/docs/reports/architecture-refactor-report-20261210.md)

The [architecture refactoring plan](../architecture-refactor-plan.md) is implemented in code through `1de1d318`, and the follow-up pass below closed the last file of L1/L2; open are the verification items that need devices, LocalMind or a deployment. work2 runs the earlier `0deb31a0`; nothing after it is pushed or deployed. The gateway and `services/link` suites, the WebChat and desktop suites, and the contract and build checks pass.

## Completed

Phases 0 to 5 of the plan were written on 2026-12-09/10 (see section 11 of the plan). This pass closed the items section 11 had left open:

- **Domain packages in `agent` (L1, L2).** Domain subpackages join the core through `workflowprofile` interfaces (for example `ApprovalComposerProfile`, `ApprovedFinalAnswerProfile`, `LoginHandoffProfile`, `DocumentPolicyHost`) and core extension points in `internal/agent/hooks_*.go` (grounded summaries with ordered phases, intent targets, outcome refinements, approval composers, document context, scoped reads, route admission). Only the composition files `internal/agent/domains*.go` import a domain subpackage; three `domain_imports_*_test.go` guards enforce it. Documents, browser, weather and goal code moved into their subpackages; mail and schedule have new packages `agent/mail` and `agent/schedule`.
- **`toolhub` (L3, L5).** `core.Host` carries no domain types; McDonald's, medicine, browser and weather declare their own `Host`. Schedule tools moved to `toolhub/schedule`; `core.Registration` gained `Resource` for execution-scope requirements.
- **Tool names (L4).** No tool-name literal remains in production code outside `toolhub`/`toolspec`; `toolspec/literals_test.go` keeps it so.
- **Small items of section 4.2.** Typed OCR outcomes; `/readyz` without side effects; throttled `TouchClient`; `app` a pure-types leaf again; a WebChat/Gateway contract reconciliation test; a desktop diagnostics log for ignored errors.
- **Documentation.** `CHANGELOG.md` lists the removals and behavior changes of the whole refactor; the playbook's quick reference describes the current layout.

## Behavior changes

The whole refactor's changes are listed in `CHANGELOG.md`. This pass added:

- `GET /readyz` returns 503 when a runtime directory is missing instead of creating it; startup creates the directories.
- Bearer authentication records a client's last-seen time at most once a minute.
- The desktop writes `<userData>/logs/desktop-diagnostics.log` (scope, error name and code, a bounded message; at most one line per scope every 5 s; rotated at 1 MiB).
- The WebChat type `ModelCall` no longer declares `fallback`, which the Gateway never sent.

The `agent` and `toolhub` moves are meant to change no behavior; ordered checks keep their order and every commit passed the agent, gateway and cmd suites.

## Follow-up pass: F1, G1–G6, F6, F9 (2026-12-10)

The code items of the [refactoring follow-up plan](../refactor-followup-plan.md), on local `main` after `347a8670` (commits `43ac6452` to `ef8fb238`). Not pushed or deployed. `go build ./...`, `go vet ./...` and the full gateway and `services/link` suites pass.

| Commit | Item | What |
|---|---|---|
| `43ac6452` | F1 | Golden record of the browser login handoff: audit events, block and run writes and the result, for the full handoff, reply variants, mismatch, rejection, lost continuity and restarts from all five transition statuses |
| `7292597f` | G1–G6 | Ratchet tests (`internal/ratchet`) with the numbers in `testdata/ratchets.json` |
| `de13ef78`, `b58aee39`, `c0a88390`, `ab835a83` | F6 | `browser_login_block.go` split in four steps; now `internal/agent/login_handoff.go` |
| `27fe6cda` | F9 P2 | All core aliases of `workflowprofile` removed |
| `89383cbf` | F9 P4 | Browser snapshot payload readers moved from `workflowprofile` to `agent/browser` |
| `c175bcf6` | F9 P1 | Two browser-only helpers moved from `workflowprofile` to `agent/browser` |
| `ef8fb238` | F9 P5 | `toolhub/medicine_repository.go` folded into the hub's domain wiring |

### Where the lines went

Non-test Go lines as the ratchets measure them, `347a8670` → `ef8fb238`:

| Place | Before | After | Change |
|---|---|---|---|
| Top level of `agent` | 27,733 | 26,218 | −1,515 |
| `agent/browser` | 3,269 | 4,651 | +1,382 |
| `agent/workflowprofile` | 2,404 | 2,282 | −122 |
| Other `agent` subpackages | 15,169 | 15,169 | 0 |
| `agent` tree in total | 48,575 | 48,320 | −255 |
| Top level of `toolhub` | 4,085 | 4,071 | −14 |
| `toolhub` tree in total | 21,526 | 21,512 | −14 |

The core lost 1,515 lines, `agent/browser` took 1,382 of them, the shared layer shrank, and the tree is 255 lines smaller. The 255 lines are deleted code (duplicate decoders, a dead tool wrapper, dead functions, the 123 alias declarations) net of the glue added (one 8-method interface, three composition hooks).

### Ratchets

| Ratchet | Before | After |
|---|---|---|
| G1 `lines.agent` | 48,575 | 48,320 |
| G1 `lines.agent/.` | 27,733 | 26,218 |
| G1 `lines.agent/browser` | 3,269 | 4,651 (raised by hand in `b58aee39`, `c0a88390`, `89383cbf`, `c175bcf6` for moved code) |
| G1 `lines.agent/workflowprofile` | 2,404 | 2,282 (raised to 2,435 in `c0a88390` for the interface declaration, then lowered) |
| G1 `lines.agent/documents`, `goals`, `mail`, `mcd`, `medicine`, `schedule`, `weather` | 6,825, 2,571, 638, 3,059, 1,362, 252, 462 | unchanged |
| G1 `lines.toolhub` | 21,526 | 21,512 |
| G1 `lines.toolhub/.` | 4,085 | 4,071 |
| G1 `lines.toolhub/browser`, `core`, `documents`, `documents/pptxvisual`, `mcd`, `medicine`, `schedule`, `weather` | 2,849, 311, 9,711, 1,796, 336, 245, 680, 1,513 | unchanged |
| G2 `workflowprofile.single_domain_symbols` | 97 | 89 |
| G3 `core.workflowprofile_aliases` | 128 | 0 |
| G4 `interface.largest_methods` | 16 (`toolhub/documents.Host`) | 16 |
| G4 `interface.over_8_methods` | 12 | 12 |
| G4 `files.over_1000_lines` | 16 | 14 |
| G5 `domain_named_files.agent` | 9 | 7 |
| G5 `domain_named_files.toolhub` | 9 | 8 |
| G6 `shared_layer.domain_imports` | 1 | 0 |

The plan's section 5.3 gave 103, 58 and 13 for G2, G3 and G4. Measured by the ratchet tests on `347a8670` they are 97, 128 (98 `var`/`const` and 30 `type` aliases) and 16; the table uses the measured numbers.

### F6: the login handoff

- Step 1 moved generic code to its core owners and removed an alias. Step 2 moved the sign-in knowledge (challenge assessment, reply intent, page selection, visible evidence, owner messages) and the browser outcome adapters to `agent/browser`; the adapters register through the core's `registerOutcomeRefinement`. Step 3 gave `workflowprofile.LoginHandoffProfile` eight methods (`LoginChallenge`, `LoginReply`, `LoginPagePlan`, `LoginPage`, `LoginTarget`, `LoginVisibleEvidence`, `LoginMessage`, `LoginHandoffReset`); the core keeps the pause and resume lifecycle (block versions, transition lease, run claims, audit order) and asks the Profile for every decision. Step 4 renamed the file to `login_handoff.go` and split the 320-line resume into four functions; the integration run stays bound for the whole resume and the Workbench continuation guard keeps its context.
- Acceptance, F6 commits only: the tree went from 48,575 to 48,550; the top level from 27,733 to 26,443 (−1,290); `agent/browser` grew 1,234 lines against the 1,290 that left the top level; `workflowprofile` grew 31 lines, the interface declaration; the interface has 8 methods; the longest function in either login handoff file is 109 lines; no alias was added; the exception in `domain_imports_browser_test.go` is gone; the audit sequence record is unchanged since `43ac6452`.

### F9: the piles

- **P1.** `BrowserLoginResumeURLUsable` and `BrowserSessionGenerationString` moved to `agent/browser`; the snapshot readers of P4 also left the count. Of the 89 that remain, 74 are used by the core, each listed below with a core file that calls it. The other 15 stay for these reasons:
  - `BrowserSafeResultURL`, `BrowserSafeHandoffURL`, `BrowserSafePersistenceURL`, `NormalizeBrowserEvidenceURL`: modes of the one browser URL canonicalizer whose `NormalizeBrowserURL` the core calls; moving the wrappers would export the canonicalizer and remove no dependency.
  - `IsBrowserInteractionR4`: the body of `BrowserFormActionWorkflow`, which the core calls.
  - `DocumentProvenanceCurrentResource`, `DocumentProvenanceDocumentRecord`, `DocumentProvenanceRecentTool`, `DocumentProvenanceRecentMessage`, `DocumentRangeResourceKind`, `DocumentSearchResourceKind`: members of vocabularies whose other members (`DocumentProvenanceExplicitCurrent`, `DocumentOutlineResourceKind`) the core uses; a vocabulary is not split across packages.
  - `DocumentRouteGrounding`, `DocumentSemanticNormalization`, `OrderedDocumentDecisionRule`: field and result types of `DocumentFormatPolicy`, which the core calls.
  - `NewRegisteredDocumentFormatPolicyRegistry`: reads the registry's unexported fields; moving it needs a new accessor, which adds glue and removes no dependency.
- Used by the core (domain: symbol, a core file that calls it):
  - browser (21): `BlockedAnswerTaskIncomplete` (grounding_files.go), `BrowserActiveStage` (workflow_evidence_projection.go), `BrowserFormActionWorkflow` (workflow_model_projection.go), `BrowserStageAssessGoalPrefix` (workflow_evidence_projection.go), `Capacity` (workflow_capacity.go), `CleanUserFinalAnswer` (final_answer_stream.go), `CloneFacts` (intent_grounding.go), `CurrentBrowserSnapshot` (workflow_model_projection.go), `CurrentBrowserSnapshotRefs` (workflow_model_projection.go), `FirstPresent` (grounding_files.go), `MaxStageCap` (workflow_gather.go), `NormalizeBrowserURL` (intent_grounding.go), `RouteRuntime` (hooks_route_resolution.go), `RoutingFailureReason` (agent.go), `ShouldPreferModelFinal` (grounding_files.go), `ToolPlan` (workflow_runtime.go), `UniqueNonEmpty` (grounding_files.go), `WebsiteURLNeedsInput` (clarification_messages.go), `WebsiteURLQuestionFact` (conversation_workflow.go), `WebsiteURLSourceFact` (agent.go), `WebsiteURLUnavailable` (clarification_messages.go)
  - documents (37): `AnySliceFromAny` (tool_result_adapter.go), `BoundedUTF8Prefix` (tool_result_adapter.go), `CanonicalDocumentKey` (format_policy_dispatch.go), `CompletedToolCallTime` (localmind_task_grounding.go), `CoveragePartial` (workflow_evidence.go), `DocumentContextReference` (clarification_choices.go), `DocumentContextRequest` (hooks_document_context.go), `DocumentContextResolution` (clarification_choices.go), `DocumentFormatPolicy` (workflow_evidence.go), `DocumentFormatPolicyRegistry` (domains_documents.go), `DocumentModelLane` (workflow_runtime.go), `DocumentOperationPolicy` (format_policy_dispatch.go), `DocumentOutlineResourceKind` (workflow_outcome.go), `DocumentPolicyHost` (stage_runtime_document_policy.go), `DocumentProvenanceExplicitCurrent` (mcp_workspace_approval.go), `DocumentReadCoverage` (format_policy_dispatch.go), `DocumentRecordHost` (hooks_document_context.go), `EvidenceProjectionConsumer` (workflow_decision.go), `EvidenceProjectionInput` (hooks_scoped_read.go), `EvidenceSliceMode` (tool_result_adapter.go), `FileReadComplete` (tool_result_adapter.go), `FinalEvidenceHost` (hooks_scoped_read.go), `FinalEvidenceInputs` (hooks_scoped_read.go), `FinalEvidenceProjection` (hooks_scoped_read.go), `FirstNonNil` (tool_result_adapter.go), `FormatProvisionedEvidenceSection` (workflow_evidence.go), `GroundedTargetFactKey` (intent_grounding.go), `MatchesAnyRequirement` (intent_grounding.go), `NormalizedDecisionCandidate` (workflow_decision.go), `PackWholeEvidenceLines` (tool_result_adapter.go), `PendingApprovalAnswer` (grounding_shell.go), `QuoteInline` (grounding_shell.go), `RoutingRuleResolution` (intent_direct_decision.go), `StringListValue` (tool_result_adapter.go), `ToolDefinitionRequiredArgs` (workflow_model_projection.go), `ToolEvidence` (context_snapshot.go), `UsefulStructuredValue` (context_snapshot.go)
  - goals (4): `ExecutionModelLane` (conversation_workflow.go), `ReplyFinish` (reply_runtime.go), `ReplyRuntime` (reply_runtime.go), `SemanticRoutingContent` (agent.go)
  - mail (2): `AdmissionHost` (admission_host.go), `PageCursorRefKind` (workflow_iteration.go)
  - mcd (1): `StageTools` (stage_runtime.go)
  - medicine (6): `ClientTimezone` (workflow_step_loop.go), `CompactToolArgsFingerprint` (approval.go), `CurrentDateForTimezone` (intent_grounding.go), `FailureFinalizationFailed` (clarification_messages.go), `FailureToolOutsideActiveScope` (clarification_messages.go), `RoutingRuleBoundary` (intent_direct_decision.go)
  - schedule (1): `ScheduleAction` (agent.go)
  - weather (2): `ContainsEnglishSemanticTerm` (intent_router.go), `GroundedTarget` (domains_browser.go)
- **P2.** 123 aliases were left after F6; all are gone. Callers, tests included, use the real names; the gateway uses `workflowprofile.ScheduleAction` instead of `agent.ScheduleAction`. The domain packages still declare their own local aliases (for example `agent/browser/helpers.go`); G3 does not count them.
- **P3.** Reviewed, no code change. `DocumentPolicyHost` (8 methods) is the parameter type of `DocumentFormatPolicy.DecisionEvidence`, and `DocumentRecordHost` the parameter type of the core's `documentContext` extension point; the core cannot name a domain type there, so both stay in `workflowprofile` under the domain they serve. `hooks_document_context.go`, `hooks_document_evidence.go` and `stage_runtime_document_policy.go` are the core side of those extension points and of the Runtime's implementation of the two hosts.
- **P4.** `workflowprofile/browser_payload.go` is gone. Its readers live in `agent/browser/snapshot_payload.go`; the core's tool result evidence reaches `BrowserSnapshotPayload` and `BrowserInteractionSnapshotProjection` through hooks set in `domains_browser.go`.
- **P5.** `medicine_repository.go` held a generic `core.Host` helper; it is folded into `domains.go`. The other eight stay, for these reasons: `mcd_purchase.go`, `reminders.go` and `documents_api.go` are `*ToolHub` methods that implement domain `Host` interfaces or the hub's public entry points, and Go methods live in their type's package; `managed_browser.go` is the hub's per-execution window registry, built by `execution_scope.go` and held on the `ToolHub` struct; the four `email_*.go` files are the email tools, registered through the hub's own registry helpers (`workflowRegistration`, `argsSessionContext`) instead of `core.Tool`. Moving them needs a `toolhub/mail` domain with its own `Host` over the three email provider interfaces, a move of its own that is not part of this pass.
- **P6.** Not done. `agent/browser/workflow_r2.go` (1,065 lines) was touched only to delete dead code.

### Behavior

No behavior change is intended, and the audit sequence record confirms it for the login handoff. One difference cannot be seen: the block's `ResumeTool` is now always `browser.snapshot`; before, it fell back to `browser.read` when the paused run or its Workflow had disappeared. The field is stored and audited but no resume step reads it.

## Leftovers

- **Follow-up pass leftovers.** The core still holds the browser tool result evidence cascade (`browser_format.go`, the browser branches of `tool_result_adapter.go`), which reaches `agent/browser` through three composition hooks; an ordered evidence extension point would replace them. The email tools of `toolhub` (P5), the files over 1000 lines in domain packages (P6), the 74 core-used symbols of `workflowprofile` that one domain also uses, and the domain packages' local aliases are open.
- **Profiles out of scope** (AI chat, LocalMind, coding agent, conversation answer, internet search) stay at the top level of `agent`.
- **Verification on devices** (L6, L7, L8): LocalMind over the link layer on work2, the watch and the LAN path of each client, and the manual checklist against a deployed build containing this pass.
- **Passive notification inbox** has no writer since the Bridge was deleted; restoring it needs a new link operation for the `service` class and a LocalMind change, or the inbox is retired. This needs the owner's decision.
- **GitHub cache purge** (step 7 of the plan's section 8) needs a request to GitHub support.
- **Frontend types** are still hand-written; the reconciliation test covers 27 of them.
