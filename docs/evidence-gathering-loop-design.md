# Evidence Gathering Loop Design

> Language: English | [简体中文](../zh-cn/docs/evidence-gathering-loop-design.md)

Status: B1 (Section 11) and G0 (Section 10.1) committed to local `main` on 2026-12-09 (`47628604`); G1 (Section 10.2, `7ed341cf`), G2 (Section 10.3, `b41c71df`), G3 (Section 10.4, `6f7a4fd8`) and G4 (Section 10.5, `9f1a03b7`) committed locally the same day, which completes every phase. The Gateway at `9f1a03b7` was deployed to work2 the same day and verified with live requests (Sections 10.6 and 10.7); the commits are not pushed. The owner confirmed the four decisions in Section 9 as recommended on 2026-12-09, and decided the same day to merge the two browser interaction Workflows (Section 11) and to derive the caps from the model's context capacity (Section 6.1).

## 1. Goal and Boundaries

Put every Workflow that has an information-gathering node on one chain:

```
gather → record → judge sufficiency → gather more if insufficient (no repeats) → stop when sufficient or unobtainable → finalize with the gaps stated
```

Three requirements:

- **Sufficiency judgment**: for open-ended gathering the model judges whether the evidence so far answers the owner request; Runtime keeps only a hard floor.
- **Multi-step gathering**: one node may call read-only capabilities several times with different arguments, each step chosen from the previous result.
- **No repeated gathering**: an identical read-only call runs once per run. Runtime guarantees this; it does not depend on model discipline.

What does not change:

- The architecture stays Catalog → direct intent decision → Profile frozen plan → ToolHub → Policy/Approval, and the step loop remains the only model/tool execution primitive.
- The loop contains read-only capabilities only. Writes, sends, deletes and approvals keep their current nodes and never enter the loop.
- Frozen bound arguments such as paths, URLs and accounts are still materialized by Runtime; the model cannot replace them.
- Counts, coverage and page totals are still computed by Runtime.
- No page, menu or interaction changes, and no permanent status information is added.

## 2. Evidence

On 2026-12-09 the production step request was probed on the live Qwen4 (thinking off): 19 scenarios, 3 runs each. All 57 outputs passed the production parser and none repeated a call.

| Capability | Result |
|---|---|
| Keeps gathering when evidence is insufficient (a missing file, a file pointing to another file, a failed read replaced by a search) | 15/15 |
| Stops when evidence is sufficient (including a file that mentions further detail the question does not need) | 15/15 |
| Stops when the information cannot be obtained | 6/6 |
| Reformulates after empty or irrelevant search hits, and searches the missing half of a two-part question | 12/12 |

Two behaviors differ from the current flow and are handled by this design:

- When a search snippet already shows the answer, the model returns final (2/3 for one question, 3/3 for two), while the flow requires reading the body first.
- All four `document.read_range` calls passed a heading path as `section` instead of `chunk_ids`. The probe data carried no section IDs, so G1 re-checks this with real index output.

Not covered: real end-to-end loops, recovery after a rejected final, and long runs. Data is in `~/.cache/sparkclaw-evals/20261208-sufficiency`.

## 3. Current State

- Node completion is decided by each Profile's `Assess` and completion rule; in a step the model can only choose a tool call or final.
- Multi-step gathering exists only in a few fixed flows: large-document retrieval, scoped document read, browser interaction, and repeated nodes over a frozen list.
- Internet search is one frozen query with `MaxAttempts` 1, and any return completes it.
- Repeat protection: a prompt rule, a breaker at three consecutive identical fingerprints, and a stop after three actions without progress. A non-adjacent identical call (A, B, A) is not blocked.
- When a budget runs out, the run ends with a budget message and the evidence already gathered is not used to answer.

## 4. The Shared Chain

### 4.1 Node Declaration

`WorkflowNode` gains `Gather` (`app.NodeGather`). Like `Repeat`, it is a Profile declaration, not a new execution primitive:

```
NodeGather {
  Judge             "model" | "structural"
  Capabilities      read-only capabilities the loop may call
  Floor             evidence that must exist before the model may judge "sufficient" (outcome ref kinds and minimum counts, each with the capability whose completed call yields it)
  ActionBytes       observation bytes one call of each capability adds for the model (declared); empty means the result is capped by the observation envelope
  MaxActions        optional hard ceiling (at most 12); the effective caps are derived from the capacity profile when the plan is frozen (Section 6.1)
  FrozenFirst       the first call uses Runtime-bound arguments and runs directly, without the model
  OnExhausted       "partial" | "block"
}
```

Plan validation (`workflow_plan.go`) rejects a loop capability whose risk is not `read`, `Judge` `model` with an empty `Floor`, and `MaxActions` above the cap. The derived cap of each capability is written into the frozen plan and its digest, so a resumed run keeps the same values.

`Repeat` and `Gather` may be declared together: each item runs its own loop (for example one file of a multi-file read is too large and needs retrieval).

### 4.2 Two Kinds of Judge

| Judge | Used for | Who judges sufficiency |
|---|---|---|
| `model` | Open-ended gathering, where the next call depends on the content of the previous one | The model, within `Floor` and the budgets |
| `structural` | Results whose completeness a typed result proves: a whole-box read, paging to the end, weather for frozen places, status polling | Runtime rules, with no extra model call |

Both kinds share the same ledger, deduplication, gap statement and budget finalization. `structural` adds no judgment step, because the model would see nothing Runtime does not already know, and the extra call would only cost about 0.7–1.3 s.

### 4.3 Step Protocol

In a gathering stage the `final` variant carries the verdict. It stays under the strict schema, and property order is decoding order:

```json
{"type":"final","status":"sufficient","missing":[]}
{"type":"final","status":"partial","missing":["whether water damage is covered"]}
{"type":"final","status":"unavailable","missing":["Li Lei's phone number"]}
```

- `sufficient`: the evidence answers the request.
- `partial`: part of the request can be answered; `missing` lists what was not obtained.
- `unavailable`: the visible capabilities cannot obtain what is needed.
- Each `missing` item is a short phrase used only in the closing statement, never as a fact.

**The schema enforces the floor**: while `Floor` is not met, the `final` variant of the step schema allows only `unavailable`, so the model cannot emit `sufficient` or `partial` at all. This replaces today's "let the model return final, then reject it", and no prompt needs tuning for a model.

**The contract names the floor**: the step contract states, from the node declaration, which tools meet the floor ("sufficient and partial need at least 1 completed call of `document.read_range`") and that `unavailable` means the visible tools cannot obtain what is needed. The schema alone does not stop the early final: in the G0 evaluation a model that wanted to stop after search snippets emitted the only offered status, `unavailable`, in all 6 runs of the two cases. The statement is fixed for the node, so the step request stays prefix-stable. When a capability's cap is used up, its tools leave the visible list and the step names them as having reached the call limit.

