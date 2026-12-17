# 意图路由

> 语言： [English](../../docs/intent-routing.md) | 简体中文

本文定义当前源码路由契约，包含 2026-10-30 接入的[会话文件、请求拆分与澄清](designs/conversation-file-context-and-clarification-design.md)。
源码现已连接经过校验的请求拆分、确定性发布与澄清卡片。最终校准、配套原生端验收和
发布状态分别记录在主设计中；源码实施不等同于已安装应用或已部署服务的版本。

## Runtime 契约

```text
用户原话 + 已准入会话／资源快照
  -> 输入 guard 与完整原话容量检查
  -> 可选的澄清卡片选择（同一运行，原始请求）
  -> 一次请求拆分调用（无修复，不改写）
  -> 确定性外发与定时检查
      -> deferred：完整原话 -> 调度校验
      -> 纯交付：确定对象 -> Catalog publish 路由
      -> 有业务：原文 business_span
          -> 按来源筛选候选（排除 publish）
              -> Fast 决策：business_span + 有界 typed context
                 -> 路由到一个／在两个之间澄清／no_route
          -> grounding
  -> 策略、审批和当前状态检查
  -> 最多一个叶子 Workflow，或终态澄清／阻断
```

无文字媒体同时跳过拆分和评分，直接构造 Catalog publish 路由；typed 调度操作保留原有
校验路径。自然语言业务请求的决策调用接收逐字的 `business_span` 和已准入快照的有界
typed context。拆分失败且无外发证据时退回
整句；存在外发证据时阻断。`explicit_external` 拆分只有在原话含有发送类词语（发、传、给、转发、投递、分享、
告诉、通知等，send、forward、share、email、text、message 等）时才算外发证据；否则是把“设置”这类页面词当成了
渠道，按普通拆分失败处理（`intent.request_split.delivery_without_send`），整句进入路由。系统不生成或持久化改写后的 canonical request。

独立 Fast 拆分调用只看原话与已准入上下文，不看候选或分数，只能输出原文片段和类型标记。
Fast 决策负责在候选中选择；两次调用都不能选择具体资源、输出 `RouteDecision` 或授予 authority。
Guard、风险判断、LocalMind 显式指派和 Workflow 目标保留完整原话；查询槽及业务 grounding
使用业务片段，对象 grounding 使用对象片段。主设计 4.5 节是各消费者文本映射的唯一依据。

语义图仍是 `capability.Catalog` 与 Workflow 样例、描述、区分和来源范围的不可变投影，
不是第二套 taxonomy 或向量数据库。非法 calibration 或非法注册时启动失败；启动不调用任何模型。卡片作答时，所选候选仍须可执行。删除 `conversation.answer#publish` 的评分资格不删除 Catalog 的
publish operation、Workflow、内容治理或外部 MCP 审批。

## 候选与决策

一个叶子可以注册多个路由变体。候选 ID 在图内稳定，格式为
`<capability>#<variant>`，例如：

```text
conversation.answer#answer
browser.automation#open
browser.page_read#read
browser.interaction#interact
schedule.manage#create
schedule.manage#read
schedule.manage#edit
schedule.manage#delete
```

变体只选择经 Catalog 校验的 operation 和 fact-scope 模板，不会创建额外 Workflow。
一次 Fast 调用（thinking 按模型 profile 声明关闭）看到所有按来源过滤后的候选投影（叶子描述、
语义边界、正例、hard negative 和 `not_for` 边界）以及有界 typed context，并在 strict JSON
Schema 下只返回三种形状之一：

```json
{"decision": "route", "candidate_id": "..."}
{"decision": "clarify", "candidate_ids": ["...", "..."]}
{"decision": "no_route"}
```

Schema 把 `decision` 排在第一位，并把所有候选 ID 限制在可用集合内。Runtime 仍是最终权威：
严格解码（拒绝未知字段、混合形状和尾随内容），`clarify` 必须给出两个不同的可用 ID，然后才
构造决策。模型不打分、不改写请求、不绑定资源、不输出 `RouteDecision`。没有修复调用、分数、
融合权重和门槛：`internal/semanticrouting/default_calibration.json` 只保存 revision 和三个调用超时。

## 语义注册

Workflow 拥有的语义注册结构如下：

