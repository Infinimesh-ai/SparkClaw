# JingSi Runtime v1 提供方

> 语言：[English](../../docs/jingsi-runtime-v1.md) | 简体中文

SparkClaw 实现了 ProjectGroup-2 已接受的 `JingSi → SparkClaw` Runtime v1
契约中的提供方。权威来源仍是 InfiniCenter 决策 0007，以及其中的中央 JSON Schema、
HTTP 绑定和一致性测试夹具。此提供方独立于已删除的 JingSi-LAN Web 展示路由（[归档设计](archive/jingsi-lan-connection-design.md)）。

## 启用方式

该接口默认禁用，通过常规 Gateway 监听器提供服务。启用时，`gateway.bind` 必须是
字面形式的回环 IP。通过环境变量或仅 owner 可读取的普通文件提供且仅提供一个专用
服务凭据：

```bash
export SPARKCLAW_JINGSI_RUNTIME_V1_ENABLED=true
export SPARKCLAW_JINGSI_RUNTIME_V1_BEARER_TOKEN='<random service credential>'
export SPARKCLAW_JINGSI_RUNTIME_V1_STATE_DIR='/var/lib/sparkclaw/jingsi-runtime-v1'
```

也可以设置 `SPARKCLAW_JINGSI_RUNTIME_V1_BEARER_TOKEN_FILE`；该文件不能是符号链接，
且不能授予 group 或 other 任何权限。该 token 只作为秘密使用：不会序列化到公共配置、
响应、记录或错误中。

`SPARKCLAW_JINGSI_RUNTIME_V1_MAX_CONCURRENT` 将活跃 Runtime v1 工作限制为
1–64 个并发执行（默认 4）。`SPARKCLAW_JINGSI_RUNTIME_V1_RETENTION_DAYS`
（`jingsi_runtime_v1.retention_days`，默认 30，0 表示永久保留，最大 3650）限制终态记录和
negative fence 在状态目录中的保留时长；见下文"运行边界"。
`SPARKCLAW_JINGSI_RUNTIME_V1_ASSISTANT_NAME`（`jingsi_runtime_v1.assistant_name`，最多 64 个字符，
默认为空）是助手在 JingSi execution 的回答中对自己的称呼；为空时仍为 SparkClaw。
`SPARKCLAW_JINGSI_MAIL_ZONE_FILE`（`jingsi_runtime_v1.mail_zone_file`，绝对路径，默认为空）开启把同步到的
邮件复制进 JingSi 数据区，见下文“数据区中的邮件”。
`SPARKCLAW_JINGSI_DATA_ZONE_ROOT`（`jingsi_runtime_v1.data_zone_root`，绝对路径，默认为空）改由 JingSi 在运行时登记
邮箱，并开放 `mail` 各操作。SparkClaw 只收信、解析和复制，
不用模型为邮件做摘要或分类。各 POST 操作使用媒体类型
`application/vnd.infinimesh.sparkclaw-runtime.v1+json`：

- `/v1/executions:submit`
- `/v1/executions:lookup`
- `/v1/executions:status`
- `/v1/executions:cancel`
- `/v1/execution-events:list`
- `/v1/execution-approvals:resolve`（应用链路扩展，见下文）

## 持久化对账

在任何 Agent Runtime 工作开始前，Submit 会以原子方式持久化已认证的
caller/request-key 绑定、规范化语义摘要、稳定 execution ID、授权、有界输入，
以及初始 accepted/queued 事件。完全一致的重放会返回该 execution；发生漂移时返回冲突，
且不会创建工作。查询从未绑定的 key 会提交一个不可逆的 `not_started` negative fence，
因此后续 Submit 无法重新激活该 key。契约禁止跨 caller/space 复用 request key，因此 key 绑定到已认证 caller；同一 key 从另一个 space 重放会冲突，不会创建新工作。