The decoding copy of the schema carries no caps such as `maxItems` (Qwen4 emits whitespace up to `max_tokens` when the grammar blocks it); Runtime checks counts and lengths after parsing and truncates.

### 4.4 Runtime Flow

After every gather call the step loop returns to the Workflow Runtime, as it does today:

1. The Profile's outcome adapter produces the typed `ToolOutcome` and refs; the Profile may still return `Blocked` (a hard failure).
2. Runtime records the call in the ledger and updates the `Floor` state and the node's action count.
3. `Judge=model`: the node stays active and the next step lets the model choose another call or `final`.
4. `Judge=structural`: the Profile's existing rule decides completion or continuation.
5. The model returns `final`: Runtime checks `Floor`, records the verdict and `missing`, and completes the node.
6. The node's call caps, or a stage or run budget, are exhausted: `OnExhausted` applies. With `partial` the node completes as partial and `missing` records that the gathering limit was reached.

### 4.5 Ledger and Deduplication

`WorkflowState` gains a run-level ledger that is persisted with the run; resuming after an approval or interruption does not replay completed calls.

```
GatherEntry { Fingerprint, Tool, CallID, NodeID, Status, ResultDigest, Generation }
```

- **Fingerprint**: the tool name plus the normalized arguments after binding materialization, without Runtime-owned volatile arguments.
- **Eligibility**: the tool definition has `Idempotent=true`, risk `read`, and no `Volatile` marker. `Idempotent` is metadata only today; no runtime logic reads it. Most read-only tools set it, but so do `browser.snapshot` and the LocalMind status query, whose results change over time. Tool definitions therefore gain a `Volatile` marker for status polls and browser snapshots, and a marked tool is not deduplicated.
- **Hit**: when the same generation already holds a completed call with the same fingerprint, the call is not executed. A `duplicate_call` observation names the original `tool_call_id` and says that its result is above and that `observation.read` can return the full content.
- **Counting**: a duplicate rejection does not consume the tool-call budget and counts as no progress. After two duplicate rejections in one node, Runtime ends the loop as `partial`, not as a failure.
- **Failed calls**: a failed call with the same fingerprint may be retried once; after that it is a duplicate.
- **Generation**: any non-read call in the run, or an invalidating event a tool declares (for example page navigation), advances the generation, and older entries no longer match.
- The existing breaker at three consecutive identical fingerprints stays as the backstop for tools that are not deduplicated.

Calls that mean the same but are worded differently (another keyword set) are not recognized by Runtime; the per-capability call caps bound them.

The model-visible tool result envelope adds the call's semantic arguments to `structured` (at most 512 bytes), and compacted variants keep them, so the model can still see what has been gathered after an observation is compacted. Observations remain append-only in the order they happened, so the step request stays prefix-stable.

### 4.6 Finalization

- Profiles finalized by the model: the verdict and `missing` go to `synthesizeWorkflowFinalAnswer` as `runtime_coverage` evidence, and the answer must state what was not obtained, as repeated nodes already do for items that did not complete.
- Profiles finalized by a typed adapter: Runtime appends one fixed-format gap statement after the result.
- `unavailable` with no evidence at all keeps the existing blocked message.
- An exhausted budget no longer discards gathered evidence: the run finalizes as `partial`.

## 5. Changes per Workflow

### 5.1 Model-Judged

| Profile | Today | After | Floor | Caps (Qwen4, derived in 6.1) |
|---|---|---|---|---|
| `document.read`, single file (scoped read) | Discover structure → the model declares one scope → Runtime continues until the scope is read, which completes the node | After the scope is read the model judges: sufficient ends the node, insufficient declares another scope round. The scope freeze changes from once per run to once per round; a completed `whole_document` round ends the loop structurally | One completed body read | 4 body-read rounds, 8 searches |
| `document.read`, large-document retrieval stage (multi-file and image paths) | Up to 4 searches → one `read_range` completes the node | After `read_range` the model may judge and read more | One completed body read | 4 `read_range` calls, 8 searches |
| `browser.internet_search` | One frozen query; any return completes the node | The first query stays frozen and runs directly; then the model judges and may issue follow-up queries | One query returned (including no results) | 4 queries in total (3 follow-ups) |
| `email.query` | The model gives one filter → Runtime reads every page | After paging ends the model judges; with zero matches it may try another filter (for example a name instead of an address) | One paging run to the end | 2 filters |
| `coding.agent_manage`, read requests | One MCP tool call completes the node | The loop may call read-only list, detail, plan and transcript tools in turn | One completed read-only call | 4 calls |

Notes:

- **Document search snippets are not evidence.** `document.search` hit snippets and outline previews are navigation only and do not satisfy the floor. This matches the existing rule, and the schema constraint in 4.3 enforces it.
- **Follow-up search queries** are written by the model. The existing `canonicalizeWebSearchQuery` applies only to the routed owner text, and it only appends a date and removes nothing, so it cannot stop a date or "latest" the model writes. G2 adds a check: a follow-up query containing a date, year or freshness word that the owner request does not contain is rejected with an observation so the model rewrites it; a query equal to an earlier one is a duplicate.
- **Search rendering** today renders only the latest completed `web.search` and ignores earlier calls. G2 changes it to render every completed query in query order, still deterministically and with no model rewrite.
- **`coding.agent_manage`** create, message, stop and cancel remain single calls with approval and do not enter the loop. Whether an MCP tool is read-only comes from annotations the server sends, such as `readOnlyHint`, which the Gateway does not verify; the loop admits only tools classified read-only, and that is as reliable as the configured MCP servers.

### 5.2 Structurally Judged

A typed result proves completeness for these nodes. They adopt the ledger, deduplication and gap statement, with no extra model call:

| Profile | Gathering node | Completeness comes from |
|---|---|---|
| `browser.weather` | `weather.lookup` (repeated over frozen places) | A complete payload per place |
| `medicine.box.query`, and the read of `medicine.box.edit` | `medicine.box.read` | A whole-box read |
| `medicine.drug_info` | `medicine.drug_info` | The tool decides internally whether current sources are needed |
| `schedule.manage` list and target lookup | `reminders.list` | The complete owner-scoped list |
| `document.read`, multi-file and images | Direct read by format | Read coverage of each frozen target |
| `document.edit` locate evidence | Direct read by format | Read coverage of the target file |
| `browser.page_read` | Health check → open → read | The read of one frozen URL; a truncated read already has `observation.read` |
| `browser.email` read | Fixed provider scripts | Complete capture of the synchronization interval |
| `localmind.read`, `localmind.query` | Task status polling | A terminal state; polls are declared volatile and are not deduplicated |
| `goal.manage` | Direct call | One typed read |

