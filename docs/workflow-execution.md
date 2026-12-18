# Workflow Execution Runtime

> Language: English | [简体中文](../zh-cn/docs/workflow-execution.md)

This is the contributor guide to the workflow-native execution runtime in
`services/gateway/internal/agent`. It documents the execution path every
matched request takes, the single model/tool step primitive, its budgets and
protocol, resume semantics, and the extension points for new workflow code.
The legacy generic ReAct loop has been fully removed: workflows are the only
way tools execute, and there is no fallback executor behind them.

Related documents: [Architecture](architecture.md) for the system boundary,
[Workflow capability matrix](workflow-capabilities.md) for what is registered
today, [Development](development.md) for the step-by-step extension workflow,
[Intent routing](intent-routing.md) for how a request selects a leaf, and the
active [Workflow evidence ownership and reuse](workflow-evidence-ownership.md)
migration contract for moving deterministic facts and locators into Runtime
while reusing one acquisition event across consumers without merging
independent events.

## Execution Pipeline

Every inbound message follows one pipeline (`agent.go` `handleMessage`):

1. **Normalize** — the message plane produces a channel-neutral envelope and
   resource projection.
2. **Guard + route** — the safety guard can terminate the run; intent routing
   returns exactly one `RouteDecision`. `clarify` / `blocked` / `unmatched`
   are terminal: they produce a result without ever executing tools.
   A Web request with no owner text and only image/audio/file parts takes the
   typed media-content route to the registered `conversation.answer#publish`
   candidate without synthesizing text or invoking semantic routing models.
   The dedicated schedule-resource endpoint supplies a typed create action from
   a hidden schedule context and selects the registered
   `schedule.manage#create` candidate directly; it still passes the guard and
   Catalog validation before Workflow dispatch.
3. **Dispatch** — `dispatchMatchedWorkflow` (`workflow_dispatcher.go`)
   resolves the matched leaf to one versioned workflow profile, freezes the
   plan (nodes, transitions, argument bindings, completion evidence, plan
   digest), persists it on the run, and materializes the tools for the first
   active scope. The normalized request `MessageContent` is persisted with the
   run so no-tool publication can govern its media and preserve media-part
   order while removing command text.
4. **Stage loop** — `runWorkflowStream` (`workflow_runtime.go`) drives
   bounded stages until the workflow succeeds, blocks, or waits on an
   approval or a browser login handoff. Each stage executes one of four
   node invocation shapes:
   - a **no-tool model answer** node (`conversation_workflow.go`),
   - a **no-tool message completion** node that governs and freezes the
     normalized multipart request without calling a model,
   - a **direct tool invocation** node (`runWorkflowDirectToolOnce`) that
     calls the single bound tool without a model step, or
   - a **model step** through `runWorkflowModelStep`, the shared step loop.
5. **Assess + transition** — every workflow tool call is adapted into a typed
   `ToolOutcome`, assessed by the profile, and applied to the persisted node
   state; profile decisions and transition instructions feed the next stage's
   observations. Tool materialization is recomputed per scope revision.
6. **Finalize** — a succeeded workflow either projects its typed outcome
   through the grounded result adapter, preserves governed multipart request
   content for message completion, or synthesizes a final answer with the model
   (`synthesizeWorkflowFinalAnswer`), depending on the frozen profile contract.

### Streaming Ownership

After `message.stream.started` is flushed, the accepted Workflow runs on the
Gateway lifecycle context rather than the HTTP request context. A browser
refresh, navigation, or broken SSE connection stops event delivery only; the
Workflow continues to its persisted result, approval, or model timeout, and
WebChat recovers that state through its normal polling. The model router's
`http_timeout_seconds` remains the upper bound for each Fast or Deep request.

Gateway shutdown cancels the lifecycle context and waits for detached stream
work to exit. A true lifecycle cancellation stops the Workflow once and records
the run as `cancelled`; a model timeout or other execution error records
`failed`. Neither state may be projected as `completed`, and a running Workflow
is complete only after its persisted status is `succeeded`.

A detached execution never runs on the bare lifecycle context: the gateway
wraps it with a hard deadline derived from `workflow_run_max_duration_seconds`
plus the model HTTP timeout and a fixed grace (`detachedExecutionContext`).
The run budget below is the graceful stop; this deadline only backstops a
request that is still in flight when the budget trips.

## The Workflow Step Loop

`workflow_step_loop.go` holds the only model/tool execution primitive:

- `runWorkflowModelStep` is the single entry point. It honors the profile's
  stage-context lane, defaults to Deep only when no lane is supplied, and calls
  `runWorkflowStepLoop`. Its fixed stage context names the unresolved
  `semantic_variables`; tool stages derive them from the final model-visible
  schema, while no-tool answer and finalization calls name their bounded
  output directly.
- A stage may offer one typed outcome besides its actions
  (`StageContext.UnsupportedReasonCode`): `{"type":"final","status":"unsupported"}`,
  a strict extra grammar variant that replaces the free final in the output
  contract. It ends the stage, and Runtime blocks the active node with that
  reason code and the generic blocked-workflow reply. `document.edit` uses it
  with `no_registered_editor_matches` when no visible editor implements the
  request. Stage rules (`StageContext.Rules`) render once as a fixed
  `Workflow stage rules` system section.
- One `ContextBuilder` admission pass owns ordered system and user sections.
  Sections are fixed or degradable through named, structurally valid variants.
  The owner question and newest two current-run observations are fixed;
  current-run observations appear exactly once in causal order, and the fixed
  step output contract remains the exact user-prompt tail.
- Prompt admission receives the typed operation budget from the selected
  capacity profile. Router's conservative counter handles requests that plainly
  fit and the selected model tokenizer counts boundary cases. ContextBuilder
  degrades lower-value session context, provisioned evidence, schemas, and
  older observations only through registered variants. Every successful model
  call is at or below the effective input threshold; fixed-section overflow returns
  `workflow_prompt_fixed_sections_oversized` before a model call. Decisions are
  audited as `workflow_step.prompt_compressed` without recording dropped text.
  The threshold is always physical `context_tokens` minus the operation's
  profile-owned output-class budget. Model Router repeats the complete rendered
  request check immediately before provider dispatch.

### Tool Results And Evidence

Every tool result is archived in full, while its model-visible observation uses
the same envelope regardless of tool name: a quarter of the stage evidence
share of the smaller workflow lane (`Config.ObservationSummaryBytes`, about
57 KB on a 262k-token profile). A positive `observation_summary_max_bytes` is an
operator ceiling; the default 0 derives it. A truncated envelope retains its
artifact URI and directs the model to `observation.read`, which reads a bounded
UTF-8-safe window from an artifact owned by the current session, capped per
call at the larger of 32,768 bytes and the envelope size. A model node
declares this helper through frozen
`CapabilityScope.SupportRequirements`; normal exposure and exact directory
selection persist its entry beside the primary business entries. Old persisted
plans without that requirement do not gain it on resume. Direct nodes project
only primary entries, while model nodes project primary plus selected support
entries.

At most two executed support reads are allowed per stage by default. Completed
and failed ToolHub executions consume this quota and observation bytes, but do
not consume the run-wide business tool-call or repeated-call budgets. After the
quota, the helper disappears from the next model projection. One attempted
over-limit call yields a typed protocol observation; a repeated violation
blocks with `observation_read_limit_exceeded`. Runtime assesses support outcomes
without invoking the profile's business `Assess` or advancing its node.
Document and browser tool-message summaries and structured fields are consumer
projections: governed paths, source byte metadata, page/snapshot identity, URLs,
generations, and digests stay in archived Runtime state instead of being copied
into the model message. Persisted legacy envelopes are reprojected at the model
context boundary; an unparseable legacy document/browser summary degrades to its
tool and status instead of replaying unbounded locator text.

Profiles declare required or optional evidence sources in their stage context.
Before the model call, Runtime resolves each source against completed nodes or
current workflow resources, reads the archived output, and inserts a bounded
`PROVISIONED_EVIDENCE` section after the output contract and before the
current-run observations. Document slices keep
whole paragraphs or rows; browser structured slices keep complete opaque control
refs. Runtime-owned document hashes and paths and browser snapshot metadata are
removed, while coverage, omission counts, candidate-local content/structure,
and eligible operation descriptions remain.
Missing required evidence blocks before the model call. `ContextBuilder` admits
the combined prompt by compacting session/tool context, then reducing
provisioned slices, then compacting older current-run observations; the newest
two observations, the output contract and the closing step number are
preserved.

### Step Protocol

Each step sends a user prompt headed `WORKFLOW_STEP_REQUEST` and requires the
model to return exactly one JSON object:

```json
{"type":"action","tool":"tool.name","arguments":{},"reason":"short reason"}
{"type":"final","answer":"answer for the user"}
```