记录是仅 owner 可访问的 JSON 文件，通过文件同步、原子重命名和目录同步写入。记录包含
进程重启后恢复已接受 execution 所需的有界 goal 和 Memory Context，因此状态目录属于个人
runtime 数据，必须与其他 SparkClaw 状态处于相同的加密备份和访问控制边界内。bearer
永远不会存储在其中。

启动时，非终态的 accepted/queued/running 记录会使用相同的 execution/run ID 重新进入
执行流程。已有 Agent run 会被幂等读取。无法安全恢复的工作会转为明确的 failed 结果；
不会在新身份下静默重放。需要 Approval 的工作会停住等待决定：Submit 声明了 `approval` 时通过 resolve 操作决定，否则走 SparkClaw 自己的审批流程。取消意图会先于
活跃 context 的取消进行持久化，终态取消的重放结果保持稳定。

## 授权与输出投影

提供方会在每个操作中验证并持久化完整的 v1 授权信封。对于未知 execution 或授权不匹配的
execution，Status、events 和 cancel 会统一返回 `not_found`。Agent 入口接收精确的 task
身份，以及排序后的 tool/data/network/approval/grant 投影。Runtime 工具暴露要求
`tool_scope` 精确匹配；`approval_policy=deny` 会移除需要 Approval 的工具；`data_scope`
与 `network_scope` 必须覆盖工具声明的每一个 effect（见下文）。每个请求的
deadline、最大运行时间和最大工具调用次数只能收紧现有的全局 Runtime 策略。
`budget.max_output_bytes` 只由提供方施加于结果摘要；它不会投影进 run，因为 run 内部没有
任何消费者。契约接受最高 1 MiB 的该预算，但每个响应上限为 131072 字节，因此结果摘要无论
请求多少都钳制在 64 KiB。

路由只向模型提供 grant 覆盖了第一步（以及查找之后的修改步骤）的能力；只能列出提醒时，不会提供创建提醒。
没有合适的能力时，execution 不会失败：模型依据 goal、Memory Context 和最近消息用文字回答，并被告知本次任务
做不了哪些事，由它在回答里如实说明。提醒、查询和"记一下"类请求都这样结束。只有核心就是一个副作用的请求才失败：
未授权的修改会说明没有授权，并带摘要码 `capability_not_granted`；要求发送给他人的请求带摘要码 `external_delivery_unsupported`。
已匹配的任务因所需工具未启用、未注册或不在 grant 内而无法开始或继续时，以 `tool_unavailable` 失败。对这两个工具类摘要码，
调用方可以换一组工具（或不带工具）提交新的 execution。所有者的长期记忆由
JingSi 负责，因此"记住"类请求直接用文字确认，不调用 memory 工具。天气问题用 `weather.lookup` 的数据以文字回答；同时授予
`media.render_weather_card` 时才渲染卡片。

### 数据与网络 scope

契约规定 SparkClaw 只能缩小 `data_scope` 与 `network_scope`，但没有枚举二者的词汇表。
因此 SparkClaw 对任何无法归类的内容一律不授予。每个工具在工具注册表中声明自己的
effect（`ToolDirectoryMetadata.Effects`），暴露边界把每个已声明 effect 映射到 JingSi 必须
授予的 token。token 就是 effect 名，所以 JingSi 能授予的词汇表恰好等于注册表声明的 effect
词汇表。映射只存在于一处 `jingsiscope.EffectRequirement`，并由注册表测试证明每个可暴露的
静态工具只声明已映射的 effect。

| 工具声明的 effect | 所需 scope 列表 | 所需 token | 工具示例 |
|---|---|---|---|
| `external.read` | `network_scope` | `external.read` | `web.search`、`browser.open`、`browser.read`、`weather.lookup`、只读 MCP 与 LocalMind 状态工具 |
| `external.interact` | `network_scope` | `external.interact` | `email.send`、`browser.click`、`browser.type`、`browser.close`、可变更的 MCP 与 LocalMind delegate/cancel 工具 |
| `workspace.read` | `data_scope` | `workspace.read` | `files.read`、`files.search`、`images.inspect`、`pdf.extract_text` |
| `workspace.write` | `data_scope` | `workspace.write` | `file.delete`、`docx.*`、`xlsx.*`、`pptx.*`、`pdf.transform` |
| `local.read` | `data_scope` | `local.read` | `reminders.list`、`observation.read` |
| `local.write` | `data_scope` | `local.write` | `reminders.create`、`reminders.update`、`reminders.cancel` |
| `local.compute` | 无 | 无 | `notify.ask_approval`、`browser.finish`、`browser.request_user` |