### 5.3 Out of Scope

- `browser.interaction`, `browser.form_draft`: they already have a model-judged loop through `browser.assess_goal` (a verdict must cite elements of the current snapshot, evidence is re-acquired after every action, at most 3 clicks or 5 draft actions), with evidence invalidated per page generation. Their rules are stricter than this design, so they do not join the gathering loop. The two merge into one browser interaction operation as Section 11 describes.
- `browser.automation`: it has no model judgment; Runtime validates the target page by snapshot and route. It is structurally judged and also stays unchanged.
- `mcd.order`: the tool is unfinished; it joins after it settles.
- `conversation.answer`: it has no gathering node. Routing still decides whether a request needs search.
- Opening result pages from internet search: it involves the browser session and login handoff and needs its own design (see 9.2).

## 6. Budgets and Latency

- Each judgment is one step call. In the probe a 3.7k-token step request took about 0.65 s in total; P1 measured 1.1–1.35 s to first token when appending one observation to a 75k-token request.
- `browser.internet_search` has no model step today and gains at least one judgment per run.
- `document.read` on a single file finalizes right after the scope is read today and gains one judgment.
- A plan that declares `Gather` derives its stage cap from the derived call caps plus the judgment steps, in the same way repeated nodes do, still at most 128.
- The run-level observation byte limits and wall clock do not change. The tool-call cap (32 by default) is overridden by the plan's `Budget` from the derived call counts.

### 6.1 Caps Derived from Model Context Capacity

On 2026-12-09 the owner decided that the caps are first set from the model's context capacity instead of fixed constants. The derivation uses only quantities the capacity profile already defines (`config/context_budget.go`):

| Quantity | Definition | Qwen4 (262k) | 32k lane |
|---|---|---|---|
| Workflow input window | Context minus the `workflow_structured` output budget | 253,952 tokens | 24,576 tokens |
| Observation compaction threshold `C` | 15% of the input window at 3 bytes per token | 114,278 bytes | 11,059 bytes |
| Observation hard maximum `M` | 30% of the input window | 228,556 bytes | 22,118 bytes |
| One observation envelope `E` | A quarter of the stage evidence share (30%) | 57,139 bytes | 5,529 bytes |

Two rules:

- **Calls with a fixed result size** (a search hit list, mail header pages, the observations of one browser action): cap = `C` ÷ the capability's declared `ActionBytes`, rounded down. The compaction threshold is the bound so that every piece of evidence is still in full, not compacted, when the model judges sufficiency.
- **Calls whose result is capped by the envelope** (a body read, an internet query aggregate, MCP output): the envelope itself scales with the window, so cap = `M` ÷ `E`, which is 4 on any model.

The smaller of that value, the hard ceiling and the stage-count cap (128) applies.

| Capability | `ActionBytes` (declared) | Qwen4 | 32k lane |
|---|---|---|---|
| `document.search` | 4,000 | 28, clamped to the ceiling 8 | 2 |
| Body read (`document.read_range`, `document.summarize`) | Envelope-capped | 4 | 4 |
| `web.search` | Envelope-capped | 4 | 4 |
| `email.list`, all pages of one filter | 40,000 (10 pages × 20 headers) | 2 | 1 (at least 1 when less than one round fits) |
| `mcp.external` read-only calls | Envelope-capped | 4 | 4 |
| One browser action (see 11.2) | 10,000 | 11 | 1 |

The declared `ActionBytes` values are estimates; each phase calibrates them with the byte counts of real observations. Swapping models needs only another capacity profile; the caps follow it without a code change.

Latency grows with the evidence: P1 measured about 5.4k tokens/s of prefill and about 4.2 bytes per token for real observation text, so a full `C` is about 27k tokens. With a prefix-cache hit each step prefills only the new observation (1.1–1.35 s when appending one to a 75k-token request).

## 7. Model Independence

- The verdict, the floor and deduplication are enforced by the schema and Runtime, not by wording fitted to one model.
- Stage instructions describe the task only and never hint whether to continue or stop.
- Swapping models needs no code change; a weaker model shows more `partial` verdicts and reaches the caps sooner, rather than producing protocol errors.

## 8. Verification

- **Evaluation set**: add the 19 probe scenarios to `eval/model-capability/scenarios.json` under a new `evidence_gathering` category, plus scenarios for an unmet floor, the step after a duplicate rejection, and an exhausted budget. Acceptance: at least 95% correct judgments and zero identical repeated calls.
- **Runtime tests**: ledger persistence and resume, deduplication hits and generation invalidation, one retry of a failed call, no `sufficient` in the schema while the floor is unmet, both `OnExhausted` values, and the gap statement reaching finalization.
- **Real end to end** (gated by an environment variable, as `TestRealIteration*` is): a two-part document question read from two places, following a reference to another chapter, one follow-up search when the first is insufficient, and another filter after zero mail matches.
- **Routing corpus**: this design does not change routing; the 282-case result must stay the same.
- **UI**: regress the existing WebChat, SparkX, phone and watch interactions; this design adds no UI element.

## 9. Confirmed Decisions

On 2026-12-09 the owner confirmed all four as recommended.

1. **Structurally judged nodes get no model judgment** (recommended: yes). The alternative is a model judgment on every gathering node, at 0.7–1.3 s more per run, although the result already proves completeness for these nodes.
2. **Internet search may issue model-written follow-up queries** (recommended: yes, at most 2; no result pages). The query was frozen to stop the model appending dates and "latest"; follow-up queries pass the same canonicalization and time-scope check.
3. **An exhausted budget answers as partial** (recommended: yes). Today the run ends with a budget message and discards the gathered evidence.
4. **`mcd.order` does not join yet** (recommended: yes).

## 10. Phases

