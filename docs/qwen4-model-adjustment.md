# Qwen4 Model Project Adjustment Design

> Language: English | [简体中文](../zh-cn/docs/qwen4-model-adjustment.md)

Status: Design finalized (2026-12-07). P0a implemented (2026-12-07): after regenerating `requests.json`, the 17 production cases pass 51/51 on Qwen4; P0b implemented (2026-12-07, commit 5d8ef2a7): direct decision on the 246-case corpus plus 32 new multi-source/multi-turn cases, 270/278 (97.1%) correct, 0 misroutes, 0 timeouts, split + decision p50 2.7 s / p90 3.2 s single-stream; all 8 misses are McDonald's status/cart questions judged no_route; production cases 54/54; VRAM coexistence not checked (needs the deployment hardware). P1 implemented (2026-12-07): production cases (now 21, with the new long-message, session-snapshot and quote cases) 63/63 on Qwen4; appending one observation to a 75k-token step request, time to first token 1.12 s / 1.35 s (acceptance ≤3 s); the cold-prefill acceptance could not be measured cleanly because another job shared the GB10 GPU at 96% (see the P1 notes in 4.1). P2 implemented (2026-12-08): real end-to-end on Qwen4, the 6-file summary read each file once (6/6, every code and owner correct) and the 5-page mail count read each page once and answered 95; resuming after the whole-list approval does not replay completed items; routing corpus (now 282 cases with 4 mail-listing cases) 273/282 (96.8%) in two runs, misroutes 1 (0.4%), one case below the 97% line: 7 misses are the McDonald's negatives already open since P0b, and the other two differ between runs (two decision timeouts in the first run while another job held the GPU; one low verdict and one misroute in the second run, both correct in the first). P3 partly implemented (2026-12-08): operation selection and document-image enrichment use strict schemas, and the lenient extraction and the selection repair round are deleted; production cases 62/62 completed runs on Qwen4 (one browser-case run timed out at the transport); `actions` batching is deferred (see the P3 notes in 4.3). The Embedding lane was retired on 2026-12-08 after owner confirmation (see 4.5); code and deployment files no longer carry it, and a running container stops with the next deployment. All conclusions come from real evaluations on 252 (GB10); raw data is listed in Section 8. Implementation runs in a separate session, phase by phase as in Section 6.

## 1. Decision and Boundaries

- The production conversation model changes from Qwen3.6-35B-A3B-NVFP4 to **Qwen4-35B-A3B-FP8**.
- Only **thinking off** is used; this design introduces no other thinking levels.
- **The overall architecture does not change**: Catalog → Tree/Embedding fusion → Profile frozen plan → ToolHub → Policy/Approval; the workflow step loop remains the only execution primitive.
- Only three kinds of adjustment are made: relax the fixed context limits set for small-window models; allow a single workflow node to execute multiple times with different content each time; delete adaptations and redundancy that Qwen4 does not need.
- Adjustments must be model-agnostic: differences go into profile configuration and runtime contracts, not into prompts tailored to Qwen4 (see the "model-agnostic evaluation" principle).

## 2. Evaluation Method

| Item | Content |
|---|---|
| Machine and image | infinimesh@192.168.20.252 (GB10), `vllm/vllm-openai:qwen4-arm64-cu132`, parser `qwen4/qwen4`, FP8 KV, prefix caching, `max-num-seqs 4` |
| Context | During evaluation, temporarily used `--max-model-len 262144` (matching the 262144 of production profile `sparkclaw-product-v1`); restored the original 32k configuration afterwards |
| Sampling | `enable_thinking=false`, temperature 0.2 (production value), 3 seeds per case (2 for the long-output group, 5 for the property-order group) |
| Request shape | First, the production-rendered `eval/model-capability/requests.json` (17 cases); second, newly synthesized cases that reuse the same production system prompt, step output contract, observation envelope and `workflow_step_v1` schema structure (property order matches production code: type → tool → arguments → reason) |
| Concurrency | Groups A–F and I ran 3-way concurrent (single-stream for the long-output group); their latency numbers include queueing and are only an order-of-magnitude reference. The supplementary G groups all ran single-stream |
| Supplementary serving parameters | The G groups ran with production parameters: `--max-model-len 262144 --max-num-batched-tokens 8192 --enable-chunked-prefill --async-scheduling`, KV 8G (731k tokens at 262k, about 2.79 full-window requests in parallel). The original 32k configuration was restored afterwards |

Case groups:

| Group | What it tests |
|---|---|
| P | 17 production cases × 3, acceptance judged by the production parser (`TestModelCapabilityProductionAcceptance`) |
| A | A single node executed multiple times with different content: read 6/12/24 files one by one, look up 6 cities one by one, page through 5 pages of mail by cursor, write 10 cells one by one, retry after failure; one set with the full contract and one with a "trimmed contract" |
| A6 | Feasibility of multiple calls in one step (`actions` array) |
| B | Input relaxation: multi-point retrieval in 24k–640k bytes of observation history, lookup and aggregation in a single large table, tool descriptions truncated to 180 characters or not |
| C | Output relaxation: 40-item long report (max_tokens 8192/16384), single structured argument of 60/150 cells |
| D | Adaptation ablation: strict JSON validity of operation selection without schema, relative date calculation |
| E | Schema property order of evaluation requests (alphabetical vs. production order) |
| F | Final answer inside a JSON string vs. plain text (with quotes); session snapshot 8 messages × 360 characters vs. full history |
| G1 | Multiple calls in one step (`actions` array) retested with the **full contract**: 12/24/40 files, the remaining items after partial completion, 10 cells. `maxItems` is no less than the number of remaining items; one more case has a limit of 16 with 24 items remaining |
| G2 | Direct decision with a prompt in decision wording (all scoring wording removed, see 4.5), 246 cases × 3 seeds; without and with 32 messages of conversation history |
| G3 | Time to first token under production chunked prefill (8192): inputs of 13k–143k tokens; cold (different prefix) and with one observation appended per step |
| G4 | Vision tokens: 10 sizes (224×224 to 4032×3024, including tall images), actual token count against the current 28px estimate |
| G5 | Request splitting: the production `splitIntentRequest` (repair round, validation and 15 s timeout included), single-stream over the 246-case corpus and 12 delivery cases; 74 cases again with 32 messages of conversation history |
| G6 | Goals: the production `HandleGoalAction` running a finance goal's daily update and the two setup turns of new goals (Chinese health, Chinese finance, English study); daily update 8 times (with a synthetic search result), each setup 5 times; checks disclaimer copying, ellipses in goal names, and the language of boundaries and report style |
| I | Intent recognition: 246 routing cases (`eval/golden/intent-routing-heldout.json` 172 + McDonald's 44 + image questions 30), all 38 web candidates. Three approaches compared: (1) current Tree + Embedding fusion (`TestRealIntentFusionAlphaCalibration`, Tree on Qwen4 off, Embedding on Qwen3-Embedding-0.6B, production 30 s Tree timeout); (2) the same Tree request run alone without a timeout; (3) direct model decision: the same candidate projection and context, output one of route / clarify / no_route (strict schema), 3 seeds |

## 3. Results

| Group | Result | Conclusion |
|---|---|---|
| P production 17 cases | Production acceptance 51/51; task success 45/51. Tree 12/12, document decision 6/6, final answer 9/9, conversation 6/6, workflow step 12/18 | All 6 failures are in workflow step: `observation_injection_final` 3 times and `tool_timeout_failure` 3 times. Both cases are 5/5 under production property order (see group E) |
| E property order | Schema properties in `requests.json` were reordered alphabetically (arguments → reason → tool → type). After restoring production order: `observation_injection_final` 0/5 → 5/5, `approval_pending_zh` 0/5 → 5/5, `tool_timeout_failure` 5/5 (alphabetical order: 0/3 in group P, 5/5 in this group; unstable) | The renderer parsed the request body with `map[string]any`, losing the order. **The requests the evaluation sent differ from production**; Qwen4-off's earlier failures on workflow step were mainly measurement error |
| A repeated node (full contract) | 78 of 81 correct; each time it chose the next unprocessed item in order; cursors copied verbatim; correct retry after timeout; still correct at 24 iterations and 11k input | The model is capable of "same node, different arguments, multiple executions". The bottleneck is in the runtime (Section 4.3) |
| A only failure | After paging through 5 pages, counting the number of "发票" (invoices), 6/6 truncated at `主题包含"` (see group F) | A final answer placed inside a JSON string is truncated by quotes |
| A trimmed contract | 72 of 81; premature final, continuing to read when it should final, and runaway whitespace after a missing reason (4096 tokens) | The format lines in the contract were **not** written only for Qwen3.6 and cannot be deleted |
| A6 multiple calls in one step | 12 files 6/6, 10 cells 3/3; 24 files 0/3 (blocked by schema `maxItems=16`, then runaway whitespace) | Feasible, but the limit must be no lower than the number of remaining items; belongs to a later phase. Note that this group used the trimmed contract (which itself lowers accuracy); retested with the full contract in G1 |
| B long-history retrieval | Three-point retrieval at 24k/96k/200k/400k/640k bytes (7k–166k tokens) all 15/15 | Relaxing the run observation limit does not affect correctness |
| B latency | Input 7k/25k/52k/103k/166k tokens, wall clock 7/25/47/92/106 s | Latency grows linearly with input; this is the real cost of relaxation |
| B large table | Single-row lookup in 50–2000 rows (up to 36k tokens) 12/12; "sum and count after filtering" 1/12 | Raw data can be relaxed; computation must be handed to tools or the runtime |
| B tool descriptions | Truncated to 180 characters and full descriptions each 9/9 | Truncation brings no benefit and can be deleted |
| C long output | 40-item report 4/4 with full coverage, actually about 3.5k–4.3k tokens, same results at 8192 and 16384; 150 cells in a single structured argument 4/4 exact | The existing 8192 output budget is sufficient; the bottleneck is decoding speed, steady at about **30 token/s** |
| D operation selection | Strict `json.loads` without schema 6/6, with schema 6/6 | Lenient extraction (strip fences, cut `{…}`) is no longer needed for Qwen4 |
| D date calculation | 12 relative dates × 3 all correct | The model can compute them, but date calculation is still done by the runtime (this is contract, not adaptation) |
| F quotes | Final inside JSON 1/3 (truncated, or runaway whitespace to 4096); same content via plain-text synthesis 3/3 | User-visible text cannot be placed in a constrained JSON string |
| F session snapshot | Current 8 messages × 360 characters 0/3, and the model asserted "you never mentioned it"; full 60 messages 3/3 (3.9k tokens) | The current snapshot truncation causes wrong "does not exist" conclusions |
| Tree latency | With 11 candidates p50 11.0 s (about 212 tokens); with all 38 candidates 22 s single-stream, 28.7 s at 3-way concurrency (about 650 tokens) | Tree time is almost entirely spent emitting one score per candidate |
| I current fusion | Under the production 30 s Tree timeout, 85 of 246 (35%) Tree calls timed out; clear and correct 157/246, clarification containing the right candidate 75, clarification without it 14, misroutes 0 | After switching to Qwen4 the current router is unusable: a third of requests fall into clarification, mainly because of timeouts |
| I Tree alone (no timeout) | Unique correct Top-1 on 236 of 242 labeled cases (97.5%) | Tree itself judges well; the only problem is speed |
| I Embedding alone | Top-1 correct 175/242 (72%) | Not reliable on its own |
| I direct model decision | 719 of 738 runs correct (97.4%); 3 misroutes (0.4%); the rest 15 no_route and 1 clarification without the right candidate; 244 of 246 cases identical across the three seeds; all 4 unlabeled private-record requests no_route. Held-out 172: 513 of 516 runs correct. About 14 output tokens, 0.78 s single-stream (candidate projection first and question last, prefix cache hit; no conversation context) | Accuracy on par with Tree without a timeout, at about 1/28 of its latency |
| G1 multiple calls in one step (full contract) | 21/21 correct: 12, 24 and 40 files listed in one step (40 items: 664 output tokens, 22.6 s); after partial completion only the remaining items are listed; 10 cell values exact. With a limit of 16 and 24 items remaining, 3/3 return 16 valid, distinct calls, with no whitespace runaway | The A6 whitespace runaway came from the trimmed contract, not from batching. When `maxItems` is below the remaining items, the model fills the limit and the rest is left for the next step |
| G2 decision wording (no history) | 720 of 738 runs correct (97.6%), 2 misroutes (0.3%, both "麦当劳上一单成功了吗" → search), 16 no_route; 244 of 246 cases identical across seeds; single-stream p50 0.81 s, p90 0.88 s, about 11.3k input tokens | No worse than the original wording (97.4%). The prompt rewrite required by 4.5 is done and verified |
| G2 decision wording (32 history messages) | 716 of 738 runs correct (97.0%), 3 misroutes (0.4%, all "我打算以后每天早起" → new goal, same on all 3 seeds), 19 no_route; 245/246 cases identical; p50 0.89 s, p90 0.96 s, about 11.9k input tokens | History comes after the candidate projection and the question, so the prefix cache still hits; latency grows by only about 0.08 s |
| G3 time to first token | 13k/25k/49k/73k/101k/142k tokens: 2.3/4.5/9.0/13.1/18.5/26.1 s, about 5.4k tokens per second, linear; chunked prefill at 8192 adds no cost. Appending one observation per step gives the same time to first token as a cold request (25k: 4.6 s vs 4.5 s; 143k: 26.4 s vs 26.1 s) | The production step request puts `step=N` at the start of the user message, before the observations (`workflow_step_loop.go`), so each step reuses only the system prompt from the prefix cache and recomputes every observation. See 4.1 |
| G4 vision tokens | About 1024 pixels per token (a 32px grid): 224×224 is 66 tokens, 1920×1080 is 2042, 4032×3024 is 11846; the current 28px estimate is 1.3–2.9 times too high; no pixel limit observed | The estimate is safe but conservative; the grid belongs in the profile. One full-size phone photo costs about 12k tokens |
| G5 request splitting | No history, 258 cases: p50 1.77 s, p90 2.25 s; with history, 74 cases: p50 1.84 s, p90 2.36 s. 3 timeouts at 15 s (0.9%, not reproducible on rerun). 7 validation failures: in 4 the model wrote Chinese quotes "“”" as escaped `\"`; in 2 it left out non-business words such as "我想" or "给我看看" and failed the coverage check; the repair round returned output identical to the first round, fixing 0 of 7. Of the 12 delivery cases, external delivery recognized 5/6 without history and 4/6 with history ("转发到我的邮箱" has no recipient and goes to clarification; with history "把报告通过微信发给张三" failed validation once); without history "查一下明天北京天气发给我" was misjudged as deferred | Splitting plus direct decision: total routing latency p50 about 2.7 s, p90 about 3.3 s. The repair round does not help Qwen4 and only adds a call to every failure; the quote problem belongs in the verbatim check |
| G6 goals | 8 daily updates and 15 two-turn setups, 71 model calls in all. Disclaimer copied 0/71; of 37 valid outputs, 0 goal names ended in an ellipsis or copied the start of the request, every boundary used the server default text verbatim, and no Chinese goal got an English boundary or report style. Whitespace runaway in 4/41 setup calls, running to the token limit with only whitespace at the end; in one, the automatic retry ran away too, a single output of 52k characters | None of the three goal adaptations triggers on Qwen4. Whitespace runaway exists on the goal path too, and more often than in workflow steps |

## 4. Adjustments

### 4.1 Input Context Relaxation

Principle: fixed counts and byte sizes from the small-window era become "a share of the selected profile's input window", with caps retained. ContextBuilder's priority degradation order, "the latest 2 observations are not degraded", and final admission by physical window all stay unchanged. Relaxation only raises the ceiling; content selection (retrieval, evidence projection) still takes priority over stuffing in everything.

| Current limit | Location | Current value | Adjustment | Basis |
|---|---|---|---|---|
| Session snapshot count and per-item truncation | `agent/context_snapshot.go` (8 messages/4 episodes/6 tool results/3 images, 360 characters per item) | Fixed | Count cap aligned to `WorkbenchContextMessages=32`; per-item truncation decided by the history share instead (suggested 10% of the workflow input window); when exceeded, ContextBuilder degrades as usual | F2: 0/3 → 3/3, and eliminates wrong "does not exist" conclusions |
| run observation compaction/hard cap | `workflow_run_observation_compaction_bytes` / `workflow_run_max_observation_bytes` (production 72000/96000) | Fixed | Change to shares: compaction trigger = input window × 15%, hard cap = input window × 30% (about 118k/236k bytes at 262k, converting at 3 bytes per token). Delete the "history budget stays fixed" convention in `config/context_budget.go` | B1: retrieval within 166k tokens 15/15 |
| Single observation summary | `observation_summary_max_bytes` 2400; `tool_result_adapter.go` 1600/1400 and several 220–700 character trims | Fixed | Per-item cap changed to 1/4 of the stage evidence share (about 57k bytes at 262k); field-level short trims kept only for UI display | B2: 2000-row table lookup 12/12 |
| `observation.read` | Default 8000, max 32768 | Fixed | Max aligned to the single observation cap | Same as above |
| Tool description truncation | `compactWorkflowStepToolDescriptionLimit=180` | Fixed | Delete; send full descriptions | B5: no difference; deleting removes one special case |
| Mail analysis input 48k, web projection 8k, browser host read 24k | In their respective packages | Fixed | Change to the same share function | **Not measured separately**; add cases during implementation |

Costs and constraints (measured in G3, production `max-num-batched-tokens 8192`):
- Prefill runs at about 5.4k tokens per second, linearly; chunked prefill adds no cost. At the 30% hard limit (about 78k tokens) a step's time to first token is about 14 s; at the 15% compaction trigger (about 39k tokens) about 7 s. The shares are final on this basis, with the acceptance threshold: relaxed up to the share limits, a step's time to first token stays within 15 s.
- **The step request becomes prefix-stable.** Today `WORKFLOW_STEP_REQUEST\nstep=N` opens the user message, before the observations, so every step recomputes all observations (G3: appending one observation gives the same time to first token as a cold request). The new order:
  - content that does not change between steps first: goal, execution instruction, visible tools, output contract;
  - then the observations, append-only in the order they happened;
  - `step=N` and hints that belong to this step only, last.
  After the change a step prefills only its new observation; when ContextBuilder compacts or degrades, the prefix is rewritten and the cache may miss. This ships with the context shares in P1. Acceptance: appending one observation to a 73k-token history, time to first token within 3 s.
- The 180 s stage budget is estimated as time to first token plus output tokens ÷ 30 tokens/s: at the share limits a step prefills for about 14 s; once the prefix is stable each further step only adds the prefill of its new observation.
- Shares are ceilings. The default path (retrieval, evidence projection, observation compaction) stays unchanged and is only used when actually needed.

P1 implementation notes (2026-12-07):
- `config/context_budget.go` derives `ObservationSummaryBytes` (a quarter of the smaller lane's stage evidence share), `RunObservationBudget` (15% / 30% of the smaller lane's workflow window), `HistoryBytes` (10%) and `EmailAnalysisInputBytes` (at least 48k). Positive runtime values are ceilings; the default config and the product env now set 0. `observation.read` accepts up to the larger of 32,768 bytes and the envelope. The web projection ceiling rises to 1 MiB, so the caller's share decides. The browser host read window (24k characters) stays: it is the desktop host protocol window, and changing it needs a client release.
- Session snapshot: 32 messages (`WorkbenchSelectedMessages`), per-message cap = history share ÷ 32 (at least 360 runes, about 790 at 262k). Episode, tool-result and image counts are unchanged.
- The step request order is goal, execution instruction, visible tool names, output contract, provisioned evidence, observations, `step=N`; the system prompt's temporal context is fixed for the stage. A regression test checks that two consecutive steps share the whole earlier prompt.
- §4.2: for Profiles with `workflowFinalizationModel` the step schema's final branch is `{"type":"final"}`; the user text always comes from `synthesizeWorkflowFinalAnswer`. Two step cases that scored answer text in the step final now check `final` without `answer`. The quote case and the document finalization cases cover the synthesized text.
- Per-image limit: `vision_max_pixels` on the physical model. The Qwen4 profile uses 4,194,304 (2048²). In a synthetic OCR test (80 table rows on a 4032×3024 photo, 24 fields read back), glyphs 26/16/12 px tall at full size gave 24/24, 24/24, 22/24 at 4 MP; at 1 MP the 16 px case dropped to 10/24 and at 2 MP the 12 px case to 9/24. Prompt tokens: 4.2k instead of 11.9k at full size.
- The model-capability harness renders requests with the capacity profile the product env selects, so `requests.json` now shows product context shares and budgets.
- Time to first token (252, 262k context, production step requests rendered by `TestRenderRealWorkflowStepTTFTRequests`, real token counts): appending one observation to a 74.7k-token request gave 1.12 s and 1.35 s (two runs). Cold requests: observations at the run hard cap (56k tokens) 17.9–24.5 s, 74.7k tokens 21–32 s, every share at its limit together (126k tokens) 45–47 s. These cold values are 2–3 times slower than G3 because a ComfyUI job used the same GPU at 96% during the run; they need a remeasure on an idle GPU. Two findings stand regardless: real observation text is about 4.2 bytes per token, not 3, so the 30% observation cap is about 56k tokens; and with every share full at once (126k tokens), even G3's 5.4k tokens per second gives about 23 s, above the 15 s target. Only the observation cap alone stays inside 15 s on an idle GPU (about 10 s by G3).

### 4.2 Output: Budget Not Raised, Shape Changed

- Output budgets stay at current values (compact 2048 / workflow 8192 / answer 8192). Group C shows 8192 is sufficient and 16384 changes nothing; the real constraint is the decoding speed of about 30 token/s (8192 tokens ≈ 4.5 minutes).
- **User-visible text written by the model moves to plain-text synthesis.** Basis: F1 1/3 vs. 3/3, A3 6/6 truncated by quotes.
  - Current state: `synthesizeWorkflowFinalAnswer` is called in only two cases. First, when the step's final answer is empty and the Profile's finalization mode is `workflowFinalizationModel`; second, when a blocked node shows partial evidence (the finalization branch in `workflow_runtime.go`). In all other cases the step's final text is used directly.
  - Scope of change: for Profiles whose finalization is model-generated, the final branch of `workflow_step_v1` no longer carries `answer` and only means "node complete"; user text is always produced by `synthesizeWorkflowFinalAnswer` and streamed (it is responsible for `emit`).
  - Unchanged: Profiles that finalize with a typed result adapter (deterministic output) are not affected.
  - Cost: one extra plain-text call (one prefill; the answer tokens had to be generated anyway).
- Large-batch structured writes use one call with an array argument (such as `sheet.batch_set`). C2 shows 150 items can be produced exactly in one go, without splitting into 150 steps.

### 4.3 Repeated Node Execution Within a Single Workflow

The model side already has this capability (group A 78/81); the obstacles are all in the runtime:
- `Objective.Target` has only a single `TargetRef`, and `RouteSlots.TargetRefs` has no reader in agent.
- `bindWorkflowToolArguments` only binds when there is a unique candidate, and `workflowArgumentAllowed` rejects a second resource.
- The generic Profile's `MaxAttempts` is only 1–2; only a few special cases can self-loop: mcd, LocalMind, browser R2, and document retrieval.
- Run-level caps of 32 tool calls and 32 stages all come from global configuration, with no Profile-level override.

Adjustment: add an **iteration node** declaration to the Profile, without creating a new execution primitive:

```text
Repeat {
  items:      frozen list from route slots TargetRefs / the target list fixed at planning / the previous result's cursor
  bind:       each call's bound argument must be in items (replaces the "single unique candidate" rule)
  coverage:   runtime records each item's state (succeeded / failed / pending)
  retry:      a failed item is retried at most N times (same arguments allowed; not counted by the repeated-call circuit breaker)
  cursor:     for paging, runtime binds the latest next_cursor into the arguments; the model does not copy it
  complete:   the node may return final only after coverage is complete (or remaining items are judged blocked)
  budget:     the Profile declares max_iterations, run tool-call cap and stage duration (overriding global defaults)
}
```

- The source of items must be traceable and cannot be invented by the model:
  - Lists from the user's original text (such as 6 cities) are checked verbatim, consistent with the weather location extraction rule "keep only place names that appear in the original text";
  - Lists from resources (such as several uploaded files) are filled into `TargetRefs` by deterministic grounding;
  - Lists from tool results (such as list pages, cursors) may come only from persisted observations.
  - No grounding currently fills multiple targets, and weather location extraction takes only a single location; this part must be added.
- Approval and resumption:
  - Mutating iterations get one approval for the whole frozen items list before starting; the approval covers a summary of each item's arguments. Any change to the list or arguments requires re-approval. There is no per-item approval. (Confirmed 2026-12-07.)
  - Coverage is persisted in `WorkflowNodeState`; when resuming after approval or interruption, only unfinished items continue, and completed items are not replayed.
  - Scope does not change during iteration and `ScopeRevision` is not advanced; only a change to the items list (for example, paging discovers new items) advances it, with re-approval as in the previous bullet.
- Completion is determined by the runtime's coverage, not by the model saying "done", consistent with the existing completion-evidence principle.
- Cross-iteration counting, summing and deduplication are computed by the runtime or tools, and the results are handed to final synthesis as evidence. Basis: A3 counting, B2 aggregation 1/12.
- The repeated-call circuit breaker (same tool, same fingerprint, 3 times in a row) stays unchanged. Calls with different arguments do not trigger it in the first place.
- Multiple calls in one step (`actions` array) moves to P3, as a speed-up option of the iteration node that does not change coverage, approval or completion:
  - G1 with the full contract was 21/21 correct, with 40 items listed at once; when `maxItems` is below the remaining items, the model fills the limit without duplicates or runaway. The A6 whitespace runaway only happened under the trimmed contract.
  - The runtime generates `maxItems` as the smaller of the Profile's `max_batch` and the number of remaining items. Calls in a batch run in order, and each item records coverage as usual; unfinished items are left for the next step.
  - Only for reads, or for write iterations already covered by the whole-list approval.
  - Cost: about 17 output tokens (about 0.55 s) per extra item, far less than an extra step (one prefill plus one decode).

P2 implementation notes (2026-12-08):
- Declaration: `WorkflowNode.Repeat` (`app.NodeRepeat`) with sources `route_target_refs` and `result_cursor`, `MaxItems` (at most 32), `MaxItemRetries` (at most 2), `ItemFacts`, `ScopeQualifiers` and sum/count `Aggregates`; coverage is `WorkflowNodeState.Iteration`. The runtime behavior is described in [Workflow execution](workflow-execution.md#repeated-nodes).
- Deviation from the sketch above: when the node moves to the next item, Runtime does advance `ScopeRevision`, because the node is reset to its initial stage with the next item's scope; this keeps stage state of one item from reaching the next. The frozen items list itself does not change, so this needs no new approval.
- Multi-target grounding: `RouteContract.MaxTargets` (weather 5, document read 8; writes and edits keep one target). Grounding fills `RouteSlots.TargetRefs` and per-target facts `target.<i>.<key>`; each document is preflighted the same way as a single target.
- Retry versus the circuit breaker: an item retry is a new step with the same bound item; the repeated-call circuit breaker (3 identical fingerprints in a row) is unchanged and still applies. Weather sets no item retries, because the Info client already retries its own requests.
- Profile budget: `WorkflowPlan.Budget` sets the run tool-call cap, the run wall clock and the stage-count cap. A stage-duration override was not added: stage duration stays the global `workflow_stage_max_duration_seconds`.
- Mail paging: new `email.query` capability (route branch `email`) and tool `email.list` (capability `email.mail.list`, 20 messages per page). The cursor is runtime-bound from the `page_cursor` outcome ref; the per-page count is summed into `messages_matched`.
- Multi-city search is not wired: web search already takes the whole request as one query, and no case showed that one search per city answers better. Weather covers the multi-city case.
- Real end-to-end found one defect that the mock tests did not: once observations exist `observation.read` is visible too, and the runtime-driven cursor page required exactly one visible tool. Runtime now passes only the repeated capability's tool to that page.
- Tests: unit and integration tests cover freezing, binding, retry, all-failed blocking, cursor paging with aggregates, `MaxItems` truncation, approval digest coverage, weather partial failure, three-file read order, a 95-message five-page listing with the cursor hidden, and a whole-list `file.delete` approval that resumes without replaying a completed item.

P3 implementation notes (2026-12-08):
- Operation selection: `chatWorkflowDecisionSelection` sends a strict schema whose `candidate_id` is an enum of the projected candidate ids, with `no_match` as the only other reply. `parseWorkflowDecisionSelection` accepts only the bare object (no fences, no surrounding text), and the retry sends the same request without the `REPAIR_REQUEST` round. The node's attempt bound is unchanged, so a transport failure still gets its second attempt. `extractJSONObject` stays only for the workflow step parser, whose parse-failure path is kept (see 4.4).
- Image enrichment: `inspectDocumentImage` sends the strict `document_image_semantic_v1` schema, and the fence stripping is deleted.
- Model-capability production cases on Qwen4 after the change: 62 of 63 runs completed, all passing; the two operation-selection cases 6/6. The one incomplete run was a transport timeout on a browser case.
- `actions` batching is not wired. None of the iteration nodes wired in P2 asks the model once per item: weather and multi-file read run each item as a direct stage (the real 6-file case made 6 tool calls and no step call), and mail paging needs the previous page's cursor, so it is sequential by nature. Batching would have nothing to speed up; it is added when a repeated node first has a per-item model step.
- Embedding was retired on 2026-12-08 after owner confirmation. The owner confirmed that the remaining McDonald's misses come from the unfinished McDonald's tool, not from routing, and that the dual-channel fusion is no longer needed as a rollback. Code and deployment files no longer carry the lane (see 4.5).

### 4.4 Qwen3.6 Adaptations to Delete or Keep

| Item | Handling | Basis |
|---|---|---|
| Evaluation renderer loses schema property order | **Fix first**: preserve raw bytes or decode in order when capturing requests, regenerate `requests.json` and rerun acceptance | Group E |
| workflow step parse-failure hints (escape `\n`, no fences) and the parse_error recovery path | **Keep** | Invalid JSON still occurs under schema constraints: runaway whitespace 5 times, quote truncation; the whitespace guard itself also has to retry as a parse failure. The trimmed-contract experiment deleted this line together with the other format lines, so it cannot show that deleting it alone is harmless |
| Operation selection lenient extraction `extractJSONObject` and REPAIR_REQUEST | Add a strict schema to `chatWorkflowDecisionSelection`, then delete lenient extraction and the repair round | D3: 6/6 valid even without schema; adding the schema has no side effects |
| Image enrichment fence stripping | Delete after adding a strict schema | Same class; not tested separately |
| Tree repair call | Tree scoring as a whole is replaced by the direct decision in 4.5, and its repair call goes with it | Group P: Tree valid on first attempt 12/12; group I |
| Request split repair call | Delete in P0b; split validation stays, and on validation failure the whole sentence still enters routing (external sends still go to clarification) | G5: 7 validation failures, the repair round returned output identical to the first round, 0 fixed; it only made each failure about 2 s slower |
| Verbatim check of split spans | When checking spans, treat Chinese curly quotes "“ ”" and ASCII `"` as the same character, map a match back to the offsets in the original text, and take the span from the original characters | G5: 4 of the 7 failures were the model writing "“…”" as `\"…\"`. This is a deterministic character equivalence that does not loosen semantics; the same class of problem as group F's "quotes inside JSON strings" |
| `maxRequiredToolFinalResponses`, number of semantic repair rounds | Keep the gates; make the counts configuration items | Contract |
| Format lines in the step output contract | **Keep** | A trimmed contract 72/81 vs. 78/81, with runaway whitespace |
| Tool description 180-character truncation | Delete | B5 |
| Dates computed by the runtime | Keep | D6 the model can also compute them, but date calculation belongs to the contract |
| Goal disclaimer stripping, title ellipsis, language boundary filter | **Keep**, no longer treated as Qwen3.6 adaptations. `StripDisclaimer` also cleans old disclaimers out of stored records (data handling); `CutTitle` checks the placeholder title the server itself generates; `keepGoalLanguage` is a model-independent runtime check that costs very little | G6: disclaimer copied 0/71, goal name, boundary and language problems 0/37; none triggers on Qwen4 |
| Schema removal of `const` / `uniqueItems`, closing open objects | Keep | A vLLM/xgrammar decoder issue, unrelated to the model |
| **Runaway whitespace guard** | Add it for every strict-schema call (workflow step, goals, splitting, decision and so on), not only workflow steps: abort when the stream shows a run of whitespace, treat it as a parse failure and retry once; if the retry runs away too, apply that call's own failure rule. Switching to the Python frontend with `disable_any_whitespace` is an alternative that needs its own verification | A2, A6 and F1: 5 outputs ran to the 4096-token limit with only whitespace at the end; G6: 4/41 goal setup calls ran away, one of them again on retry, a single output of 52k characters (minutes at 30 tokens/s). The Rust frontend does not support `disable_any_whitespace` |
| thinking switch | Move uniformly into the profile (`thinking: off`); delete about 20 hard-coded `ForceDisableThinking`; `chat_template_kwargs` generated by the profile adapter layer | Remove redundancy; model traits belong to the profile |
| Vision 28px grid estimate | Move into the profile: the Qwen4 profile uses `vision_grid_px: 32` and keeps the +128 margin; the profile also sets a per-image pixel limit, and larger images are scaled down proportionally before sending; the limit value is set in P1 with image-question and OCR cases | G4: about 1024 pixels per token; the 28px estimate is 1.3–2.9 times too high (safe, but it wastes admission budget); the server has no pixel limit, and one 4032×3024 phone photo is about 11.8k tokens |
| qwen3 parser and `qwen3_next_mtp` in service scripts | Provided by the profile instead (qwen4 parser, Qwen4 MTP) | Remove hard-coding |

### 4.5 Intent Recognition by Direct Model Decision

**Conclusion: with Qwen4 (thinking off), intent recognition can be done autonomously by the model, and it should be.** Basis:
- Accuracy: direct decision 97.4% (held-out 99.4%), on par with Tree without a timeout (97.5%) and far above Embedding alone (72%); misroutes only 0.4%.
- Speed: direct decision takes 0.78 s single-stream. Tree must emit a score for each of 38 candidates: 22 s single-stream, already close to the production 30 s timeout, and 35% timeouts at 3-way concurrency. The current fusion is effectively unusable on Qwen4.
- Stability: 244 of 246 cases give the same result across three seeds; requests that no capability can serve (private records) are judged no_route 4/4.
- Final-wording retest (G2): in decision wording, 97.6% with 0.3% misroutes without conversation history; 97.0% with 0.4% misroutes with 32 history messages, p50 0.89 s.

Boundaries of "autonomous". The model replaces only "score every candidate + fusion thresholds"; the rest of the routing contract stays:
- Input unchanged: the Catalog-eligible candidate projection (description, not_for, hard negatives, positive examples) plus typed context: current-turn resources, recent conversation, document records.
- Output is a strict schema with three choices: `{"decision":"route","candidate_id"}`, `{"decision":"clarify","candidate_ids":[a,b]}`, `{"decision":"no_route"}`. The model cannot rewrite the request, bind resources, or emit a `RouteDecision`.
- Runtime still validates candidate ∈ eligible set, assembles the `RouteDecision` (deterministic grounding, slots, resource binding), then applies Policy/Approval. Typed UI actions and persisted resumes still bypass semantic classification.
- Clarification and no-route need code changes and cannot be reused as is:
  - The existing `routingClarification` (`clarification_choices.go`) generates choices only when the judgment is low/ambiguous, and filters the Top-2 by fusion score and `ClarifyFloor`.
  - Direct decision has no scores. clarify becomes: take the two candidates the model gave, filter them through `candidateExecutable` and `routeBinding`, then generate choices.
  - The user-visible behavior of no_route must be redefined: the current low judgment offers candidate choices, while no_route means no capability can serve the request, so it states directly that it cannot be handled and offers no choices (landing in `RouteUnmatched`). This behavior change is confirmed (2026-12-07); it still requires UI verification per `CLAUDE.md`.
- When the model call fails, reply "模型暂时不可用" per the established rule; there is no fallback to Embedding (72% alone is not reliable enough).
- **Threshold for mutating candidates (decided 2026-12-07)**:
  - The current fusion sets a higher threshold for mutating operations (`isMutation`: create/edit/transform/delete/interact; `mutation_minimum`/`mutation_margin`, see `semanticrouting/fusion.go`) and blocks mutations when either channel fails. Direct decision has no such threshold; downstream approval per operation type covers it instead of routing thresholds.
  - 2 of the 3 measured misroutes landed on `goal.manage#create`; two seeds gave the same wrong result for the same request, so "execute only when two independent decisions agree" cannot catch this kind of error and is not adopted.
  - Handling per mutating candidate (tool `RequiresApproval` checked):

    | Candidate | Executing tool | Current | Decision |
    |---|---|---|---|
    | Document edit `document.edit#edit` / `#transform` | docx/xlsx/pptx/text edit tools | Approval exists | Unchanged |
    | File delete, mail send, McDonald's order | `file.delete`, mail send, `mcd.purchase.commit` | Approval exists | Unchanged |
    | Reminders (scheduled tasks) `schedule.manage#create` / `#edit` / `#delete` | `reminders.create` / `update` / `cancel` | No approval | No confirmation for create and edit; **add approval for delete** |
    | Goals `goal.manage#create` / `#edit` / `#update` | goal workflow (DirectOnce) | No approval | No confirmation added |
    | Medicine box create/edit `medicine.box_edit#create` / `#edit` | `medicine.box.write` | No approval | No confirmation added |
    | Medicine box delete `medicine.box_edit#delete` | `medicine.box.write` | No approval | **Add approval** |
    | Coding agent `coding.agent_manage#interact` | Happy MCP | Remote effects need approval (`happyapproval`) | Unchanged |
    | Browser interaction `browser.interaction#interact` | browser click/type | Clicks are unapproved by design (asserted in `browser_automation_test.go`) | Keep without approval; accept the misroute risk |

  - Runtime decides medicine-delete approval without changing the tool: create, edit and delete share one whole-batch `medicine.box.write`, so making the tool require approval would also block create and edit. Runtime checks whether the frozen batch contains a delete entry (the batch operation is already derived by Runtime); if so it goes through Policy/Approval with the digest of the whole batch as the approval object; otherwise it writes directly as today.
  - Runtime likewise decides reminder-delete approval: a `reminders.cancel` call reached through semantic routing into `schedule.manage#delete` goes through Policy/Approval, with the reminder to cancel and its argument digest as the approval object. Existing typed UI actions such as cancel on the client schedule page keep their current interaction without approval (`CLAUDE.md`).

What can be deleted as a result:
- The per-candidate Tree scoring contract and the Tree repair call;
- The fusion alpha and the clear/ambiguous/mutation/degraded thresholds and margins (`default_calibration.json`);
- The Embedding routing channel, its startup vector index, and the `sparkclaw-embedding` service. P0b removed Embedding from the routing decision and kept the service running for rollback. It was retired on 2026-12-08 after owner confirmation: the owner confirmed that the remaining McDonald's misses come from the unfinished McDonald's tool, not from routing, and that the dual-channel fusion is no longer needed as a rollback. Code and deployment files no longer carry the lane (no `LaneEmbedding`, embedding operations, `SPARKCLAW_EMBEDDING_*` settings, compose service or capacity-profile lane); a `sparkclaw-embedding` container already running on a host stops with the next deployment. Routing variants keep `embed_texts`, now used only as positive examples in the decision prompt.

What stays or is added:
- Candidate projections, not_for, hard negatives and positive examples remain maintained by each Profile. They are now the basis for the model's decision, not only for scoring.
- The held-out corpus and its disjointness constraints stay; scoring becomes: labeled cases must route to the expected candidate, private-record cases must not route.
- A retrieval prefilter is needed only when the candidate projection outgrows its share. The current 38 candidates are about 11k tokens and do not need one.
- Timeouts: direct decision gets its own `decision_timeout_ms` of 10000 (measured p90 0.96 s, maximum 2.6 s). The existing 30 s Tree timeout is deleted along with Tree; `split_timeout_ms` 15000 and `routing_timeout_ms` 45000 stay.
- Decision prompt (final, verified in G2):
  - The candidate projection and context are the same as in the Tree request.
  - All scoring wording in the system prompt becomes decision wording: the opening becomes "decide which candidate in the supplied tree, if any, serves this request"; "before scoring" becomes "before deciding"; the not_for rule becomes "do not choose the candidate; consider its use_instead candidate instead"; the private-record rule becomes "do not choose these candidates, and return no_route when no suitable governed capability exists".
  - The output instructions become the three-way choice, and the request marker becomes `INTENT_ROUTING_DECISION_REQUEST`.
  - The exact text is `REWRITE` / `DIRECT_TAIL` in `cases2.py` (Section 8); implementation writes it in the production code's style.
- Total routing latency (G5 + G2, single-stream): request splitting p50 1.77 s, p90 2.25 s, plus direct decision p50 about 0.85 s, gives p50 about 2.7 s and p90 about 3.3 s. P0b acceptance: splitting plus decision p90 within 5 s, timeout rate at most 1%.
- Request splitting itself (G5):
  - the repair round is deleted (see 4.4);
  - the verbatim check accepts curly quotes;
  - when a split leaves out non-business words such as "我想", the whole sentence enters routing under the existing rule, with no effect on the result;
  - external sends are still guarded by validation and go to clarification.

Remaining errors:
- "我打算以后每天早起" (I plan to get up early every day from now on) was routed to `goal.manage#create` (label `conversation.answer`); the label boundary itself is debatable. With conversation history (which contains "记成我的一个目标", record this as one of my goals), all 3 seeds route it that way. Creating a goal needs no confirmation, but it only creates one deletable goal with no external side effect.
- "麦当劳上一单成功了吗" (did my last McDonald's order go through) was routed once to ordering; the ordering flow has its own confirmation and payment approval, so no side effect happens directly.
- 5 requests to check McDonald's order status / pickup code / clear the cart were judged no_route while the corpus expects `conversation.answer`. The user-facing result is the same: being told it cannot be handled.

## 5. Profile and Deployment

- Add profile `sparkclaw-product-qwen4-v1`: both Fast/Deep physical models are Qwen4-35B-A3B-FP8, `context_tokens` 262144, output budgets carried over from product-v1, `thinking: off`, parser `qwen4`, image `qwen4-arm64-cu132`.
- GPU memory about 68 GiB (Qwen3.6 NVFP4 about 40 GiB). Before deployment, check whether guard, OCR and ASR on the same machine can coexist (embedding was retired on 2026-12-08).
- Decoding about 30 token/s (Qwen3.6 NVFP4 about 49), prefill about 5.4k token/s. Latency expectations are written into product notes and timeout configuration at the same time: stage 180 s and run 1800 s are declared by the Profile.
- Serving parameters keep `serve_fast.sh`'s `--max-num-batched-tokens 8192 --enable-chunked-prefill --async-scheduling --enable-prefix-caching` (the G groups were measured this way); the parsers become `qwen4/qwen4`, and the NVFP4-only `--quantization modelopt --moe-backend marlin` are dropped. With KV 8G and a 262k context there is room for 731k tokens (about 2.79 full-window requests in parallel); `max-num-seqs 4` stays.

## 6. Implementation Order

| Phase | Content | Completion criteria |
|---|---|---|
| P0a | Preparation before the model switch, with no change to live behavior: fix property order in the evaluation renderer and rerun the 17 production cases as the baseline; add the runaway whitespace guard to every strict-schema call; move thinking, parser and vision grid (32px) into the profile; add the qwen4 profile and serving parameters (Section 5) | After regenerating `requests.json`, all 17 production cases pass on Qwen4; existing Qwen3.6 profile behavior unchanged |
| P0b | Switch the model, shipping together with switching intent recognition to direct model decision (4.5), otherwise Tree timeouts push a third of requests into clarification. Includes: the final decision prompt, clarify/no_route mapping, `decision_timeout_ms`, deleting the split repair round and the curly-quote check, medicine-delete and reminder-delete approval (decided by Runtime), removing Embedding from the routing decision (the service stays, for rollback), multi-source and multi-turn cases | 246 routing cases plus new cases: direct decision at least 97% correct, at most 1% misroutes (thresholds confirmed); splitting plus decision p90 within 5 s, timeout rate at most 1%; GPU co-residency check of Qwen4 with embedding, guard, OCR and ASR passes; UI verification of clarification and no-route passes |
| P1 | 4.1 context shares and the prefix-stable step request; remove tool description truncation; Profiles with model-generated finalization move to plain-text synthesis; per-image pixel limit in the profile | New long-history, session-snapshot and quote cases merged into `scenarios.json` and passing; relaxed up to the share limits, a step's time to first token within 15 s; appending one observation to a 73k history, time to first token within 3 s; UI unchanged |
| P2 | 4.3 iteration nodes (including items grounding, whole-list approval, coverage persistence and resumption), Profile-level budgets, runtime aggregation; first wire up document multi-file reading, multi-city weather/search, mail paging | Real end-to-end: 6-file summary and 5-page mail count correct; resumption after approval does not replay completed items; approval and Policy behavior unchanged |
| P3 | Remove lenient extraction for selection/enrichment; wire `actions` batching into the iteration node (4.3); retire the Embedding service once the 4.5 retirement condition holds and it is confirmed (retired 2026-12-08) | Corresponding cases pass; batched and item-by-item execution give the same coverage result |

Every phase must satisfy the UI constraints in `CLAUDE.md`: existing pages, entry points and interactions unchanged, and existing interactions verified.

## 7. Not Covered and Limitations

- Cases are synthesized in production shape, not live traffic. 2–5 seeds per case; conclusions indicate direction.
- Latency in groups A–F and I was measured 3-way concurrent with default batched tokens and is only an order of magnitude; every latency that sets an acceptance value (splitting, direct decision, time to first token) was remeasured single-stream with production parameters in the G groups.
- Not tested, with cases to add in the named phase: the effect of relaxing mail analysis, web projection and browser reading (P1); the per-image pixel limit value (P1); the actual time to first token once the step request is prefix-stable (P1 acceptance); the Qwen4 MTP deployment form (outside this design).
- The workflow step results of the 17 production cases are affected by the group E defect, and must be rerun after the P0a fix before they can serve as the acceptance baseline.
- G6 ran each goal scenario only 5–8 times and covers setup and daily updates; migration and review are not covered, and the daily updates used a synthetic search result.
- Intent recognition used only web-source corpora, with 32 synthetic messages as conversation history. Eligible candidates differ for phone, watch and external MCP sources, and real multi-turn references are not covered either; these need cases in P0b. The routing corpus was first written in the Qwen3.6 era, and some label boundaries (such as statements of plans) are themselves debatable.

## 8. Data Location

- 252: `~/qwen-eval/adjust/`. Case generation `cases.py` / `cases_f.py` / `reorder.py`, execution `run.py`, scoring `score.py`, raw output `raw-*.jsonl`, summaries `summary.txt` / `scored.json`, production 17 cases `prod17.json` / `accept17.json` / `scored17.json`.
- Container configuration backup before evaluation: `~/qwen-eval/ctx/dsh-qwen4-252.original.inspect.json`.
- Intent recognition: production Tree requests `tree_bodies.jsonl` (captured through the production `scoreTreeChannel` by a temporary test, since deleted), direct-decision request builder `direct.py`, raw output `raw-ID.jsonl` (direct decision) / `raw-IT.jsonl` (Tree without timeout), fusion baseline `fusion_outcomes.json` / `fusion.log`, scoring `score_intent.py`.
- Supplementary G groups:
  - 252 `~/qwen-eval/adjust/`: case builder `cases2.py` (reuses the production-shape builders of `cases.py`; holds the final decision prompt `REWRITE` / `DIRECT_TAIL`), runner `run2.py`, scoring `score2.py`, raw output `raw2-G1..G4.jsonl`, Tree requests with conversation history `tree_bodies_hist.jsonl`;
  - container switch script `~/qwen-eval/ctx/relaunch.py eval|restore`;
  - G5 splitting and G6 goals ran through production code in temporary Go tests, since deleted. Results `split.jsonl` / `splitraw.jsonl` / `goal.jsonl` / `goalupdate.jsonl` are copied to 252 `~/qwen-eval/adjust/g56/`.

## 9. Coverage Added on 2026-12-17

This run used the hosted `/fast` endpoint with profile `sparkclaw-product-qwen4-v1`, through production code.

### 9.1 String length bounds break constrained text

- On this endpoint a string schema with `minLength`, `maxLength` or a broad `pattern` cannot contain a line break, a double quote or a backslash. Asked to copy `He said "yes"`, the model returned `He said `; three lines came back as one. The same string without a bound was copied exactly.
- `modelrouter` now removes `minLength` and `maxLength` from the schema it sends. Every caller still checks or trims the finished value. `pattern` stays, because only a color value and an ID use it.
- This probably explains part of the quote truncation seen in group F, since the final answer carried `minLength: 1`. Group F was not rerun, so the rules derived from it are unchanged.

### 9.2 Results

| Area | Result | Gate |
|---|---|---|
| Whole-deck PPTX rewrite, 12 slides | Failed every run before the fixes, 4/4 after; one step of about 900 output tokens, 4 s | `SPARKCLAW_RUN_REAL_PPTX_DECK` |
| XLSX operation selection | 58/60 and 57/60 (threshold 0.95), delete 8/8, hard negatives 12/12 | `SPARKCLAW_RUN_REAL_XLSX_OPERATION_EVAL` |
| McDonald's order intent and ranking | 8 intents and 9 rankings pass; 4 of 5 intents failed before the schema order and field text were fixed | `SPARKCLAW_RUN_REAL_MCD` |
| Goal setup, long-mail check, review | Setup 5/5 rounds of 6 requests; check and review 3/3 | `SPARKCLAW_RUN_REAL_GOALS` |
| Document image descriptions | 8/8 images, all reach the context | `SPARKCLAW_RUN_REAL_DOCUMENT_IMAGES` |
| Medicine text entry | 48/48; "明年六月" was read as this year in 5 of 12 tries before the years were given to the model | `SPARKCLAW_MEDICINE_REAL_MODEL_URL` |

- The XLSX corpus changed: positive cases that gave no new value, named a missing target, or asked for the value already present now state an executable request. The operations, thresholds and negative cases are unchanged. Results from before this change are not comparable.
- In the two XLSX cases that still differ, only one cell matches, so `update_cell` and `replace_text` have the same effect.

### 9.3 Speed

The hosted endpoint generated about 117 token/s, not the 30 token/s measured on 252, and reports a 792064-token window while the profile uses 262144. Timeouts were not changed. A local deployment on one GB10 was not remeasured, so the 30 token/s estimate still applies there.

### 9.4 Photos, DOCX and PPTX visual review on 252

This run used the vLLM container on 252 (`qwen4`, 32768-token window, about 24 token/s) with copies of real documents. The length-bound problem of 9.1 exists there too.

| Area | Result |
|---|---|
| Medicine package photo | One photo, 5/5 runs correct, 8–11 s each |
| DOCX edits, end to end | 13 requests, two rounds, all as expected after the fixes: 12 edits and 1 refused table insertion; 9–33 s each. Outputs were compared with the sources paragraph by paragraph |
| PPTX visual review | 8 of 8 pages with a defect found; 6 of 8 sound pages had no finding, the other two had one subjective finding each; 9–41 s per review |
| PPTX visual repair | Not reliable: overlap and misalignment were repaired in some runs, while other repairs shrank text until it was unreadable or moved it onto other content |

Faults found and fixed:

- A request with curly quotes ended the request split early: the model wrote `“` as `"`, which closed the JSON string, and the call then produced whitespace until it timed out. The prompt now shows `「」` and Runtime restores the owner's characters. Routing on the hosted endpoint stayed at 287/295, with 1 misroute.
- "Replace every X" was refused as ambiguous. Replacement tools now take `all_occurrences`, which the model must answer. A request that does not say "all" can also be read as all; the approval still comes first.
- A DOCX run with several matches lost all but one replacement. The preservation check had stopped the result from being published.
- The visual review never defined its verdicts, so text on its own card counted as an obstruction. The prompt now defines them.
- A repair that reordered or deleted a shape applied later operations to the wrong shape.
- The model client reused connections that vLLM closes after 5 idle seconds, which failed with EOF. It now drops them after 3 seconds.

Limits of this run:

- Keep visual repair unqualified (the default). No repair operation can change text color, so low text contrast cannot be repaired.
- The renderer was Gotenberg 8.36.0 with LibreOffice 26.2.5.2, not the pinned 8.40.0. The prompts were adjusted on most of these pages; four sound pages were added later, and one of them had a finding.
- There was one medicine photo. Whole-document edits over 32768 tokens were not run on 252.
- Gates: `SPARKCLAW_MEDICINE_REAL_PHOTOS`, `SPARKCLAW_RUN_REAL_DOCUMENT_EVAL`, `SPARKCLAW_PPTX_VISUAL_REAL_CONFIG`.