The user prompt is prefix-stable within a stage: the goal, the execution
instruction, the visible tool names, the output contract and provisioned
evidence come first; the observations follow append-only in the order they
happened; `step=N` closes the prompt. The temporal context in the system prompt
is fixed when the stage starts. A step therefore prefills only its new
observation from the serving prefix cache, unless ContextBuilder had to
degrade a section.

For a Profile whose finalization is model-generated
(`workflowFinalizationModel`), `final` carries no `answer`: the step schema
allows only `{"type":"final"}`, meaning the stage is complete or blocked, and
the user-visible answer is always written afterwards by the plain-text
`synthesizeWorkflowFinalAnswer`, streamed to the client. Profiles that finalize
through a typed result adapter keep `answer`.

`parseWorkflowStepOutput` (`workflow_step_output.go`, `action_parser.go`)
validates the envelope and rejects tools that are not model-visible
(`tool_not_visible`). A parse failure is recoverable: the loop appends a
`workflow_step.parse_error` observation, audits `workflow_step.parse_failed`,
and lets the model correct itself; the bad action is never executed.

Inside a workflow scope the loop returns to the workflow runtime after every
tool call so the outcome can be assessed before another tool may run under the
same scope revision. A stage that requires tool evidence
(`workflowStageContext.RequiresToolEvidence`) and still has a required tool
visible is decoded without the `final` variant: the step grammar offers only
actions, so the model cannot return the final Runtime would refuse. For a
provider that does not enforce the grammar, a `final` is still rejected with a
`workflow_protocol_violation` observation (audited as
`workflow.required_tool_not_called`); after two rejected attempts the node is
blocked with reason `required_tool_not_called`. Waiting approvals and tool
failures reach the owner through Runtime's blocked answer, not a model final.

### Budgets And Stop Conditions

Budgets exist at two scopes. A **stage budget** (`newWorkflowStageBudget`)
starts fresh on every step-loop entry and bounds the model retry loop inside
one scope revision. A **run budget** (`newWorkflowRunBudget`) is created once
per run by `runWorkflowWithSeedAndStream` and threaded through every stage —
model steps and direct tool invocations alike — so its counters survive the
one-tool-call-per-stage boundary. On resume after an approval, seed calls are
replayed into a fresh run budget while the run wall clock restarts (owner
decision time is not charged).

Stage budgets stop the step loop (audited as `workflow_step.budget_stopped`):

| Config key (`runtime` section) | Default | Stops the stage when |
|---|---|---|
| `workflow_stage_max_duration_seconds` | 180 | the stage's wall-clock time is exhausted |
| `workflow_stage_max_no_progress_actions` | 3 | consecutive actions produce no new evidence |
| `workflow_stage_max_observation_reads` | 2 | executed `observation.read` support calls reach the stage quota |

Evidence provisioned to one stage or decision is bounded by 30% of that lane's
`workflow_structured` input window, and document-read evidence sent to
finalization by 60% of its `answer` input window, both converted at three
bytes per token (for example 25,803 and 51,609 bytes on the 32K dual-light
Fast lane, 228,555 and 457,113 bytes on the hosted 256K Fast lane).
Finalization and operation decisions confirm the rendered prompt with the
lane tokenizer and re-render smaller evidence before dispatch; see
[Large document context](large-document-context-design.md).
`workflow_stage_evidence_max_bytes` (default 0) is an optional operator
ceiling that can only lower those budgets. A required source that is missing,
empty, or cannot fit blocks the stage fail closed. Browser requirements keep
their own 8,000-byte component cap. The
`SPARKCLAW_WORKFLOW_STAGE_EVIDENCE_MAX_BYTES` environment variable overrides
the ceiling.

Run budgets stop the whole run, checked both inside the step loop and before
each stage (the latter audited as `workflow_run.budget_stopped`):

| Config key (`runtime` section) | Default | Stops the run when |
|---|---|---|
| `workflow_run_max_duration_seconds` | 1800 | the run's wall-clock time is exhausted |
| `workflow_run_max_tool_calls` | 32 | executed business tool calls across all stages reach the cap |
| `workflow_run_observation_compaction_bytes` | 0 (15% of the workflow input window) | older eligible observations begin rolling compaction |
| `workflow_run_max_observation_bytes` | 0 (30% of the workflow input window) | current model-visible observations reach the hard stop before compaction |
| `workflow_run_max_repeated_tool_calls` | 3 | one tool repeats with an identical fingerprint in consecutive executed calls, across stage boundaries |