| Phase | Content | Done when |
|---|---|---|
| G0 | Runtime contract: `NodeGather`, caps derived from capacity, ledger and deduplication (including the `Volatile` marker and an audit of each tool's flags), `final` with a verdict, the floor-constrained schema, gap finalization, evaluation scenarios. No Profile changes | Existing tests and the 282-case routing corpus are unchanged; the new evaluation set meets acceptance |
| G1 | New `document.read` revision: the single-file scoped read freezes per round; the retrieval stage joins the loop. Re-check the `section` versus `chunk_ids` argument issue with real index output | Real document end to end passes; the 2026-11-09 20-question evaluation stays at 18/20 or better |
| G2 | New `browser.internet_search` revision: follow-up queries with their time-scope check, and rendering of several queries | Search-routing validation tests unchanged; the follow-up real end to end passes |
| G3 | `email.query`, and `coding.agent_manage` read requests | Their real end-to-end cases pass |
| G4 | Structurally judged nodes adopt the ledger and deduplication | Behavior unchanged; repeated calls are blocked |
| B1 | Browser interaction merge (Section 11). Independent of G0–G4 and can run in parallel | Every check in Section 11.5 passes |

A persisted plan of an older revision resumes under its old rules and does not gain the loop, as with existing revision upgrades.

The Gateway and the clients do not have to ship together: this design changes neither the link-layer contract nor client data structures.

### 10.1 Implementation Notes (G0, 2026-12-09)

G0 is implemented in the Gateway; nothing is committed or deployed yet. No Profile declares `Gather` yet, so production behavior is unchanged until G1.

- **Types** (`app/workflow_gather.go`): `NodeGather`, `GatherFloor` (ref kind, minimum, and the capability that yields it), `GatherVerdict`, `NodeGatherState` (calls per capability, rejected duplicates, verdict) and the run-level `GatherLedger` on `WorkflowState`. `ToolDefinition` gains `Volatile`.
- **Freezing and validation** (`agent/workflow_gather.go`): when the registry resolves a plan, each capability's cap is derived from the capacity (`ActionBytes` → `C`/bytes, otherwise `M`/`E`), clamped by `MaxActions` (at most 12), written into the plan before its digest, and `MaxAttempts` and the plan budget are raised to fit. Validation rejects non-read risks, a model judge without a floor, a floor capability outside the loop, caps outside 1..ceiling and attempts below the caps.
- **Loop**: after each call a model-judged node stays active under a new scope revision (`gather_continue`); a Profile's `Blocked` still blocks. Tools of a used-up capability leave the visible list. The step schema's `final` is `{type, status, missing}` with only `unavailable` until the floor is met; the parser rejects a status the floor does not allow and bounds `missing` (8 items, 120 runes). `FrozenFirst` runs the first call as a direct stage.
- **Ledger**: every executed call is recorded with its fingerprint (tool plus normalized arguments without `browser_mode`, `presentation`, `surface_visible`, `reason`). Before a gathering call runs, a completed identical call of the same generation, or a failed one already retried once, is rejected with a `duplicate_call` observation; it consumes no budget, and two rejections end the node as `partial` (`repeated_calls`). A non-read call advances the generation. Plans without a gathering node gain no ledger.
- **Volatile**: ToolHub marks every `browser.*` and `mcd.*` read and every LocalMind task-status read volatile at registration (`toolhub/volatile.go`); an audit test classifies every registered idempotent read as deduplicated or volatile and fails on an unclassified new one.
- **Finalization**: exhausted caps or an exhausted run budget apply `OnExhausted` (`partial` keeps the evidence, reason `gather_limit_reached`); `unavailable` with no evidence blocks. Model-finalized Profiles receive `runtime_coverage` gather lines and an instruction to name what was not obtained; typed finalization appends a fixed gap statement ("以上结果不完整：已达到本次取证上限；未获取：…。").
- **Tests**: unit tests for validation, cap derivation, schema and parser floor, ledger deduplication, generations and the single retry, the gap statement, the contract's floor line and exhausted tools; end-to-end runs through a test Profile with a dynamic read tool cover several calls until sufficient, unavailable without evidence, duplicate rejection ending partial, exhausted caps as partial with the gap statement, `OnExhausted=block`, the failed-call retry and ledger persistence. The mock model plays a scripted judge (`MOCK_GATHER_SCRIPT`).
- **Evaluation**: 25 `evidence_gathering` scenarios (the 19 probe cases as gathering stages, plus an unmet floor twice, the step after a duplicate rejection twice, a used-up read cap, and final synthesis after an exhausted budget). On Qwen4 (product capacity profile, 3 seeds): contract acceptance 75/75, judgments 72/75 (96%), no repeated identical call; total latency p50 0.66 s. The first run (77%) exposed two protocol gaps, fixed above: the contract did not name the floor tools, and a capped tool vanished without explanation. Remaining failures: "sufficient" when the file says the phone number is not recorded (2/3), and one more search after every approach had failed (1/3).
- **Not yet verified**: the 282-case routing corpus on the real model (this phase changes no routing input), and real end-to-end runs, which need a Profile that declares `Gather` (G1).

### 10.2 Implementation Notes (G1, 2026-12-09)

G1 is `document.read` revision 13 (Catalog `2026-12-09.v39`). Plans of revision 12 and earlier resume under their old shape: the legacy wrapper resolves them through `ResolveRevision`, so they gain no gathering node.

- **Rounds** (`app.GatherRound`, `agent/workflow_gather.go`). A node may gather in rounds: a round is the Profile's own sequence of stages, and the model judges only between rounds. When the Profile assesses a round complete, Runtime asks the Profile whether the round already proves sufficiency (`GatherRoundSufficient`). If it does, the node ends with the verdict `sufficient`/`structural` and no model call. Otherwise the node returns to the round's stage and scope (`gather_round_complete`), and the judge sees "Reading rounds completed in this node: N". Direct stages inside a round run without a judge and their calls do not count against the caps.
- **Single-file scoped read.** A round starts at scope declaration. A round whose extent is `whole_document` ends the node structurally. Otherwise the round's scope facts move into `document_read_rounds` and the next round declares a new scope, so the scope is frozen per round instead of once per run. The search count no longer blocks a revision 13 read. The final manifest lists the rounds.
- **Retrieval stage** (multi-file and image paths). A round starts at the retrieval stage. Its instruction no longer limits the model to one read or three searches.
- **Floor and caps.** The floor is one completed `read_range`, or a whole-source `summarize` (`GatherFloor.Alternatives`). Search calls are sized at 4,000 bytes, and each capability is capped at 8.
- **Several files.** A repeated node judges each file with fresh caps. Earlier files' verdicts stay in `NodeGatherState.Past`, and the coverage lines carry `item=`.
- **Run budget.** Frozen plans no longer set `MaxToolCalls`; the operator's run configuration stays in charge. `MaxStages` is raised only when a plan needs more than 32 stages, up to 128.
- **Gap statement** (G0 fix). The gap statement of a typed-adapter answer is carried apart from the answer and appended after grounded rendering. Before, a non-empty fallback replaced the rendered evidence.
- **`section` versus `chunk_ids`.** Real `document.search` output returns `sections[].id` as outline node ids (such as `n0003`), and the model passed heading titles or paths instead. The index now resolves `section` by a unique exact title: the whole text, or its last segment after `>`, `›` or `/`. The retrieval instruction says `section` takes an id. Scoped reads do not expose `section`; they use `node_ids`.
- **Evaluation** (2026-11-09 set, 20 questions, same model and configuration as a baseline run of `47628604` the same day):

  | | Baseline (revision 12) | G1 (revision 13) |
  |---|---|---|
  | Expected-evidence checks | 19/20 (`crawler_section_order` blocked: remaining scope undetermined) | 20/20 |
  | Semantic review against the sources | — | 17/20 |
  | Model calls | 122 | 132 |
  | Tokens | 624k | 776k (+24%) |
  | Latency p50 | 15.4 s | 17.7 s |

  The semantic review (a coding agent comparing each answer with the source, as for r9–r10b) rejected three answers. None of the three is a G1 regression, as reruns of each case show:

  - `paper_summary` called the simulated transcript an interview record. This is the same failure class as r10b. Two reruns stated that it is simulated.
  - `crawler_section_order` renumbered the document's parts. Two reruns did not. The r10b false claim that the document gives no CloakBrowser limits did not recur: the limits are cited at the right paragraphs.
  - `risk_changed_positions` reported 95 closed and 2 open instead of 94 and 3. r9 had the same error. The case is unstable on this model under both revisions: the baseline also gave 95/2 in one of three runs. The case reads the whole table in both revisions, so G1 changes nothing on its path except the synthesis prompt.

  That prompt difference is now removed. When every verdict is `sufficient`, the coverage lines and their instruction are left out, so a sufficient read synthesizes from the same prompt as before the loop. The criterion of 18/20 is therefore not met by this single run; the failures are run-to-run variance that the baseline shares.

  No case needed a second round. Eight ended after one round with a judged `sufficient`, eight ended structurally (whole-document reads and summaries), and the four PPTX cases stopped before a verdict on the existing native-object limitation, as in the baseline. Two G1 runs (`crawler_tail`, `chapter_before_summary`) failed only the capture check. The gap was in the request-split call before `document.read`: its prompt was identical across runs (847 tokens), the slow responses were cut early, and one rerun ended in a whitespace runaway. Their answers passed.

### 10.3 Implementation Notes (G2, 2026-12-09)

G2 is `browser.internet_search` revision 3 (Catalog `2026-12-09.v40`). Revision 2 plans resume with their single bound query (`ResolveRevision`).

- **Plan.** The node gathers with a model judge over `web.discovery`. The floor is one returned query; a query with no results counts. The cap is 3 queries: the routed query and at most two follow-ups (decision 2 in Section 9). The routed query stays frozen and runs first as a direct stage (`FrozenFirst`), with the canonicalized routed text. The argument binding moves into `DirectStageArguments`, so the model writes only the follow-ups.
- **Assessment.** Every returned query completes the step and adds a `web_search_query` ref. A failed follow-up after the floor is met does not discard the earlier results. A failed routed query still blocks, as before.
- **Follow-up check** (`GatherCallCheck`, a new Profile hook on gathering calls). An empty query is rejected. So is a query that adds a time scope the request does not state: a calendar date, a year (19xx/20xx), or a present-time word such as 今天, 最新, latest or this week. The rejection is an observation that names the added terms, so the model can rewrite the query. It counts with duplicate rejections, and two of them end the node as `partial`. When the routed query carries the request's date, a follow-up is canonicalized with the same date.
- **Rendering.** With two or more completed Info queries, the answer renders each query in order under its own heading (搜索“…”：), still deterministically and with no model rewrite. A single query renders as before. The gap statement is appended after the rendering.
- **Mock judge.** An unscripted mock judge ends internet search after the routed query, so existing search tests keep one query. The goal's `MOCK_GATHER_SCRIPT` line is a mock control line: like the `MOCK_*_RESPONSE` lines, routing and query canonicalization drop it.
- **Tests.** Follow-up queries rendered in order with a judged `sufficient`; a time-scoped follow-up rejected and audited, never reaching Info; a failed follow-up keeping the first results with a `partial` verdict and the gap statement; the follow-up date canonicalization and the time-scope terms; the revision 2 plan keeping its bound query. The search-routing validation tests are unchanged.
- **Not verified live.** The local evaluation configuration holds no Info license, so G2 ran only against a fake Info server; the follow-up real end to end is still open.

### 10.4 Implementation Notes (G3, 2026-12-09)

G3 is `email.query` revision 2 and `coding.agent_manage` revision 3 (Catalog `2026-12-09.v41`). Earlier revisions resume with their single call (`ResolveRevision`).

- **`email.query`.** A round is one filter read to its last page; the pages stay runtime-driven and do not count against the cap. A finished listing with matches ends the node structurally: the count is the answer. After zero matches the model judges and may try one other filter, such as the person's name instead of the address. The cap is 2 filters. Two empty listings end at the cap as `partial`, with both listings kept as evidence. The floor is one finished listing (`email_query_run`, set on the last page). The count comes from the last listing only, which is exact because a new filter starts only after zero matches.
- **Cursor pages in the loop** (generic). A page with a next cursor neither ends a round nor records a verdict. Pages are not archived as separate items: one listing is gathered and judged as a whole. When a round ends, a cursor-paged node restarts its listing from the first page (`restartGatherListing`).
- **`coding.agent_manage` reads.** A read request gathers over the read-only coding-agent MCP tools, which come from the servers' `readOnlyHint`: the node's risks are read only, so mutating tools are never visible. Every coding-agent MCP tool shares one capability, so the read scope shows all read-only tools at once (`MaterializeAll`) instead of requiring a decision node. Revision 2 needed one when several tools were eligible. The cap is 4 calls and the floor is one completed read. A failed read after the floor does not discard the earlier reads. Create, message, stop and cancel stay single approved calls outside the loop.
- **Shared wording.** The judge step now says "Gathering rounds completed in this node: N. Their results are in the observations." Without a script, the mock judge returns `sufficient` once a tool result is in the prompt.
- **Tests.** Another filter after zero matches, with the count from the second listing; a listing with matches ending without a judgment; two empty listings ending at the cap; the plans of both revisions; coding reads calling two read-only tools in turn; a read that cannot reach a mutating tool or queue an approval; interact requests staying single calls.
- **Real-model smoke** (Qwen4, the evaluation configuration, with a fake mail store and fake Happy MCP tools; there is no real mailbox or Happy server locally):
  - "统计一下张三发给我的邮件有多少封": "张三" matched nothing, the model retried with "zhangsan", and Runtime read two pages and counted 23 (4.3 s).
  - A subject query with matches ended after one listing without a judgment (2.7 s).
  - "列出 Happy Team 里的编码任务，并告诉我第一个任务的计划内容": `list_tasks`, then `get_task_plan(task_7)`, then a judged `sufficient` (3.8 s).

  Runs against a real mailbox and a real Happy server are still open.

### 10.5 Implementation Notes (G4, 2026-12-09)

G4 lets the structurally judged nodes of Section 5.2 join the ledger and deduplication. It changes no Profile rule, so no Profile revision or Catalog revision changes. A persisted plan without the declaration resumes as before, without a ledger.

- **Declaration.** Eleven Profiles name their structural nodes and the capabilities of each (`StructuralGatherNodes`, declared in `agent/workflow_structural_gathers.go` and in the domain packages under `agent/`): `browser.weather`, `medicine.box_query`, `medicine.box_edit`, `medicine.drug_info`, `schedule.manage`, `document.edit`, `browser.page_read`, `browser.email` (read), `localmind.read`, `localmind.query` and `goal.manage`. The registry applies the declaration when it resolves a plan, before the caps are frozen. It applies only to nodes the plan has and only to capabilities their scopes reach. `document.read` is not in the list, because since G1 all of its gathering nodes are model-judged. The LocalMind delegation node is not declared: it creates a task and is not a read.
- **A structural node keeps its own contract.** It has no floor, rounds, caps, frozen first call or `MaxActions`. It keeps its risks (the schedule and goal nodes also write), its attempts and its stage budget, and it adds no judge steps to the stage limit. Its step prompt and final schema are unchanged, so the model capability request fixtures are unchanged.
- **Deduplication.** Only calls the model chooses in an ordinary step are checked against the ledger. A Profile's direct stages keep their retries. A rejected repeat is not executed, consumes no tool-call budget, counts as no progress and is audited (`workflow_gather.duplicate_rejected`). Unlike a model-judged node, two rejections do not end the node as `partial`: a typed renderer has no partial form, so the Profile's rule and the stage's no-progress bound still decide how the node ends. An exhausted budget also ends a structural node as before.
- **Coverage.** A typed completion records `sufficient`/`structural`, which adds no coverage line and no gap statement. LocalMind status polls are `Volatile`: the ledger records them but never deduplicates them.
- **Tests.** Every declaration reaches a node of a resolved plan without changing its attempts or the plan's budget; a structural node completes on its typed rule with one ledger entry and no gap; a repeated identical read the model chooses runs once and the repeats are counted and audited without completing the node; validation rejects model-judged fields on a structural node.

### 10.6 Live Verification on work2 (2026-12-09)

The work2 Gateway now runs `9f1a03b7` (image `sparkclaw-gateway:gather-9f1a03b78303`, schema 27 unchanged, WebChat unchanged). The previous container is kept for rollback. Requests came from a temporary client on the real model (Qwen4); the probe sessions were deleted and the client revoked afterwards.

| Request | Workflow | Result |
|---|---|---|
| Contract parties and amount in a 3-page workspace PDF | `document.read` r13 | Outline, one range read, judged `sufficient` after one round (3.9 s); the answer says the total amount is not stated |
| Nobel Physics laureates of 2025 and 2026 | `browser.internet_search` r3 | The routed query, then one follow-up query for 2025, both rendered, judged `sufficient` (28.2 s) |
| NVIDIA share price over the last week | `browser.internet_search` r3 | One query, judged `sufficient` (24.1 s) |
| Count of mails about invoices | `email.query` r2 | One listing with 5 matches ended structurally (3.7 s) |
| Is there ibuprofen in the medicine box | `medicine.box_query` | Structural node, one ledger entry, `sufficient`/`structural` (1.7 s) |
| Today's weather in Shanghai | `browser.weather` r4 | Structural repeated node, lookup and card in the ledger (1.6 s) |
| Latest version on a Python download page | `browser.page_read` | Structural node: status, open and read in the ledger (17.2 s); the page served its no-script fallback, which the answer says |
| Running coding tasks in Happy Team | `coding.agent_manage` r3 | work2 has no Happy MCP server, so no tool was visible; the judge returned `unavailable` and the run blocked with the generic failure reply |

Two findings are not caused by this design. Weather questions about tomorrow ("北京明天天气怎么样") stop at the schedule clarification "请说明执行时间…": the request split marks them as deferred work, and the routing code is unchanged by these phases. The coding read could not be exercised without a Happy server.

### 10.7 Broader Regression on work2 (2026-12-09)

After Section 10.6 the other features were exercised on work2 with the same probe; Happy was skipped by the owner. No probe changed owner data: the document edit ran on a workspace copy that stopped at approval and was deleted.

Passed:

- `document.read` r13 on DOCX, PPTX and an image (via `images.inspect`); a named section after one failed `document.read_range` that the next round retried; a follow-up turn ("那保密条款呢") in the same session.
- `email.query` r2: a zero-match sender tried one other filter and ended partial with "0 封"; "my three most recent mails" answered correctly.
- `medicine.box_query`, `medicine.drug_info`, schedule listing, `browser.weather` and `browser.page_read` as structural nodes; `document.edit` stopped at the `docx.replace_paragraph` approval; a named goal's status answered and a bare "我的目标" asked which goal; chat and translation answered without tools.
- `browser.interaction` r4 (B1): a click-only task on python.org passed validation and assessment and ended with the visible handoff; a GitHub password fill stopped at the login handoff.
- The real routing corpus on Qwen4: 274/282 (97.2%), 1 misroute, 0 timeouts, p90 1.1 s (baseline 273/282). The eight misses are the seven McDonald's negatives that also failed before and "我打算以后每天早起", now routed to `goal.manage` create. All 11 `browser.interaction` cases, including the merged form-draft ones, are correct.

Open findings (none caused by G0–G4):

| Area | Finding |
|---|---|
| B1 background typing | In the hidden background session `browser.type` fails as `browser_extension_unavailable` (Wikipedia search). On python.org the model clicked the search field, then another element, and the wait failed as controller unavailable. Clicks use the evaluate-based background click; typing uses native Playwright input, which likely fails in a background tab (the risk in Section 11.5). The controller hides the MCP error, so the cause is not confirmed. |
| B1 error replies | A click that leaves the origin (example.com to iana.org) is blocked as `browser_route_diverged`, but the user reads "浏览器暂时不可用". Bing result pages time out while settling. Fixed in Section 11.7. |
| Routing | The Chinese "click on example.com" request asked for a website (`website_url_needed`); the English one routed. "北京明天天气怎么样" stops at the schedule clarification (Section 10.6). |
| Document paths | "uploads/合同-2.pdf" also yields a spurious "-2.pdf", so preflight fails with `document_path_unavailable`; a filename with spaces and full-width parentheses yields no path, and the reply asks which file. |
| Browser mail | `browser.email` reads on QQ and Outlook fail with "Email provider page contract changed" (`browser_page_stale` from the provider read script). |
| Mail paging | `email.query` reads every page up to ten (about 8 s) even for "the three most recent mails"; this is the revision 1 counting design, not G3. |

LocalMind is not configured on work2, so `localmind.*` was not exercised.

## 11. Browser Interaction Merge

On 2026-12-09 the owner decided that the click Workflow (`browser.interaction`) and the form-filling Workflow (`browser.form_draft`) merge into one browser interaction operation.

### 11.1 Current Differences

| | `browser.interaction` r3 | `browser.form_draft` r2 |
|---|---|---|
| Route operation | `interact` | `draft` |
| Actions | `browser.click`, at most 3 | `browser.type` and `browser.select`, at most 5; no click is exposed |
| Approval | None | Each field is approved separately, bound to the field, operation, exact value, snapshot digest and page generation |
| Where actions run | In the background; handed off to the owner only after the goal is met | Handed off first, then filled one by one in the handed-off session |
| After an action | Settle → fresh snapshot → `browser.validate_transition` → `browser.assess_goal` | Settle → fresh snapshot → Runtime checks snapshot lineage → `browser.assess_goal` |
| Forbidden effects | Typing, selecting, submitting and others | Clicking, submitting and others |

Acquisition, snapshots, goal assessment, handoff and login blocking largely share one implementation; the main differences are the action stage, the handoff timing and the routing. The split causes two problems: routing must choose between "click" and "fill", and a mixed request such as "open that page and then fill the form" is supported by neither.

### 11.2 The Merged Contract

On 2026-12-09 the owner further decided that the merged browser interaction supports mixed operations, that every operation must be followed by fresh evidence and validation, that no approval is needed, and that the action cap is set from the model's context capacity.

- **Profile**: `browser.interaction` stays, becomes r4 and absorbs `browser.form_draft`. The `browser.form_draft` Profile, Catalog leaf and routing variant are deleted.
- **Routing**: one variant `interact` whose description covers clicking, typing, selecting and their combinations. The positive examples of both are merged; the entries that were each other's negatives ("fill my name into the input box", "click next", "submit this form") are removed; the negatives for login, purchase, payment, upload and delete stay. The clarify label becomes "Click or fill in on the page".
- **Action stage**: one stage `choose_and_act` exposes `browser.click`, `browser.type` and `browser.select`; the model chooses one action per step, in any order. A click may follow a fill, including "next" and "submit" on an ordinary form.
- **Fresh evidence and validation after every operation**: after any action the stages settle → fresh snapshot → validate → `browser.assess_goal` always run, without exception:
  - A click is validated by `browser.validate_transition` over the snapshots before and after it.
  - Typing and selecting are validated by the snapshot lineage check, plus a check that the target control shows the requested value.
  - The next action may reference only elements of the newest snapshot; refs of older snapshots are void.
  - A failed validation, a repeated page state or a route divergence blocks the run, as today.
- **No approval**: the `browser.type` and `browser.select` tool definitions drop `RequiresApproval` (all three actions are risk `draft` today, and this flag decides approval). Policy still evaluates every call. Filled values may still come only from the exact text of the owner request and stay redacted in persisted projections.
- **Action cap**: clicks and fills are no longer counted separately. One cap is derived as in Section 6.1: the observations of one action are declared as 10,000 bytes, which gives 11 actions on Qwen4 and 1 on a 32k lane; the hard ceiling is 16. One action is 5 tool calls (act, wait, snapshot, validate, assess), so the plan's `Budget` is set to 5 × cap + 20. Action counts already consumed are not reset by a login handoff, as today.
- **Handoff timing**: without approvals there is no need to hand off before filling. Every action runs in the background; when the goal is met the task tab is handed off to the owner, followed by one visible snapshot and goal assessment, exactly as the click flow does today.
- **Result**: still finalized by the typed adapter; the result record lists, in order, the clicks performed and the fields filled (values redacted).

### 11.3 Boundaries That Stay

The owner's decision did not mention these limits, and this design keeps them:

1. Password, passkey, token, one-time code, captcha and payment fields are rejected for filling.
2. The existing forbidden terms for click targets stay: delete, remove, publish, send, buy, pay, place order, log out, authorize and so on. That list does not contain "submit" today, so submitting an ordinary form and clicking "next" are allowed after the merge.
3. Upload, download and arbitrary scripts stay out of scope; `browser.press` (Enter and other keys) is not part of this merge.
4. Login and human verification still go through the owner handoff.

One consequence to state plainly: an ordinary form is submitted without approval, so values the owner supplied are sent to the target site and cannot be withdrawn. Every action and the snapshots before and after it are audited.

### 11.4 Migration

- `browser.interaction` r3 stays registered as an old revision, used only to resume persisted runs; the registry already supports this per revision.
- The whole `browser.form_draft` ID must leave routing while it can still resume. The registry has no such marker today (the highest revision of every ID enters the routing graph), so a resume-only marker is added. It stays for one release (a draft may be waiting for approval) and is then deleted.
- Cases that expect `browser.form_draft` in the routing corpus, `eval/golden` and `eval/model-capability` change to `browser.interaction`; cases that expected "submit the form" not to route now route to `browser.interaction`.
- `docs/workflow-capabilities.md` and `docs/intent-routing.md` are updated with it.
- No reference to `browser.form_draft` was found outside the Go code (`apps`, `packages`), so the merge touches the Gateway only and the UI does not change.

### 11.5 Verification

- Existing click and form-draft tests move to the merged Profile; assertions about approval and "hand off before filling" are rewritten for the new contract, and the rest keep passing.
- New mixed cases: click into a page and then fill; fill several fields and click "next"; fill and submit an ordinary form; no further action may run when the fresh snapshot or the validation after an action is missing.
- Boundary cases: password and payment fields are rejected; delete, purchase and send clicks are rejected; reaching the action cap finalizes with the last validated state.
- Routing corpus: former click cases, former fill cases and mixed requests all route to `browser.interaction`; the login, purchase and payment negatives still do not route.
- Real browser end to end: one click-only, one fill-only and one mixed case, also used to calibrate the declared 10,000 bytes with the byte counts of real observations.

One point to verify during implementation: `browser.type` and `browser.select` have so far run only in the handed-off visible session; after the merge they run in the background session, which needs confirming with a real browser.

### 11.6 Implementation Notes (B1, 2026-12-09)

B1 is implemented in the Gateway; nothing is committed or deployed yet.

- **Contract**: `browser.interaction` r4 (`agent/browser_interaction_r4.go`) with one `choose_and_act` stage. r2 and r3 stay registered for resume. `browser.form_draft` r1 and r2 are registered through a new resume-only wrapper that keeps them out of the routing graph and the capability index; the Catalog leaf and the `draft` routing candidate are deleted (Catalog `2026-12-09.v38`).
- **Cap**: the registry carries the capacity derived from the config (`agent/workflow_capacity.go`) and resolves r4 with it; a Profile resolved without capacity gets the minimum cap 1. The cap is frozen as the `MaxActivations` of the action transitions, so a resumed run keeps it.
- **Fill validation**: `browser.validate_transition` accepts a type or select action: same session generation, the fresh snapshot directly follows the filled one, the page generation advanced, and the same semantic control shows the requested value (control value, evidence text or the selected option). The snapshot content digest excludes filled values, so the repeated-state check after an action applies only to clicks.
- **Explicit validation arguments**: after several actions the node carries several action refs, so the validate stage has no outcome bindings; Runtime passes the last action's snapshots and element.
- **Action record**: `BrowserWorkflowState.Actions` lists every action in order with the element, snapshot, a value digest (never the value) and whether it was validated. The result answer lists these actions with values hidden. Reaching the cap records the last validated state with `action_limit_reached` and the answer leads with the limit sentence instead of a completion sentence.
- **Projection**: the after-action evidence projection now names the latest action kind (`click`, `type` or `select`); before it always said `click`.
- **Tests**: mixed fill then click without approval, credential field rejected, a fill whose fresh snapshot lacks the value blocks further actions, cap finalization with a partial answer, cap scaling with capacity; existing click and draft tests moved to r4 or to explicit r3 coverage.
- **Not yet verified**: the real-browser cases in 11.5 (background `browser.type`/`browser.select`, value shown in the controller snapshot, byte calibration of the 10,000-byte declaration) and the 282-case routing corpus on the real model.

### 11.7 Route Rule and Action Targets (2026-12-09)

The Mac retest after the link-layer fixes (9f4efe3c, 85b82b69, 5745ba59) reached the Gateway Workflow and found two classes of failure there.

**Route divergence that was not one.** "Open example.org and click More information" followed a link to iana.org, the click and the fresh snapshot succeeded, and the run was blocked as `browser_route_diverged`. A Bing search loaded "SparkClaw - Search" and was blocked the same way. The rule compared every snapshot with the origin of the starting target: after an action the page had to keep the target's exact scheme, host and port, and the settle step rejected any other origin. Leaving through a link or a submitted search therefore always counted as divergence, and so did a server redirect from `bing.com` to `www.bing.com`. The owner then read "the browser is unavailable", which was false.

The rule now is:

- **Same site.** A page on the target's registrable domain (eTLD+1 by the public suffix list, so `a.github.io` and `b.github.io` stay different sites), with the same explicit port and the same scheme or an http→https upgrade, is on the target. This applies to settling (`browser.wait` with `expected_url`) and to the interaction route check, so a server redirect inside the site is not divergence. Another registrable domain and an https→http downgrade still are.
- **The action's effect.** The fresh snapshot right after an action of `browser.interaction` r4 accepts any http(s) page, because the action itself caused the navigation. The origin of that page is recorded on the action (`BrowserActionRecord.RouteOrigin`; only the origin, because a path or query may carry the typed value). Once `browser.validate_transition` validates the action, that site counts as the run's current route: later snapshots, typing on that page and the handed-off visible page may be on it. A failed validation still blocks the run.
- **What still diverges.** A page on a foreign site before any action, a page that leaves the site of the newest validated action without a new action, and any non-http(s) page.
- **Result URL.** The owner's own query is merged into the recorded result URL only on the owner's site; a page reached on another site keeps no query.
- **Handoff of a page with a query.** Recorded results drop provider queries, so a search result page `/search?q=…` is recorded as `/search`, and the Mac presentation check compared the full URL. The client presentation now also accepts the page when it is exactly the page of the last stable observation (same page and same full URL) and its scheme, host, path and route fragment equal the recorded URL. A page that changed since is still refused.
- **Owner text.** `browser_route_diverged` now reads "The page moved to a site outside this request's target, so the task stopped there to avoid acting on the wrong page. The browser itself is working." (both for the reason code and for a settle failure carrying it). `browser_action_failed` and `browser_click_failed` say that the step on the page did not succeed, and `interaction_loop_detected` and the new `interaction_target_mismatch` have their own sentences. The model-outage sentence "模型暂时不可用" is not used for any of these.

**Wrong target and repeated click.** On Wikipedia the action step typed into `<select id="searchLanguage">` (a combobox with options) and the fill failed in the browser. On python.org the click on the search field was validated and the next step clicked it again, which ended as `browser_interaction_loop`. The fixes are structural and do not depend on a model:

- **What each control accepts.** Every snapshot control carries `accepts`, derived only from its role and whether the snapshot shows an option list under it: textbox and searchbox take `type`; a combobox with options (a native `<select>`) and a listbox with options take `select`; a combobox without options is an editable field and takes `type`; everything can be clicked. The model projection shows `accepts` for every control, the `uid` enum of `browser.type` and `browser.select` lists only fitting controls, and snapshot elements record `accepts` and `option_count`.
- **Checked before dispatch.** Runtime and ToolHub refuse an action whose control does not accept it before anything reaches the browser, with the new code `browser_action_target_mismatch` and a message that names the control, what it accepts and how to choose again. A second click on a text field whose click was already validated is refused with the same code and points to `browser.type`; a repeated click on any other control still ends as a loop. Forbidden controls (password, payment and so on) keep their terminal refusal.
- **Bounded correction.** A refusal returns to `choose_and_act` through the new frozen transition `action_target_corrected`, at most twice per run (`browserActionTargetCorrectionLimit`). The next action step is told which choice was refused and why. After the bound the run stops with `interaction_target_mismatch`. A refusal sends nothing to the page and does not count as an action.
- **What is already done.** The action stage lists the actions already completed and validated in the run (kind and control, never values) and says that a validated click on a text field means the field is focused and its next step is `browser.type`.

New plans carry the correction transition; persisted runs keep their frozen plans and keep the earlier behavior. The deterministic test model follows the projected `accepts` only after a refusal, so the end-to-end test exercises the refusal and the correction. Tests: same-site settle and route checks, cross-site route after a validated action, foreign site before any action still diverging, query-less handoff of a settled page, owner sentences, accepts on snapshot elements and in the projection, refusal of typing into an option list and of selecting in a text field, the repeated field click, typing on a site reached by a validated action, the correction bound, and an end-to-end recovery from typing into an option list. Each test fails when its fix is removed.

**Only a live run can verify**: that the real Controller snapshot of Wikipedia's language `<select>` carries its options (the `accepts` rule depends on it), the iana.org and Bing cases on the Mac against work2, how often a real model needs the correction, and that the query-less handoff matches the Controller's `page.info` page ID and URL.