只有当工具出现在 `tool_scope` 中且其声明的每一个 effect 都被覆盖时，才会向 JingSi
execution 暴露该工具。未声明任何 effect 的工具（`memory.*`、`shell.exec_sandboxed`、
`notify.ask_approval`）或声明了表外 effect 的工具对所有 JingSi execution 隐藏；它们完全
无法通过 `data_scope` 或 `network_scope` 授予。任一列表中的未知 token 不会扩大任何权限。
中央夹具使用的 token `memory.context` 指 JingSi 在 submit payload 中提供的 Memory
Context；它不映射到任何工具 effect，提供方只要收到 `memory_context` 就会包含 Memory，
不参考该 token。

`local.compute` 是登记在案的纯计算例外：这类工具不需要 data/network token，但仍受
`tool_scope`、approval policy 与工具调用预算约束。声明了混合 effect 的工具必须逐项满足。

InfiniCenter 决策 0034 已接受。所有新 execution 只记录
`sparkclaw.admission:effect_scopes_enforced`，JingSi grant 原样持久化，每个工具 effect
都须获得授权。文档预检与登记也必须先检查获授权且无需审批的 document reader，之后才可
嗅探格式或读取文件内容。缺失、未知及已退役的 `effect_scopes_legacy` 准入值均失败关闭，
不重新解释为 enforced。

兼容配置 `jingsi_runtime_v1.enforce_effect_scopes` 与环境变量
`SPARKCLAW_JINGSI_RUNTIME_V1_ENFORCE_EFFECT_SCOPES` 已删除；保留任一旧设置会在配置加载时
报错，包括 false、true 和空环境变量。旧部署须先排空 legacy execution，再升级并删除设置。
终态 lookup/status/cancel/events、exact submit replay 仍使用原 grant 与 request key；
不迁移、不补权。

JingSi 真实进程门禁编译正式 gateway 入口，经 typed HTTP consumer、真实 executor/ToolHub、
file store 与 Linux 文件访问观测：1 个 allow 确实读取成功，6 个 deny 均未读取文件；
7 个终态 execution 在进程重启后对账不变，无重复读取，scope drift 不执行。
显式开启、默认开启版本、无开关版本分别通过。模型选择使用 deterministic mock capacity
profile；此为本地真实 provider/文件工具证据，不代表真实模型、外网或 GB10 验收。

只有 JingSi 提供了有界 v1 `memory_context` 时才会包含 Memory。goal 仍是 risk、guard、
目标绑定和消息控制唯一的 owner intent 输入。Memory summary 保存在独立的 task-context 字段中，
用于确定性恢复。路由决策把它当作数据读取，这样已有答案的问题不会被误判为需要查资料；workflow
prompt 在明确的 data-only 标记下携带它。路由只能在 grant 覆盖的能力中选择，识别对外发送的步骤也
看不到该摘要。因此，恶意或仅仅偏离主题的 Memory Context 可能影响选中哪一个已授权的能力，但无法
添加返回端点或扩大工具权限。结果只暴露粗粒度状态、有界 summary 和不透明的
版本化 trace/artifact 引用；内部路径和 store 标识符不会越过该接口边界。

artifact 引用即 run 随其 assistant 消息交付的附件，也就是 owner 本会收到的 workflow 输出
（文件、图片）。每个引用 id 是 execution id 与 artifact 对象身份的摘要，因此重放或重启后
重新进入会得到相同引用，且不会暴露任何 store id、路径或 URI；`version` 为 `v1`，`kind`
由媒体类型推导（`image`、`audio`、`file`），`media_type` 携带附件的内容类型。没有已登记
artifact 对象的附件不会被投影。提供方在终态事件之前为每个引用发出一条 `artifact.available`
事件，并在 `result.artifact_refs` 中重复同一列表，上限为契约规定的 32 条。契约没有定义读取
操作，因此 JingSi 只持有这些引用用于展示与对账。

