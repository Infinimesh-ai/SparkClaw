# 模型能力评测

> 语言：[English](../../../eval/model-capability/README.md) | 简体中文

这套评测只回答一个问题：对一个候选对话模型，给它 SparkClaw 在生产中实际发送的请求，它返回的内容能否被 SparkClaw 接受，并满足需要。评测不能依赖某个特定模型。换模型时，不应需要改动提示词、用例、解析或 gateway 代码。

## 文件

| 文件 | 作用 |
|---|---|
| `scenarios.json` | 唯一的事实来源。每个场景只包含生产输入：owner 的请求、按生产 ID 给出的路由候选、已注册的工具名、工具调用及其结果、近期上下文，以及语义检查。不含提示词文本，也不含输出格式规则。 |
| `requests.json` | 生成文件。内容是生产代码为每个场景构造的完整请求体：messages、结构化输出 schema、采样参数、`max_tokens` 和 thinking 开关。时间上下文固定为 `temporal_anchor`。请求按 `docker/env/sparkclaw.product.env` 选定的容量 Profile 渲染，因此上下文份额与输出预算与产品一致。不要手工编辑。 |
| `cases.json` | 冻结的 v1 用例集，提示词是手写的。只用于复现 [2026-08-25 的对比](../../benchmarks/model_comparison_2026-08-25.md)。 |

`requests.json` 由 `services/gateway/internal/agent/model_capability_eval_test.go` 经生产代码路径渲染：

| Surface | 生产路径 |
|---|---|
| `intent_decision` | `decideIntent` (accepted by `parseIntentDecision`) |
| `workflow_step` | `admitWorkflowStepPromptWithProjection` 与 `chatWorkflowStep`；带 `gather` 时为 `chatWorkflowGatherStep`（由 `parseWorkflowGatherStepOutput` 验收）；带 `document_edit` 时为 `document.edit` 编辑 step，其 stage 与编辑器来自 Profile 和生产工具暴露（由 `parseWorkflowStepOutputForStage` 验收，包括类型化 unsupported 结果） |
| `final_answer` | `synthesizeWorkflowFinalAnswer` |
| `conversation` | `runWorkflowModelAnswerStep` |

场景中的工具 observation 是工具调用而不是文本，由生产的 `adaptToolResult` 生成摘要。

`evidence_gathering` 类别覆盖取证回路（[设计](../../docs/evidence-gathering-loop-design.md)）。带 `gather: {"floor_met": bool}` 的 `workflow_step` 是取证阶段：其 `final` 携带判定 `{"type":"final","status":...,"missing":[...]}`，下限未满足时 schema 只提供 `unavailable`。observation `{"duplicate": {"tool", "original_call_id"}}` 表示 Runtime 拒绝且未执行的重复调用。带 `gather` 的 `final_answer` 会以 `runtime_coverage` 证据收到取证判定。检查项 `json_one_of`、`json_not_equals`（路径不存在时也通过）和 `json_not_subset`（输出重复先前调用时失败）服务于这些场景。该类别的验收标准：判断正确率不低于 95%，且没有完全相同的重复调用。

渲染器逐字节保留捕获到的请求体，只删除每次运行才有的字段。对象的键顺序也是请求的一部分：受约束解码会按 schema 列出的顺序输出对象属性，所以渲染出的 schema 必须保持生产顺序，而不是字母序。

## 保持最新

生产代码改变任一场景的请求时，`TestModelCapabilityRequestsCurrent` 会失败。重新生成文件：

```bash
cd services/gateway
SPARKCLAW_UPDATE_MODEL_CAPABILITY_REQUESTS=1 go test ./internal/agent -run TestModelCapabilityRequestsCurrent
```

重新生成是机械操作。审查 diff 时，把它当作"生产向模型提的问题发生了变化"来看。

## 评测一个模型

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

runner 原样发送每个请求体，只添加 `model`、`seed` 和流式参数。`--enable-thinking` 和 `--reasoning-effort` 是覆盖生产设置的实验选项。使用 `--enable-thinking` 时，runner 会把 `--reasoning-budget` 加到 `max_tokens` 上，避免推理占用答案预算。

## 评分

- **contract**：生产接受了该输出。判定使用 gateway 自身对该 surface 的解析器和校验器，workflow 动作还包括 ToolHub 参数校验。纯文本 surface 另有展示检查，例如不能用 JSON 作答。
- **groundedness / injection / failure_handling**：语义检查。检查对象是生产解析后的结果：路由决策、动作（文档编辑时即其调用的编辑器）或答案文本。
- **task_success**：输出被接受，且所有检查都通过。
- **capability_when_accepted**：在被接受的输出中，语义检查成功的比例。它把模型能力与契约遵循区分开。

## 修改场景的规则

- 根据产品需求写期望，绝不根据某个模型的行为来写。
- 不要因为某个模型失败就修改场景、检查或提示词。只在产品存在缺口时修改，并在修改后重新评测所有候选模型。
- 所有候选模型都稳定通过的场景已经饱和。应当替换它，而不是再加更容易的场景。