`SPARKCLAW_WORKFLOW_RUN_OBSERVATION_COMPACTION_BYTES` and
`SPARKCLAW_WORKFLOW_RUN_MAX_OBSERVATION_BYTES` set ceilings on the two
observation boundaries; 0 keeps the shares of the smaller workflow lane's input
window (`Config.RunObservationBudget`, about 118 KB / 236 KB at 262k tokens,
3 bytes per token). Runtime checks the hard maximum first and stops without
another compaction attempt. Below that maximum, reaching the compaction
threshold compacts eligible older entries while preserving the newest two and
causal order. When a ceiling leaves the threshold at or above the maximum, the
threshold becomes half the maximum; configuring both positive values requires
`compaction < maximum`. Compaction state is a typed executor field rather
than a marker inferred from untrusted observation text. Budgets are read only
from the `workflow_stage_max_*` / `workflow_run_max_*` names; the old
`workflow_step_max_*` and `react_max_*` keys are no longer read.

### Repeated Nodes

A node may declare `Repeat` (`app.NodeRepeat`) to run the same capability once
per item of a frozen list. It is a Profile declaration, not a new execution
primitive: each item runs through the node's normal stages, step loop, Policy
and assessment.

- **Item sources.** `route_target_refs` takes `RouteSlots.TargetRefs`, filled
  only by deterministic grounding (weather places kept verbatim from the
  request, document paths resolved and preflighted one by one). Per-target
  facts use `target.<i>.<key>`. `result_cursor` starts with one item and
  appends the next page only from a persisted `page_cursor` outcome ref; the
  model never sees or copies the cursor. Items are frozen when the node
  activates (`freezeWorkflowNodeIteration`), capped by `MaxItems` (at most 32).
- **Binding.** The current item is the only bound value for the binding whose
  argument is `Repeat.Argument`, and that argument is hidden from the model.
  Cursor pages after the first run as direct stages with the first page's
  fixed arguments plus the cursor.
- **Coverage.** `WorkflowNodeState.Iteration` persists each item's status
  (pending / succeeded / failed), attempts, tool call ids, refs and facts.
  When an item reaches a terminal assessment, Runtime records it and resets
  the node for the next item (initial stage, per-item scope through
  `ScopeQualifiers`, `ScopeRevision` advanced so stale stage state cannot
  leak, attempts cleared). A failed item is retried up to `MaxItemRetries`
  (at most 2). The node completes only when every item is terminal: it
  succeeds when at least one item succeeded and is blocked when all failed.
  Its outcome refs are the union of item refs plus an `iteration_coverage`
  ref. Resume after approval or interruption continues from the persisted
  coverage, so completed items are not replayed.
- **Aggregation.** `Aggregates` sum or count an attribute of item outcome refs
  (for example `messages_matched` over `page_metrics.count`). Runtime appends
  the coverage and aggregates as `runtime_coverage` evidence to final
  synthesis, so counts come from Runtime, not from the model. Failed items are
  listed to the user as "以下项目没有完成：…" next to the results that did
  complete.
- **Whole-list approval.** For a mutating iteration the first item's approval
  summary lists every frozen item. The approval id, tool and items digest are
  recorded; later items skip a new approval only while the approval is
  granted, the tool matches and the digest is unchanged (audited as
  `workflow.iteration_approval_reused`). Policy still decides every call, and
  a decision that is not allowed still blocks. A changed item list changes the
  digest and needs a new approval.
- **Budgets.** `WorkflowPlan.Budget` overrides the run's tool-call cap and
  wall clock and the stage-count cap per Profile. Without it a plan with a
  repeated node gets a stage cap of stages per item × items × (1 + retries),
  at most 128 (otherwise 32). The repeated-call circuit breaker is unchanged:
  item calls differ in their bound argument.

Wired today: weather (`weather.forecast` revision 4, up to five places),
document read (`document.read` revision 12, up to eight files, read only) and
mail listing (`email.query`, `email.list` pages of 20 up to ten pages).

### Scope Enforcement

Model output cannot widen a workflow's boundary:

- `materializedWorkflowCapability` maps the selected tool to a capability that
  was materialized for the active node/scope revision or fails the step.
- Primary `Requirements` and generic `SupportRequirements` use the same
  exposure, Policy, exact directory-entry, qualifier, and active-scope checks;
  no tool name creates an authorization exception.
