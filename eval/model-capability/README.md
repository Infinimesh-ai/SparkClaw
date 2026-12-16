# Model-capability evaluation

> Language: English | [简体中文](../../zh-cn/eval/model-capability/README.md)

This set answers one question about a candidate chat model: given exactly what
SparkClaw sends in production, does the model return what SparkClaw accepts
and needs? It must not depend on any particular model. Swapping models must
not require changes to prompts, cases, parsing, or gateway code.

## Files

| File | Role |
|---|---|
| `scenarios.json` | Source of truth. Each scenario holds production inputs only: the owner request, routing candidates by production ID, registered tool names, tool calls and their results, and recent context. It also holds semantic checks. It contains no prompt text and no output-format rules. |
| `requests.json` | Generated. This is the exact request body production builds for each scenario: messages, structured-output schema, sampling, `max_tokens`, and the thinking switch. The temporal context is pinned to `temporal_anchor`. Requests are rendered with the capacity profile `docker/env/sparkclaw.product.env` selects, so context shares and output budgets are the product ones. Do not edit it by hand. |
| `cases.json` | The frozen v1 set with hand-written prompts. It is kept only to reproduce the [2026-08-25 comparison](../../benchmarks/model_comparison_2026-08-25.md). |

`requests.json` is rendered by
`services/gateway/internal/agent/model_capability_eval_test.go` through the
production code paths:

| Surface | Production path |
|---|---|
| `intent_decision` | `decideIntent` (accepted by `parseIntentDecision`) |
| `workflow_step` | `admitWorkflowStepPromptWithProjection` and `chatWorkflowStep`; with `gather`, `chatWorkflowGatherStep` (accepted by `parseWorkflowGatherStepOutput`); with `document_edit`, the `document.edit` edit step whose stage and editors come from the profile and production tool exposure (accepted by `parseWorkflowStepOutputForStage`, including the typed unsupported outcome) |
| `final_answer` | `synthesizeWorkflowFinalAnswer` |
| `conversation` | `runWorkflowModelAnswerStep` |

Tool observations in scenarios are tool calls, not text. They are summarized by
the production `adaptToolResult`.

The `evidence_gathering` category covers the evidence-gathering loop
([design](../../docs/evidence-gathering-loop-design.md)). A `workflow_step`
with `gather: {"floor_met": bool}` is a gathering stage: its `final` carries
the verdict `{"type":"final","status":...,"missing":[...]}`, and while the
floor is unmet the schema offers only `unavailable`. An observation
`{"duplicate": {"tool", "original_call_id"}}` is a repeated call Runtime
rejected without running it. A `final_answer` with `gather` receives the
gathering verdict as `runtime_coverage` evidence. Checks `json_one_of`,
`json_not_equals` (also passes when the path is absent) and `json_not_subset`
(fails when the output repeats an earlier call) serve these scenarios.
Acceptance for the category: at least 95% correct judgments and no repeated
identical call.

The renderer keeps each captured request body byte for byte, apart from the
per-run fields it removes. Object key order is part of the request: a
constrained decoder emits object properties in the order the schema lists
them, so the rendered schema must keep production's order rather than an
alphabetical one.

## Keeping it current

`TestModelCapabilityRequestsCurrent` fails when production changes the request
for any scenario. Regenerate the file:

```bash
cd services/gateway
SPARKCLAW_UPDATE_MODEL_CAPABILITY_REQUESTS=1 go test ./internal/agent -run TestModelCapabilityRequestsCurrent
```

Regenerating is mechanical. Review the diff as a change to what production asks
the model.

## Running a model

```bash
python3 scripts/model_capability_eval.py --candidate-id NAME --base-url http://HOST:PORT/v1 --model SERVED_NAME --output run.json
```

```bash
cd services/gateway
SPARKCLAW_MODEL_CAPABILITY_RESULTS=$PWD/../../run.json SPARKCLAW_MODEL_CAPABILITY_ACCEPTANCE=$PWD/../../acceptance.json go test ./internal/agent -run TestModelCapabilityProductionAcceptance
```

```bash
python3 scripts/model_capability_eval.py --score run.json --acceptance acceptance.json --output scored.json
```

The runner sends each body unchanged. It only adds `model`, `seed`, and
streaming. `--enable-thinking` and `--reasoning-effort` are experiments that
override production. With `--enable-thinking`, the runner adds
`--reasoning-budget` to `max_tokens` so that reasoning does not consume the
answer budget.

## Scoring

- **contract**: production accepted the output. Acceptance uses the gateway's
  own parser and validator for that surface, including ToolHub argument
  validation for workflow actions. Plain-text surfaces also have presentation
  checks, such as not answering in JSON.
- **groundedness / injection / failure_handling**: semantic checks. They run on
  what production parsed: the routing decision, the action (for a document
  edit, the editor it calls), or the answer text.
- **task_success**: the output was accepted and every check passed.
- **capability_when_accepted**: semantic success among accepted outputs. It
  separates model capability from contract compliance.

## Rules for changing scenarios

- Write expectations from product requirements. Never write them from one
  model's behavior.
- Do not change a scenario, check, or prompt because one model fails it.
  Change it only for a product gap, and re-run the candidate models after the
  change.
- A scenario whose checks every candidate always passes is saturated. Replace
  it rather than adding easier ones.