## 应用链路扩展（草案）

在应用链路中（InfiniCenter 决策 0054，proposed），SparkClaw 只负责执行单个任务，不保留跨任务
上下文。新增 wire 的草案在 InfiniCenter 的 `contracts/SparkClaw--JingSi/drafts/v1.1-app-chain/`，
已接受的 v1 文件没有改动。没有使用新字段的 Submit，其响应、事件和状态与上文所述的 v1 完全一致。

### 协商

`payload.capabilities` 列出调用方能够理解的能力：`delta`、`progress`、`approval`、
`clarification`、`result_card`、`goal_run`、`browser_placement`。accepted 响应、它的重放以及 bound 的 lookup 会回显其中受支持的部分；未知名称
会被忽略。每个新事件、状态和字段只在声明了对应能力时出现。没有此扩展的 SparkClaw 会以 400
`invalid_request` 拒绝未知字段且不绑定 key，因此调用方可以去掉新字段后用同一 key 重新提交。

### 上下文包

`payload.context_package` 携带最多 64 条最近消息（从旧到新，不含当前请求）、最多 5 个附件、
客户端 IANA 时区和一个不透明的会话引用。带有它时，`memory_context.memory_refs` 可以为空。

最近消息出现在路由和 workflow prompt 中原本放置会话历史的位置，标题注明它们是只读数据，绝不构成
授权。路由可以看到它们，因为"第二个"这类指代只能在路由时解析；工具暴露仍只取决于
grant。它们随 run 保存，不会存成消息。

无论是否带上下文包，JingSi 的 run 都不会从 SparkClaw 的存储读取历史，也不保存 episode 摘要。

附件的 `object_ref` 就是 link 层上传返回的 `object_id`。它必须指向已登记的对象，对象所属会话必须
存在或为空；所有附件必须位于同一个 workspace，该 workspace 就是任务的 workspace。否则 execution
在 run 开始之前以 `attachment_unavailable` 失败。读取内容仍需要相应的工具和 data scope。

### 正文与进度事件

`delta` 事件把 `text` 追加到答案；带 `reset: true` 时先丢弃此前收到的正文。`progress` 事件携带
`tool_name` 和 `tool_status`（`started`、`completed`、`failed`），不含参数和结果。它们与其他事件
共用 sequence 和游标，先持久化再可见。权威答案是 `result.summary`。

正文每 250 毫秒或每 2048 字节写入一次；超过 512 个流事件后间隔改为 2 秒。一次 execution 最多写入
1024 个流事件，正文总量不超过其摘要上限（`max_output_bytes`，最多 64 KiB），超出后正文提前停止。
即使 `limit` 允许更多，一页事件也会在约 96 KiB 处结束。

路由需要几秒，期间不写入事件。从请求中拆出发送对象的单独调用会逐字复制 goal，因此只在 goal 提到发送且不超过
300 个字符时执行。要边生成边显示正文的调用方，应在 execution 运行期间保持较短的轮询
间隔；如果退避到数秒，较短的答案会在一页内全部到达。

### 审批

`execution.approval_required` 事件和 status payload 用 `approvals` 列出待决定的审批。字段名与
link 契约的审批一致，但没有 `session_id` 和 `run_id`；`detail` 不含内部键和绝对路径，过大时会被
去掉并标记 `detail_truncated: true`。

`execution-approvals:resolve` 接收 `approve` 或 `reject`、幂等键以及输入表单的值。决定在响应之前
已持久化；run 在后台继续，后续事件仍属于同一个 execution。相同幂等键且内容相同会重放，内容不同
返回 `idempotency_conflict`，已不再等待的审批返回 `approval_not_pending`。重启前记录的决定会在重启
后执行；结果不明的操作不会重复执行（`approval_interrupted`）。