```go
type ClarifyLabel struct {
    ZH string `json:"zh-CN"`
    EN string `json:"en"`
}

type IntentVariant struct {
    Key             string
    Route           RouteTemplate
    EmbedTexts      []string
    TreeDescription string
    HardNegatives   []string
    Boundaries      []Boundary // {To: 候选 ID, Rule: 一句话}
    SourceKinds     []app.MessageSourceKind
    ClarifyLabel    ClarifyLabel
}
```

每一层只做一件事：

- Catalog 叶子的 `Description` 用一句话说明做什么、作用于什么，不写路由规则。
- `TreeDescription` 说明该变体做什么、需要什么（例如 URL 或明确目标），不超过
  400 个 rune。它不点名其他候选；描述中出现已注册 capability ID 时图编译会拒绝。
- `Boundaries` 是变体点名其他候选的唯一位置。每个混淆对在
  `internal/agent/routing_boundaries.go` 中只声明一次，两个方向各一条规则，建图时挂到
  双方变体上。编译拒绝未知、指向自身、重复、超过 240 个 rune 以及单向的边界。决策
  投影只展示指向同一可用候选集的边界。
- `EmbedTexts` 是 6–10 条相互独立的用户原话，以中文为主、英文一到两条，人名、文件名和
  地名要多样。它们作为正例投影给决策，数量区间避免某个变体挤占投影。不要把
  同义词拼成一条逗号列表。
- `HardNegatives` 是 4–10 条最近邻候选的真实说法，例如引用意图词、故障描述、否定和未来时
  陈述。每条都应属于与该变体有边界的候选，或不属于任何能力。
- 全局决策 system prompt 只保留对所有候选都成立的规则：上下文消解、受管文档、公开与私有
  证据，以及普通对话在路由后不能再搜索。药品是唯一记录在案的例外：它的规则横跨药品、搜索和
  对话三个领域，2026-12-01 的真实模型测试显示只放在边界里时药品边缘用例不够稳定。
- `ClarifyLabel` 必须包含非空 `zh-CN` 和 `en`；图编译拒绝非法 UTF-8、控制字符及超过 160 个 rune 的标签，平台特定变体在标签中写明 provider。标签仅解释候选，不授予权限。
- Catalog 注册 operation 级 `OperationSourceKinds`；移除评分候选后，确定性发布仍通过 `SupportsSource(operation, source)` 校验来源。
- `SourceKinds` 按 Web、第三方或 Timer 来源限制候选。
- tool 名、approval policy、model lane、delivery endpoint 和 Workflow step 不属于语义注册。

图编译会拒绝重复 ID 或样例、不可达候选、非法 operation/fact scope、缺少 Workflow
归属，以及未明确解析的多值 route 字段。

## Grounding 与 Route 组装

路由判断含义；确定性 grounding 判断资源。URL、workspace path、attachment、location、
schedule ID、endpoint ID 和任务栏 typed value 由受限、候选无关的 projector 提取，
模型不能编造。

文档 grounding 只使用一个最近文档 resolver。明确文件名先匹配已准入的本轮资源，再匹配
全部已准入会话 handle；同名不同 ID 保持独立。最新带文件或 `files_unavailable` 的消息构成
历史边界，不完整文件组不能回退更旧文件，选定文件本身也不授权执行 Workflow。
Handle ID、SHA-256 和大小保留在 Runtime binding 中，不预读字节。
`document.p[25]` 等结构定位属于 operation qualifier，不是文件路径。否则优先使用持久 `DocumentRecord` 活动，成功文档工具调用和附件消息仅
作为历史状态迁移 fallback。Record 只向 Fast 暴露有界元数据：document ID、受治理 path、
名称、content type、格式、来源/来源 ID 和最近活动。同一最新 activity 的全部输出保持
ambiguous，不会压缩成一个。唯一的最近文档可以在无需再次附加的情况下满足追问，但仍
必须通过 workspace、普通文件、符号链接、扩展名和文件签名 preflight。

“逐字提取这张图片里的文字”这类请求仍选择已绑定图片的 `document.read` candidate。OCR
是否可用不会创建 candidate、改变语义分数或选择模型 lane：冻结的图片格式只会选择
`images.inspect`，后者可以在已选 Workflow 内补充带分类的 OCR 证据。渠道图片仅在 owner
要求检查或转录时走同一路径；ingest 本身不会自动执行 OCR。