- `validateWorkflowToolPlan` (`workflow_runtime.go`) re-validates every plan
  against the persisted plan digest, active node state, stage capability
  rules, qualifier bindings, and frozen argument bindings before execution.
- `materializeWorkflowBoundArguments` / `bindWorkflowToolArguments` overwrite
  argument values from persisted intent/route/outcome state, so a later stage
  cannot substitute its own query, URL, path, or element ref.
- `workflowModelToolProjection` removes Runtime-owned qualifiers, frozen
  `ArgumentBinding` values, and format-policy proof arguments from the schema
  shown to the model. Runtime restores them before validating against the
  unchanged registered ToolHub schema.

## Run States, Model Calls, And Audit Events

Run states: `received` → `routing` → `executing` → `workflow_step` (set per
model step) and terminal/waiting states `completed`, `blocked`,
`failed`, `cancelled`, `clarification_required`, `approval_pending`,
`browser_login_blocked`.

Model calls made by the step loop use operation `workflow_step_<n>`; resume
gating (`hasWorkflowStepModelCall`) also recognizes the pre-rename
`react_step_<n>` operations from persisted data.

Key audit event types emitted by the executor:

| Type | Meaning |
|---|---|
| `workflow.dispatched` / `gateway.dispatch` | Matched leaf bound to its frozen workflow contract |
| `workflow_step.output` | Parsed one step envelope (action or final) |
| `workflow_step.parse_failed` | Recoverable step-protocol parse failure |
| `workflow_step.prompt_compressed` | Compact system prompt substituted before a model call |
| `workflow_step.evidence_provisioned` | Persisted evidence was resolved and sliced for the active stage |
| `workflow_step.evidence_blocked` | Required stage evidence could not be resolved or admitted |
| `workflow_step.observations_compacted` | Older run observations were compacted before budget enforcement |
| `workflow_step.observation_read_limited` / `workflow_step.support_assessed` | Support-read quota enforcement and Runtime-owned assessment |
| `workflow_step.budget_stopped` | A stage or run budget stopped the step loop |
| `workflow_run.budget_stopped` | The run budget stopped the stage loop before a stage |
| `workflow.required_tool_not_called` | Rejected a final answer that skipped required tool evidence |
| `workflow.transitioned` | A tool outcome was assessed and applied to node state |
| `workflow.direct_tool_invoked` | A direct-invocation node ran its single bound tool |
| `workflow.model_answer_completed` | A no-tool model-answer workflow completed |
| `workflow.message_content_governed` | Source-session multipart request parts were validated and bound to governed artifacts |
| `workflow.message_completed` | A no-tool ordinary multipart message workflow completed |
| `workflow.blocked` / `workflow.protocol_blocked` | Setup or protocol failure blocked the workflow |
| `workflow.execution_cancelled` | Gateway shutdown cancelled an active Workflow |
| `workflow.finalization_failed` | Completed evidence could not be rendered into a final answer |
| `workflow.legacy_resume_retired` / `workflow.legacy_login_resume_retired` | A pre-workflow persisted run was closed instead of resumed |

## Public Failure Projection

Execution failures carry a typed internal `FailureCode` separately from their
diagnostic. Raw model output, schema payloads, provider errors, artifact bodies,
host paths, and wrapped errors stay in audit/model-call records. Before creating
`run.Summary`, an assistant message, or `WorkflowResult`, Runtime replaces the
failure with a stable owner-safe message and exposes the typed code through
`WorkflowResult.Error.Code`.

The explicit protocol codes include `required_evidence_unavailable`,
`tool_outside_active_scope`, `semantic_preflight_failed`,
`semantic_output_invalid`, `workflow_prompt_fixed_sections_oversized`, and
`observation_read_limit_exceeded`. New failure paths must add a typed code and
safe projection rather than assigning `err.Error()` to `FinalAnswer`.

## Browser Execution

`browser.automation` registers revision 4 and `browser.interaction` revision 5.
Both freeze the support-capability contract; a persisted plan of an earlier
revision is rejected as an unregistered contract rather than reinterpreted
under current code. The shared plan owns acquisition, evidence,
interaction, and presentation:

- Runtime directly invokes passive environment preflight, tab discovery,
  focus/open/navigation, settle, snapshot, and visible presentation stages.
- Hidden acquisition always settles and snapshots before semantic validation.
  Every navigation or click invalidates prior refs and requires another settle
  plus generation-scoped snapshot.