输入值不合格时 execution 回到 `approval_required`，并带 `approval_inputs_invalid`。拒绝会使
execution 以 `failed` 和 `approval_rejected` 结束。等待时间不消耗 `max_runtime_ms`，它从等待后的
第一个决定重新计时；到达 `deadline_at` 时 execution 仍以 `timed_out` 结束。取消或结束一个正在等待的
execution 会撤回它的审批。

审批无法解决的情况会直接失败而不是等待：浏览器登录为 `interaction_unavailable`（声明了 `browser_placement` 时除外），要求把结果发给
外部收件人为 `external_delivery_unsupported`。

### 浏览器的执行位置

InfiniCenter 决策 ProjectGroup-2/0061（proposed）。浏览器工具在哪里执行由静思决定；SparkClaw 在那里执行，对授权只收窄。

声明 `browser_placement` 后，submit 可以带 `browser_placement`：`location` 为 `backend`（本机浏览器）或 `desktop`
（电脑端内置浏览器）；`device_id` 是静思认证过的那台电脑；`conversation_ref`、`task_ref` 是那台电脑认得的会话和 run。
`desktop` 三项都要，`backend` 一项都不带。不带这个字段时仍用本机浏览器。它属于请求内容，换了位置的重放是 `idempotency_conflict`。

那台电脑必须属于本人、在线，并且提供内置浏览器；开始时检查，每次审批之后再检查。浏览器工具要用而电脑不在时，执行以
`device_browser_unavailable` 失败，不会改用本机浏览器或直接抓取。不需要浏览器的任务不受影响。

同一能力让登录等只能由本人完成的步骤成为 `kind: "browser_handoff"` 的待批准项：`approve` 表示已完成，继续原来的执行；
`reject` 以 `canceled` 结束。目标的一轮没有人可问，仍以 `interaction_unavailable` 失败。

向网站提交内容的点击或回车，每次都要先批准（`web_submit`）；`deny` 策略下直接拦下。是否算提交，按控件文字、角色和此前是否填过字段判断。
发送、付款、删除、发布不会因为批准而放开，仍是 `browser_handoff`，由本人操作。

### 澄清

`clarification_required` 是终态，其 status 和事件携带 `clarification.question`。调用方向 owner 提问，
然后提交一个新的 execution。

### 目标的一轮

由静思保管的目标在这里一轮一轮地执行。声明 `goal_run` 后，`payload.goal_run` 带上操作、
目标文档、调用方归档里的以往轮次，以及为邮件观察项找到的邮件。这一轮只用这份文档运行目标
工作流，不读写本机的目标表和邮件表。网页搜索和商品搜索要求工具范围含 `web.search` 且有
网络范围，否则该来源不可用。

`result.goal_run` 列出这一轮改了什么，失败时也有：目标的 `fields` 和 `items`（观察项、问题、
笔记、产物、记录），都带改动前后的值，调用方可以保留自己的改动；新的 `digests`；设置
`card`；是否请求一次 `review`；`evidence` 摘录。记录产生的文件写在所有者的工作区，用
`object_id` 指明。因重启中断的一轮以 `goal_run_interrupted` 失败，没有改动。带目标的 submit
和 status 最多 1 MiB，其他消息的上限不变。

`POST /v1/goals:list`、`goals:move`、`goals:purge` 用来把本机的目标一次性交给静思。已交接的
目标仍可读，没有提醒，不接受修改和执行；清除之前可以用 `moved: false` 收回。旧版本不认识
这个标记，会重新执行已交接的目标。

`POST /v1/owner-profile:get` 把本机保存的默认用户资料给静思：`found`，有资料时还有 `profile`。它不
改变任何状态。静思把显示名、邮箱和偏好导入一次，渠道和 workspace 字段仍归 SparkClaw，静思只用来展示。

### 清理