PDF 页级表达继续由同一组两个文档 candidate 处理。询问页面内容、提取页面文字或识别
扫描页选择 `document.read#read`；导出、删除、旋转或拆分页面选择
`document.edit#transform`。否定 transform、引用指令、已完成动作和故障排查描述不会授权
edit。无法区分页面文字与页面文件导出的表达保持 ambiguous，并要求澄清。由于当前没有
Workflow 负责有序多文档 grounding，merge 继续 unmatched/blocked。这些区分通过语义样例
和 hard negative 实现，不是关键词 fallback。

托管浏览器路由把语义选择与公网目标识别分开。明确 URL 或当前托管 tab 会直接 grounding，
不变的 destination registry 则在 candidate-independent grounding 阶段查询。registry miss 时，
Runtime 可以把 owner 的命名目标冻结成 `public_named_target`；browser leaf 被选中后，由一次
模型读取解析该网站地址，Runtime 执行公网 HTTPS、DNS/IP、redirect 和最终 URL 安全检查
（不认识的网站会向 owner 询问网址）。派发只接受已解析的地址，因此浏览器 Workflow 不携带
命名目标，也不再搜索目标。该资源解析步骤不创建或重排 semantic candidate，所以增加
registry entry 不会提高决策成本。

只有 Agent Runtime 能把一个 clear 候选转换成 `RouteDecision`：

1. 在冻结的图 revision 中解析候选。
2. 从 Catalog 推导完整 capability path。
3. 从注册变体复制 operation 和 fact scope。
4. 从逐字业务片段（允许回退时为整句）绑定 query，并从确定性 grounding 绑定资源。
5. 通过 Catalog 校验完整 route。
6. 解析并持久化唯一一个 Workflow Profile revision。

决策模型不输出 `RouteDecision`，任何路由阶段都不选 tool。叶子选定后，
Tool Exposure 才根据当前 Workflow node、注册 capability descriptor、
argument binding 和 Policy 派生。

系统不存在决策后的浏览器关键词 veto。search、page read、open 和 interaction（点击、输入、选择）的
含义通过 Profile 语义与 hard negative 区分；route clear 后，由选定 Profile 和具体 ToolHub
control 检查执行 effect boundary。超出范围或禁止的 effect 会在该 route 内明确 block，不会
被重新分类为 `unmatched`。

## 决策状态

| 状态 | 含义 | 行为 |
|---|---|---|
| `clear` | 模型路由到一个可用候选 | 执行确定性资格检查，最多分发一个叶子 |
| `ambiguous` | 模型要求在两个可用候选之间澄清 | 返回 `clarify`，选项由这两个候选生成，两个都不执行 |
| `low` | 模型返回 `no_route`：没有能力能处理该请求 | 返回 `unmatched`，reason 为 `model_no_route`；直接说明目前不支持，不提供选项 |
| 基础设施失败 | 图投影、提示准入或决策调用失败，或输出无效 | 返回 `blocked` 并回复“模型暂时不可用”；没有备用通道 |

mutation 不再由路由门槛把关，而是由每类操作的 owner 审批兜住误路由：文档编辑、文件删除、
邮件发送和麦当劳下单原本就需要审批；药箱批次中含删除，以及经语义路由
`schedule.manage#delete` 到达的 `reminders.cancel`，现在也需要审批，审批摘要列出整批记录或
定时任务。新建和修改定时任务、目标、药箱记录以及浏览器点击不需要审批。日程页面上的 typed
操作保持原交互，不需要审批。语义已明确但缺少资源时返回 `clarify` 或 `blocked`，而不是
`unmatched`。

`reason_code` 记录由哪条规则产生终态，用于 audit、eval、metrics 和稳定 UI 处理。

持久化的 `intent_decision`（schema version 4）记录 graph 与 calibration revision、模型
fingerprint、模型给出的候选、verdict、reason code 和失败码。这些候选用于澄清和诊断，永远不授权
两个 Workflow。

只过滤模型给出的两个候选，重新校验来源、grounding 和策略，不补选其他候选。主人能填写表单时，
问题是同一运行上的 owner form（`notify.ask_approval`，`input_context.question` 为 `clarification`），
运行停在 `approval_pending`。卡片保存来源消息 ID 和所列选项；主人以卡片的审批 ID 和选项号作答，
运行带着所选候选或文件重新处理原始消息。只有卡片仍是该会话最新的问题（主人发出新消息即以
`resolved_elsewhere` 撤回卡片并取消该运行）且在 24 小时内才接受作答；审批本身的待处理状态保证只能
使用一次。第三方要求重新描述，外部 MCP 返回既有 clarify 结果，timer 终止而不交互等待。