- Interaction runs one model `act` step per fresh snapshot. The step picks one
  click, type, select, `browser.request_user`, or `browser.finish`; Runtime
  checks snapshot lineage after every action, and `browser.finish` cites the
  latest snapshot. There is no separate transition or goal-assessment tool.
- Presentation is a required Workflow stage, not a completion callback. It
  focuses the exact result page (`browser.focus`; it never opens the result URL
  again), settles, snapshots, and validates that the visible page is the same
  page. The persisted result record
  binds hidden and visible evidence; the run cannot succeed without the visible
  evidence and leaves that page open.

Failure boundaries are explicit: passive preflight, acquisition, settle,
snapshot identity/generation, route validation, action checks, profile
transfer, and presentation can each block independently.
Retries remain bounded by plan transitions and are idempotent against persisted
state.

## Resume Semantics

`ResumeRunAfterApproval` (`agent.go`) handles a run whose approval was
resolved:

- **External send approvals** resume through the dedicated send path.
- **Workflow runs** resume with `resumeMatchedWorkflowAfterApproval`
  (`workflow_dispatcher.go`): approved seed calls are re-assessed into the
  persisted plan, then the stage loop continues inside the same frozen scope.
- **Pre-workflow persisted runs**: if the approved action was terminal, the
  run completes with a grounded summary; otherwise the run is closed with the
  retired-runtime message and audited as `workflow.legacy_resume_retired`.
  The same applies to browser login resume for runs without a workflow plan
  (`workflow.legacy_login_resume_retired`). There is no path that re-enters a
  generic loop.

Browser handoffs are persisted revision-2 state machines. Every browser
Workflow (`browser.automation`, `browser.page_read`, `browser.interaction`)
asks through the approval box: while `waiting_owner`, a chat message is an
ordinary message and performs no browser work; 取消 cancels and leaves the
visible page open; only 已完成 claims the transition lease and enters
`validating_visible`. A handoff persisted before it had a box gets one the
next time the owner writes in that session.

Runtime then lists visible tabs, selects and settles the handoff page, captures a
fresh visible snapshot, and independently validates route, authentication, and
the frozen task page. A mismatch returns to `waiting_owner` with an explicit
owner-facing explanation. Success transfers the exclusive managed profile to
hidden Chromium, reacquires and settles the selected page, and captures a fresh
hidden snapshot before `resuming_workflow`. Pre-login refs are discarded while
the click budget remains unchanged; loss of profile continuity returns to
`waiting_owner`.

The waiting handoff carries a reason (`login`, `captcha`, `sensitive_field`,
`irreversible_action`, `owner_decision`, `owner_takeover`) and gets one
pending `notify.ask_approval` approval with `input_context.kind =
browser_handoff`; clients label its buttons 已完成 / 取消. Approving is the
typed completion signal: the run enters `validating_visible` as above.
Rejecting cancels the run and leaves the page open. A non-login handoff skips
the authentication check and accepts the owner's page on the run's route; the
owner's step is recorded on the run so later steps do not repeat it. On
SparkX, approving returns the owner's page to the agent (`reclaimTask`) before
the decision is sent.