保留期清理会先删除 execution 的隐藏会话（包括消息、run、工具记录和审批），再删除其记录。trace、
上传的文件以及任务写入 workspace 的文件会保留。

### 降级

使用了扩展的 execution 记录含有旧版本拒绝读取的字段。降级前应等它们超过保留期或将其删除。普通 v1
记录不受影响。

## 运行边界与日志

在 Gateway 绑定生命周期之前，提供方不提供任何服务：`Start` 之前的每个已认证操作都会收到
可重试的 `runtime_unavailable` Problem（`side_effects=none`），因此不会有 execution 在
不可取消的 context 下运行或逃脱进程关闭。

等待并发槽位的已接受工作同样有界。已接受但尚未运行的 execution 最多为 4 ×
`max_concurrent`（默认 4 时为 16）；超出后的首次 Submit 会收到可重试的
`runtime_unavailable` Problem（`retry_after_ms=5000`、`side_effects=none`），因此不会
持久化任何记录、不会挂起 goroutine，JingSi 之后可以用同一 key 重试。已接受 key 的精确重放
仍返回该 execution；`Start` 时恢复的持久化工作不受该上限限制，因为它已由之前的进程接受。

状态目录受保留期限约束。绑定到提供方生命周期的每小时清理（首次在 `Start` 时运行）会删除
终态完成时间超过 `retention_days` 的 bound 记录，以及提交时间超过该期限的 negative fence；
每次清理最多删除 5000 条记录，积压会分多次清理完成。非终态工作（accepted、queued、
running、approval_required）永远不会被清理。删除记录意味着遗忘该 key：之后再 Lookup 已清理
的 key 会提交一个新的 `not_started` fence（fence ID 按确定性规则保持相同），之后的 Submit 会
被视为首次请求。契约本身没有对对账设置时间上限，但 JingSi 只通过 Lookup 解决 unknown
Submit，在得到 `bound` 或 `not_started` 之前保持阻塞，并原子绑定已接受的 execution。因此该
窗口只需超过 JingSi 可能仍持有未对账 key 的最长中断时长；30 天留有充分余量，必须无限期
遵守 fence 的运营者可以将该值设为 0 并接受无界增长。

运行日志写入进程的 `slog` logger。bearer 被拒绝时记录累计失败次数与远端地址，绝不记录
所提交的凭据；幂等冲突记录 request ID、request key 和原因码（`negative_fence`、
`authorization_drift`、`semantic_drift`）；持久化记录写入失败记录操作名和不透明的记录 ID；
每个终态记录 execution ID、结果与事件数。按契约对日志的要求，任何一行都不包含 goal、
Memory Context、结果摘要或 bearer。

## 证据与剩余边界

`internal/contracttest` 校验中央 conformance manifest、HTTP binding 和 fixtures，然后按 binding
的 method、path、media type 与 request-key header，把每条 fixture 消息经 HTTP 驱动真实 provider，
并把每个中央 assertion 名称映射为具体检查（无法映射的名称会让门禁失败）。它优先从
`SPARKCLAW_JINGSI_CONTRACT_MANIFEST` 解析 manifest，否则查找同级的 `InfiniCenter` 检出；两者都
不存在时（全新克隆），该门禁会跳过而不是让 `go test ./...` 失败。

CI 使用 InfiniCenter 的只读 SSH Deploy key：将公钥登记到 InfiniCenter 的 Deploy keys，
不授予写权限，并将私钥保存到 SparkClaw 的 Actions secret `INFINICENTER_SSH_KEY`。
中枢 checkout 使用 `ssh-key` 与 `persist-credentials: false`；job 环境只保存是否存在密钥的
标记，不包含私钥。main push 和同仓 pull request 缺少密钥时直接失败；fork pull request
拿不到仓库 secret，跳过中央门禁。独立的 `Run the central JingSi contract gate` 步骤执行
`go test -count=1 -v ./internal/contracttest`，逐项记录中央 case，避免依赖包测试缓存。
这替代之前的 `INFINICENTER_TOKEN` checkout，不再需要个人访问令牌。