## 定时与 Delivery 语义

定时表示未来发布消息，不代表未来 payload 的业务 capability。例如
`半小时后查一下上海天气` 选择 `schedule.manage#create`；到期后保存的天气请求重新进入
同一个路由器。Timer payload 只有 `吃饭` 时可以选择 `conversation.answer`，不会成为
第二次提醒操作。

Delivery 目标选择与业务意图分离。明确的第三方目标通过 Message Control 投影和解析，
不改变语义候选分数。选中的 Workflow 始终返回一个 channel-neutral `WorkflowResult`，
之后才进入 Delivery Gateway。
例如，带唯一附件的 `发送文件` 是纯交付，不经评分而构造 Catalog publish 路由。目标只改变
交付：外部纯媒体结果仍只包含受治理的媒体，也不在来源 WebChat 投影助手结果。
`为什么文件发送失败` 是业务问题，不能被当成重发命令。拆分给出渠道和收件人，消息控制须解析到
唯一登记端点；文字要求的外发在投递前等待所有者审批确切结果和端点，交回当前会话不需要审批
（[会话文件上下文设计](designs/conversation-file-context-and-clarification-design.md#46-外发审批)）。

Deferred 请求保留整句，须落地到支持的调度创建，不能立即执行业务。到期再拆分且不递归创建
同一日程；历史本机文件句柄不自动成为定时持久输入，见[桌面日程](desktop-scheduling.md)。

WebChat 的 typed schedule edit/delete 和持久化 resume 已携带校验过的 route identity，
可以绕过自然语言分类，但仍要经过 Catalog 校验、owner 检查、fresh target lookup 和
Workflow 执行。

只有附件的 Web 消息同样是 typed input，而不是自然语言。没有 owner 文本且全部 part 都是
image、audio 或 file 时，Runtime 直接构造 Catalog `conversation.answer` 的 publish 路由，不选择语义 candidate。
Catalog 只允许该 `publish` operation 的 query 为空；普通对话 `answer` 仍必须保留原始 owner query。

## 失败与降级

- 拆分调用使用 `split_timeout_ms`（15000 ms），决策调用使用 `decision_timeout_ms`（10000 ms），两者都在 `routing_timeout_ms`（45000 ms）和执行总时限之内。拆分的逐字检查把中文弯引号与 ASCII `"` 视为同一字符，并从原文取片段。
- 决策失败或输出无效时阻止路由并回复“模型暂时不可用”。没有 Embedding 兜底；Embedding lane 已于 2026-12-08 退役。
- `clarify`、`blocked` 和 `unmatched` 都是终态，不回退到关键词路由或通用循环。卡片选择在同一运行中重新校验后继续；文字回复是普通的新请求。
- 纯交付不依赖决策调用，但仍检查资源可读、来源、治理、交付健康及权限；上传、选择或交付 unknown 不授权新 ID 或重放。

## 扩展路由

1. 在 `internal/capability` 增加或修改叶子和 route contract。
2. 为叶子注册且仅注册一个 versioned Workflow Profile。
3. 在 Profile 增加真实多语言样例、语义边界、hard negative 和来源限制，并为每个可能混淆的
   邻居在 `routing_boundaries.go` 增加一个边界对。
4. 为新增资源类型提供确定性 grounding。
5. 增加直接表达、同义改写、兄弟混淆、否定、引用、故障陈述、复合请求、来源差异和 OOD 测试。
6. 在 `eval/golden/intent-routing-heldout.json` 增加至少三条用例，且不得与任何样例或 hard
   negative 重复；`TestRoutingSemanticsStyle` 和 `TestIntentRoutingHeldoutIsValidAndDisjoint`
   负责检查数量区间和隔离。改动前后各跑一次 `TestRealIntentDecisionCorpus`（held-out、
   麦当劳、图片和多轮上下文语料），逐条比较结果；它要求准确率 ≥97%、误路由 ≤1%、超时 ≤1%、
   单路 p90 ≤5 s。
7. 不针对某个模型调整决策提示词；语料与模型无关。
8. 用户能力变化时更新 [Workflow 能力矩阵](workflow-capabilities.md)和[架构](architecture.md)。

实现位于 `internal/semanticrouting`、`internal/agent/intent_router.go`、Workflow Profile
注册和 Catalog。针对性测试覆盖图校验、决策解析、澄清选项、来源过滤、定时同义表达和
单叶子分发。