The owner can also take a page while any browser Workflow drives it. SparkX's browser pane
shows a control swap button on task pages: 接管 (take over) while the run holds
the page, 交还 (hand back) while the owner holds it and the run waits. While the
run holds the page, input the page refuses makes the button pulse. Taking over
refuses the task's new commands at once, lets a command already in flight
finish, then hands the pages to the owner as they are. The run's next browser
command is refused with `browser_owner_control` before it reaches the page;
Runtime turns that into a `needs_owner` result with reason `owner_takeover`,
which only the browser host reports and the model never chooses. The run then
waits in the same approval box as any other handoff. 交还 is that box's 已完成:
the pages go back to the run, which continues the original request on a fresh
snapshot of the page as the owner left it; a page off the run's route is
refused as for any handoff. The backend browser has the same swap in its
toolbar (see [Browser Runtime](browser-runtime.md#control-swap)); its 交还 is
seen by Gateway, which decides the approval as 已完成.

Every transition is compare-and-swap persisted with a transition owner and
bounded lease. A second Runtime cannot duplicate an active transition, and a
new Runtime can claim an expired transition after restart. The same contract is
implemented by memory, file, and PostgreSQL stores.

### Owner Forms

When only the owner can settle what stopped a run, the run asks in a
`notify.ask_approval` input form and the answer continues the same run. The
options are frozen with the approval, a submitted value must be one of them, and
rejecting ends the run with nothing executed. A form replaces the action's own
approval only when its question already is that decision: the form names the
tool it authorizes and the field whose answer is the target
(`workflowprofile.FormAuthorization`), and a later call of that tool in the same
run and Workflow that acts on the chosen value runs without asking again
(`workflow.form_approval_reused` audit event). The question says what happens,
for example "Which reminder should be cancelled?" with "Cancel this reminder".
Picking which reminder to cancel (`schedule.manage`) and which box record to
delete (`medicine.box_edit`) work this way; every other action keeps its own
approval.

| Workflow | Question |
|---|---|
| `schedule.manage` r5 | Which of several pending tasks to change or cancel |
| `medicine.box_edit` r2 | Which box record is meant when the name is not in the box or is unclear; what is actually left when a deduction exceeds the stock |
| `dining.mcd_order` r2 | A new pickup time when the chosen one has passed; a quantity within the item's maximum; whether to go on without a note no official option covers; whether to raise the owner's own amount limit to the quote |
| Goals from the main chat | Which goal is meant |

`MessageSourceContext.ShowsInputForms` decides who gets a form: the desktop,
WebChat, and phones. Link runs from a watch set `no_input_forms`, because a
watch can only approve or reject; watches, third-party channels, timers, and
text-only executions keep the text reply. A profile asks through
`workflowprofile.OwnerFormProfile`, whose stage has the `workflow.input` scope;
a run without a Workflow plan queues the form with `QueueOwnerForm` and resumes
through its own hook (`resumeGoalChoice`).

### Screenshot Fallback (r5)

The accessibility snapshot stays the main path. The fallback is on by
default: the Fast lane profile's `vision_point_space` (`kind` `normalized`
with a `scale`, or `image_pixels`) only states how the model answers points,
and a profile that omits it answers in `image_pixels`; only `{"kind":"none"}`
turns the fallback off. With it, r5 loop snapshots carry control boxes (`boxes=true`, viewport
CSS pixels, frame boxes offset by their frame) and the Controller lists the
visible page areas the accessibility tree cannot describe (canvas, standalone
SVG, embed/object, `role=application`). The trigger is structural: a snapshot
with such an area, or with a widget (button, link, tab, image, ...) without an
accessible name, leads to the `act_visual` step, which adds
`browser.visual_locate{snapshot_id, target}` to `act`. Every other snapshot
leads to the plain `act` step with its tools, prompt and cost unchanged; no
step takes a screenshot unless the model calls the lookup. The tool takes a viewport screenshot in CSS scale with the page's
viewport metrics (size, device pixel ratio, scroll), and a full-page screenshot
when the target is not in view and the page is at most 6 viewports tall. One
strict-schema Fast call (`browser.visual_point`, vision) answers
`{visible, label, x, y}` in the profile's point space; Runtime converts the
point to document CSS pixels. A lookup the model fails (for example a model
that cannot read images) completes as not found with `model_error`. The target and the label pass the irreversible
and sensitive guards before any click (a match is a `needs_owner` handoff),
and the label, the text read at the point, must match the target (one
contains the other once case, punctuation and control-kind words are dropped;
a control without text is accepted).
The point is hit-tested against the smallest clickable control box that holds
it, skipping containers and controls larger than a quarter of the viewport. A
hit runs `click_located_control` (`browser.click` on the ref with every ref
check); a point on no control runs `click_located_point`: Controller
`page.click_point` checks the snapshot, generations, URL and viewport, refuses
frames, disabled elements and points outside the page, scrolls the point into
view and dispatches synthetic pointer, mouse and click events. A target that is
not found, or a point showing other text, leads to one `act_after_locate` step
that names it and may only call `browser.finish` or `browser.request_user`, so
nothing else is clicked in its place. Each snapshot allows one locate, and point clicks count against the
action cap.

### Clicks and Presentation (r5)

Every click is mouse input first. `browser.click` on a ref (an ordinary step
or `click_located_control`) resolves the element and takes the point from its
own box: the center of its visible part, scrolled into view when the center is
outside the viewport. A hit test there (`elementFromPoint`, descending into
open shadow roots) must land on the element or inside it; then synthetic
pointer, mouse and click events are dispatched at that point and focus moves
to the nearest focusable element. When something else covers the point or no
part of the box is in view, the element's own `click()` runs instead. The
Controller reports which happened (`click.method` `pointer` or `element`;
Gateway records `click_method`), and an element that cannot be clicked
(detached, disabled, hidden) is reported as not applied. All of these events
are synthetic (`isTrusted` is false).

`browser.finish` hands the page back as it is. Presentation focuses the page
the finishing step was decided on (`browser.focus`, which neither navigates nor
reloads; on a Browser Bridge host it brings the tab to the front), settles it,
takes the visible snapshot and ends the run there. It never opens the result
URL again, so client-side state (a selected tab, an expanded panel, a filled
form) stays, and it does not judge the page a second time: a page that changed
by itself since the finishing snapshot is still the owner's result. A visible
snapshot of a different page blocks the run (`browser_presentation_target_changed`).
The run then ends and its browser lease is released, so the owner has the page.
When the request asks for information, `browser.finish` also carries `answer`
and `evidence_refs`: the answer read off the latest snapshot and the refs of
the controls whose text shows it. The tool keeps the answer only when every
cited ref is a control of that snapshot and at least one of them shows text
(`answer_status` `grounded`, otherwise `ungrounded` and not shown); the reply
puts a grounded answer under "页面上的答案" / "Answer on the page" before the
action list.

## Extension Points

Follow the extension workflow in [Development](development.md); the code
anchors are:

- **Capability leaf and routing** — `internal/capability` catalog plus the
  semantic graph compiled from the profile registry.
- **Workflow profile** — implement the profile and register it in
  `defaultWorkflowProfileRegistry` (`workflow_profiles.go`,
  `workflow_registry.go`). A profile owns its plan shape (nodes, stages,
  transitions, `MaxAttempts`/`MaxActivations` bounds feeding
  `workflowStageLimit`), its `Assess`/`TransitionInstruction`/`StageContext`
  functions, decisions, and its finalization mode
  (`workflowFinalizationModel` vs. grounded projection).
- **Node invocation modes** — default model step; set
  `InvocationMode: app.WorkflowInvocationDirectOnce` for a no-model single
  tool call; no-tool conversation profiles use either model-answer or message
  completion according to their frozen completion rule.
- **Tools** — register in `internal/toolhub/registry.go` (the consistency
  test forbids per-name switch registration). Declare capabilities with
  qualifiers so materialization and stage rules can bind them; add an
  outcome adapter (`workflow_outcome.go`, `tool_result_adapter.go`) when the
  workflow needs typed signals from the tool result.
- **Argument bindings** — bind tool arguments to intent targets, route slots,
  route facts, or prior outcome refs so values are materialized from
  persisted state instead of trusted from model output.
- **Semantic variables** — keep only unresolved target judgment, eligible-tool
  selection, or content arguments in the model schema. Do not expose a Runtime
  fact merely so the model can copy it back.
- **Evidence requirements** — declare persisted source nodes or current
  workflow resource kinds in `StageContext`; choose `head` or `structured`
  slicing and keep required sources fail closed.
- **Budgets** — tune the `workflow_stage_max_*` / `workflow_run_max_*` keys
  per deployment in the `runtime` config section; do not add per-workflow
  bypasses.

When changing prompt assembly, keep the invariants covered by
`agent_test.go`: observations appear once in the user prompt, the step output
contract is the user-prompt tail, and the system prompt sections keep a
stable order for cache-friendly prefixes.

## Legacy Migration Notes

The 2026-07 migration renamed the execution surface and removed the generic
loop. Old identifiers appear only in persisted data compatibility shims:

| Old | New |
|---|---|
| `react.go` / `react_output.go` | `workflow_step_loop.go` / `workflow_step_output.go` |
| `runReActLoop` / `runReActLoopWithSeed` | removed (`runWorkflowModelStep` is the only entry) |
| `REACT_OUTPUT_REQUEST` prompt marker | `WORKFLOW_STEP_REQUEST` |
| `react.parse_error` observation marker | `workflow_step.parse_error` |
| `react.*` audit events | `workflow_step.*` |
| run states `reacting` / `react_step` | `executing` / `workflow_step` |
| model call operation `react_step_<n>` | `workflow_step_<n>` (old prefix still recognized on resume) |
| config `react_max_*` and `workflow_step_max_*`, `SPARKCLAW_REACT_MAX_OBSERVATION_BYTES` / `SPARKCLAW_WORKFLOW_STEP_MAX_OBSERVATION_BYTES` | `workflow_stage_max_*` / `workflow_run_max_*`, `SPARKCLAW_WORKFLOW_RUN_MAX_OBSERVATION_BYTES` (the old keys are no longer read) |
| unmatched contract ref `react.unmatched` | `legacy.unmatched` |