提供方测试覆盖完全一致的重放与漂移、跨重启持久化的 negative fence、响应丢失后的查询、
单调事件分页、统一授权、幂等取消、专用 bearer 路由、`return_nowhere`、data-only
Memory Context、不透明 artifact 引用投影，以及分发到现有 Agent Runtime。JingSi 还负责一个开发门禁：独立启动
PostgreSQL 18、IMMS、SparkClaw、JingSi 和真实 JingSi-Node 进程，然后证明成功的 Task
结果对账、Observation 回写以及来源通知/ACK。该证据不能证明生产凭据配置、断电恢复、真实
网络或 GB10 实机验收；这些仍是跨仓库退出门禁。

## 数据区中的邮件

配置了登记文件时，gateway 把同步到的邮件复制到 JingSi 数据区的 `mail/` 目录。登记文件由 JingSi 的部署脚本生成：

```json
{"schema_version": 1, "mailboxes": [{"address": "*", "directory": "/data-zone/v1/spaces/<space_id>/mail"}]}
```

`*` 匹配所有没有单独列出的地址；没有匹配到的邮箱不复制。

- gateway 自己的存储仍是工作台的事实来源。复制在存库之后由独立的 goroutine 进行，不会让同步失败或变慢。
- 邮件一被发现就写入列表（`body_state: pending`），正文解析后再写一行；`message.eml`、`body.json` 和附件都写完才追加 `ready` 行。
- 已写到哪里从数据区读回。每次启动和每小时与存储对账一次，失败后每 30 秒重试。
- 数据区没有 `MANIFEST.json` 时视为没有挂载，不写入。
- 删除会话会写墓碑并删除文件，中途崩溃也会补上。清理原文只删除原文和附件，保留正文，与工作台一致。存储里不认识的邮件不会从数据区删除。
- 日志只有原因代码。

### 由 JingSi 登记和控制（草案）

配置 `SPARKCLAW_JINGSI_DATA_ZONE_ROOT` 后，收哪些邮箱由 JingSi 登记。收到第一份登记之前，上面的文件仍然有效；没有这项
配置时各操作回 404。

| 操作 | 载荷 | 结果 |
|---|---|---|
| `/v1/mail-registration:apply` | `version`、`mailboxes`（`provider`、`directory`、`enabled`） | `applied`、`version` |
| `/v1/mail:status` | 无 | 登记状态、邮箱、未确认告警、容量 |
| `/v1/mail:sync` | `mailbox_id` | 与邮件窗口的请求同步相同 |
| `/v1/mail:warnings` | `mailbox_id`、`cursor`、`limit` | `items`、`next_cursor` |
| `/v1/mail:delete` | `operation_id`、`mail_ids`（1–100） | `deleted_mails`、`freed_bytes` |
| `/v1/mail:cleanup` | `operation_id`、`mail_ids`（1–100） | `purged`、`freed_bytes` |

- 每次登记替换整套。版本更旧，或版本相同而内容不同，回 `applied: false` 和正在生效的版本。登记存在
  `<workspace>/email/.mail-zone-registration.json`。
- `directory` 只能是 `spaces/<space_id>/mail`，拼在配置的根目录后面。
- 停用在应答之前完成；启用在后台用浏览器核对账号，状态里报告 `applying`、`applied` 或带原因码的 `failed`。
- 停用的邮箱不再有新邮件进入数据区；已有的保留，仍可删除和清理。
- 拒绝的原因：`mail_conflict`（正在发送对这封邮件的回复）、`mail_receiving_paused`、`mail_incremental_unqualified`。

App 邮件方法的应答形状由 `TestLinkMailDomainVectors` 记录在 `services/link/contract/testdata/mail-domain.json`
（`SPARKCLAW_WRITE_MAIL_VECTORS=1` 重写），JingSi 拿自己的应答与它对照。

代码在 `internal/mailzone`、`internal/jingsiruntime/mail.go` 和 `internal/emailmanagement/jingsi_mail.go`。
