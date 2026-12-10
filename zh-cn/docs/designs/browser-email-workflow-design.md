# 浏览器邮箱 Workflow 设计

> Language: [English](../../../docs/designs/browser-email-workflow-design.md) | 简体中文

独立默认关闭的统一弹窗、跨邮箱事项对话及后台线程同步已进入[管理系统实施](email-management-implementation.md)。
本页继续描述现有 Workflow，不能替代新的后台管理流水线。

人工读取入口：实现已确认的[来源数据基础](email-read-design.md)：每次脚本采集一封未读
邮件，将来源文件及已校验清单存入工作区。这个人工入口不执行 Gateway 邮件 Store 提交或模型分析；脚本完成不能证明后台步骤已完成。新的未读读取尚未完整通过验收，服务商
限制与真实验证证据记录在来源设计中。
发送能力保留现有生产状态。

后台服务分工：发现、按身份采集与独立模型分析分工见[本地邮件数据设计](email-read-design.md#接收职责与执行边界)。
本页描述人工 Workflow 入口。后台发现、指定采集和独立模型分析由 `emailmanagement` 服务
管理持久 Store 任务和生命周期，不由人工 Workflow 控制。真实服务商覆盖见[实施报告](email-management-implementation.md)。

独立 `discover` / `capture` 脚本及 Gateway 内部服务入口现已落地；`capture` 必须指定目标，
不会回退到第一封未读。它们已连接独立后台队列、邮件 Store 和模型任务；本页人工 Workflow 不新增目标参数。

状态：已实现。QQ 邮箱、Outlook 和 Gmail 通过生产 SparkClaw Browser Bridge 运行确定性
Playwright CLI Handler。Phase 6 原子切换删除了原 Host-CDP Runner。Revision 2 在发送之外
增加脚本读取收件箱，保留发送 Approval 与 Unknown-outcome 语义。

## 决策

SparkClaw 在 Browser Branch 下拥有浏览器邮箱：

```text
browser
`- browser.email
   |- browser.email#read
   `- browser.email#send
```

`browser.email` 使用 Revision 2 Workflow Profile，包含 `read` 和 `send` Operation。
检查收件箱与读取未读邮件请求路由到 `read`；Reply、Forward 和 Draft 管理仍不可用。

Model 只选择受支持 Function；读取无需模型参数，发送接受一个 Recipient、可选 Subject 和 Plain-text Body。
Runtime 拥有 Provider/Account Selection、Login Admission、Browser Control Credential
Generation、Provider Script Revision、Approval、Invocation Identity 与 Result Validation。

## 支持范围

当前能力支持：

- 向一个 Recipient 发送一封新的 Plain-text Message；
- 通过脚本采集一封未读邮件及可取得的范围内二进制资源；
- 可选的单行 Subject；
- 每个 Provider 一个有效的已登录账户；
- QQ 邮箱、Outlook 和 Gmail；
- 在持久 SparkClaw Browser 中手动登录；
- 确定性只读 Login Probe 与 One-attempt Send Handler；
- 外部发送 Effect 前的一次 Exact-content Approval。

不支持邮箱搜索、Reply、Forward、Delete、Archive、显式已读状态管理、复用 Draft、
多 Recipient、CC/BCC、发送附件、HTML、Signature 或每个 Provider 多账户。实现不使用
OAuth、IMAP、SMTP、Gmail API、Microsoft Graph、Cookie Export、Profile Copy、Container
Chromium 或备用 Browser Backend。

## Routing 与 Provider Resolution

Semantic Graph 包含 `read` 与 `send` 的 `browser.email` Candidate。发送附件、Reply、
Login Check 和只要求打开 Provider Website 的请求不属于支持的邮箱操作。

Provider Selection 是确定性的：

1. 请求明确命名一个已注册 Provider Alias 时，Runtime 选择该 Provider。
2. 否则 Runtime 选择唯一启用的 Default Provider。
3. 缺少配置、命名多个 Provider 或 Default 歧义时，在 Workflow 创建前阻断。

Provider ID、Alias、Login URL、Allowed Origin、Handler Path、Source Closure Hash、Revision、
Deadline、Result Verifier 和 Send-effect Selector 位于 Controller Provider Registry。Runtime
只映射这些固定 Handler；Caller 不能提供 Script Path 或 Selector。Gateway 通过生成的投影
`services/gateway/internal/emailautomation/provider_scripts.json` 绑定该 Registry，其中
只包含每个 Provider 的 Probe/Read/Send Script ID、Revision 和预算。
`npm run sync:provider-contract --prefix tools/browser-controller` 重新生成该文件，
Controller 测试套件在两者漂移时失败；Gateway 不再重复声明 Login URL 或 Origin。

QQ 邮箱不是 Generic Browser Destination。只要求打开 QQ 邮箱的请求不会获得 Email-send
Authority。

## 收件箱读取

固定脚本 `qqmail.read`、`outlook.read` 和 `gmail.read` 在已有配置账户及新鲜准入校验下
采集一封未读邮件，采集无需模型参数。读取不请求
发送审批，也不具有发送权限。

脚本将实际来源材料持久保存到配置工作区，返回有界的清单相对引用、采集数量与状态。
清单包含不可变 ID、文件字节数和摘要、覆盖情况及缺失资料。采集上限为正文 2 MiB、
二进制资源最多 20 个、单个 25 MiB、合计 100 MiB。文件内容不内联进脚本回执。
不支持资源与采集不完整均明确记录。`script_capture` 不等于 Gateway Store 已提交邮件，
也不等于模型分析完成。

Read Script 在后台 Task Tab 中执行，沿用所有权与 Origin 校验，不能接收任意脚本路径
或 Selector。仅在完整资料已持久保存后授权标已读，其效果独立记录；打开即自动标已读
仍须保留实际观察，不能证明采集成功。当前实现边界见[来源设计](email-read-design.md)。
回复、草稿管理与通用邮箱搜索仍不在范围内。

## Login 配置

WebChat 的 `通讯工具 > 浏览器邮箱` 提供 QQ 邮箱、Outlook 和 Gmail。每个 Provider 可
Enable/Disable、设为唯一 Default、打开手动登录并运行只读 Probe。Panel 显示有界 Readiness
Metadata 和可选 Masked Account Hint。

QQ 邮箱登录校验一次批量读取两个页面标记：登录区域可见即需要登录；否则，
`/home/index` 邮箱页头部显示可见且有效的账号地址即就绪。两种状态都无法识别时，
返回页面契约错误。不再要求写信按钮、头像容器、各类登录方式同时出现，也不重复检查。
任务标签页归属和允许的域名仍由浏览器运行时核验。

Outlook 在邮箱路由下看到“新建邮件”或“邮件导航”任一入口即可就绪；Gmail 在邮箱路由
下看到写信入口即可就绪。两者均在一次 DOM 检查内收集登录状态，账号标签仅用于可选的
脱敏提示。Microsoft 或 Google 登录域名直接表示需要登录，不再枚举密码、账号选择和
验证表单。邮箱入口尚未出现时，在同一次检查内最多等待八秒供页面加载，仍未出现则
返回页面契约错误；状态明确时立即返回。

登录 Probe 的 URL 与页面证据由 Controller 在同一次 CLI 求值中返回。求值前核验任务
标签页归属与已观察到的服务商 URL，读取 DOM 前核验实时域名，并检查返回的 URL。
页面上下文失效后，仍须重新核验域名才能重试。

Gateway API：

```text
GET   /api/email/providers
PATCH /api/email/providers/{provider}
POST  /api/email/providers/{provider}/login-browser
POST  /api/email/providers/{provider}/check
```

固定 Login Origin：

| Provider | Login URL |
|---|---|
| `qq_mail` | `https://wx.mail.qq.com/` |
| `outlook` | `https://outlook.live.com/mail/` |
| `gmail` | `https://mail.google.com/` |

`打开登录浏览器` 创建 Provider Task Tab，并显式 Handoff 给 Owner。Owner 直接在浏览器中
输入 Credential 和完成 CAPTCHA/2FA，SparkClaw 不接收这些值。认证保留在 Owner-only
Persistent Profile 中，后续 Task Tab 无需 State Export 即可复用。

Durable Provider Setting 只包含 Owner ID、Provider ID、Enabled/Default Flag、固定
`default` Account ID、可选 Masked Account Hint、Readiness、Last-check Metadata、Bounded
Error Code、Version 和 Update Metadata。Memory、File 和 PostgreSQL 实现相同 Repository
Contract。

## Login Probe 边界

Login Probe 是配置与 Admission Logic，不是 Workflow Node 或 Model-visible Tool。Probe：

1. 使用共享 Browser Control Credential 获取新的 Controller CLI Session；
2. 创建一个 Allowlisted Task-owned Provider Tab；
3. 打开固定 Provider URL；
4. 检查确定性 Signed-in/Signed-out Page Marker；
5. 返回 `ready` 和可选 Masked Account Hint；
6. 只关闭自己的 Tab，并在不关闭 Chromium 的情况下 Detach。

Probe 不能 List、Open、Read、Compose 或 Send Mail。冲突 Evidence、Unexpected Origin、
Stale Task Ownership 或不完整 Page State 均 Fail Closed。已保存的 `ready` 只是历史状态，
不能绕过发送前的新 Probe。

## Workflow 前的新 Admission

每个明确 Send Request 都在 Workflow 创建前运行新 Probe。成功后冻结以下 Runtime-owned
Fact：Provider、固定 Account ID、可选 Masked Account Hint、Provider-setting Version、
Browser Control Vault Credential Generation、Probe/Send Handler Revision、Validation Time
和 Unique Send Invocation ID。

Login Required、Controller/Bridge 不可用、Handler Output 无效、Provider 歧义、配置冲突
或 Stale Credential 都会在 Workflow 前停止，不暴露 Email Tool 或 Send Approval。

## 单节点 Workflow

```text
Owner Request
  -> Semantic Route: browser.email#send
  -> Deterministic Provider Resolution
  -> Workflow 外的新只读 Login Admission
  -> browser.email r2 / email_send
       -> Model 提供 Recipient、可选 Subject 和 Body
       -> Runtime 恢复全部 Frozen Admission Binding
       -> Exact-content Owner Approval
       -> email.send
  -> Grounded Send Receipt
```

`email_send` Node 只有一次 Attempt、Dangerous Risk、Evidence Completion，Scope 仅包含
`browser.email.send`。Model-visible Schema 不包含 Provider、Account、Setting Version、
Credential Generation、Script Revision、Validation Time 和 Invocation ID；Runtime 在
ToolHub Validation 与 Policy 前恢复它们。

Model 不能选择 Provider、Account、Executable、URL、Tab、Browser Action、Retry 或 Alternate
Tool。Workflow 不包含 Login、Probe、Re-login 或 Generic Browser Node。

## Approval 与 Send 语义

`email.send` 是 Dangerous、Non-idempotent、Approval-required，并受 90 秒 Tool Deadline
限制。Approval 展示 Provider、Masked Account Hint、Recipient、Subject 和完整 Body，绑定
包含全部 Runtime-owned Admission Fact 的完整 Argument Object。Approval 后任何变化都会
阻断执行。Tool Definition 声明 `arguments_immutable`，Approval Payload 携带同一标志，
Modify 端点对此类 Approval 返回 `409`，WebChat 依据该标志而非 Tool 名称隐藏参数编辑。

调用 Script 前，Runtime 再次检查 Provider 仍 Enabled/Ready，且 Account、Setting Version
和 Browser Control Credential Generation 与 Approval 相同。发生 Drift 时必须重新请求和
审批。

每个 Send Handler 在 Effect 前验证 Recipient、Subject、Body 和唯一 Send Control。Send
Action 最多尝试一次。注册 Effect Selector 可能被激活后出现 Timeout、Target Loss、Invalid
Result、Context Loss 或 Cleanup Failure 时，结果为 `email_send_outcome_unknown`。由于邮件
可能已经发送，该结果是 Terminal 且不可重试。

Success 不返回 Subject 或 Body，只包含 Provider、`sent` Status、精确 Recipient 的 SHA-256
Digest、可选 Opaque Provider Message ID、Browser Credential Generation 和 Handler Revision。

## Script Registry 与隔离

固定 Registry 为每个 Provider 注册一个 Probe 和一个 Send Revision。六个真实 Handler 都
通过注入的 Playwright Task Runtime 运行；Handler 内不存在 Standalone stdin Entry Point 或
Process/CDP Fallback。

QQ 邮箱先核验收件人完整地址，在后台页面内向主题框发出 mousedown 以解除收件人编辑器
的焦点锁定，再执行 DOM focus 和 mouseup。等待有效收件人标签后填写其余字段，最终
要求恰好一个有效收件人标签且输入框为空。
标签可能只显示昵称。纯文本正文按编辑器的 DIV/BR 行结构还原并保留空行，避免使用受布局
影响的 `innerText`；未知编辑器结构会在发送前失败。
QQ 写信前打开“已发送”（`#/list/3`）并记录已有邮件 ID；发送后要求该文件夹新增首行，
主题摘要匹配，且紧邻原首行。返回任意邮件列表或找到旧的同内容邮件都不能判定成功。

三家邮箱发信和登录探测均在已有浏览器窗口的后台任务标签页运行。邮箱脚本不请求窗口
Handoff，也不将任务标签页切到前台。写信前 Controller 经现有 Bridge 会话发送固定的
后台输入标记，只为已附加的任务渲染器启用焦点模拟，使编辑器布局和 Playwright 原生输入
能在实际后台标签页工作。该标记不授予 Handoff，也不激活标签页或窗口；登录探测不使用
此标记。输入区焦点转换在页面内部完成，不改变浏览器窗口焦点。等待控件时要求实际可见，而非仅存在 DOM
节点。Outlook 支持 contenteditable
收件人输入区，校验已提交标签的完整地址、无残留输入且无额外收件人；Gmail 同时支持
旧 `email` 和当前 `data-hovercard-id` 收件人标签。存在新版 role=option 标签时只统计这些
标签，排除折叠视图中重复的地址摘要。Gmail 要求已发送回执且写信界面关闭。
Outlook 从“已发送”开始并记录已有行 ID；成功时要求写信界面关闭，新首行的收件人和主题
摘要匹配，且下一行是原来的首行。旧的同内容邮件或仅界面消失均不能判定成功。未知列表
布局会失败关闭；发送后缺少新增记录时仍报告结果未知，不自动重试。

读取操作将 DOM 结果和读取前后的来源校验合并到一次浏览器求值中，每次求值仍检查任务
标签页归属，字符串读取仍校验摘要。填充和按键在动作前校验最新标签列表中的来源，动作后
校验文档 URL，减少动作前重复的 URL 求值。浏览器加载和邮箱服务响应仍会影响总耗时。

发送脚本连续填写字段，再批量读取完整草稿和发送按钮状态。一次浏览器求值先同步采集
字段，再计算字符串摘要；批量 API 只接受有界读取，不允许混入点击或填充。QQ 的前置
检查和最终结果读取也采用批量方式。显式等待仅用于邮箱状态转换和发送回执，原生
Playwright 原生点击和填充自带可操作性等待；QQ 原有 500 毫秒和 1500 毫秒固定延时已移除。
每次操作仍检查任务标签页归属，发送结果不明时仍不重试。

Controller 通过 Owner-only `0600` 临时 JSON 配置传递 Message Value，确保引号、字面转义
和换行原样往返。Playwright 也会对求值结果脱敏，因此字段回读附带浏览器计算的 SHA-256；
只有摘要匹配时才恢复已知输入，单独的脱敏标记不能证明匹配。QQ 包装错误保留底层类型化
原因用于诊断。Recipient、
Subject、Body 和 Extension Credential 不出现在 argv、Log、Artifact 或 Model Output。Input
和 Result 使用严格有界 JSON Contract；Unknown Field 与 Malformed Output 会被拒绝。

每次 Invocation 拥有一个 Task Tab。Handler 只能使用注入 Runtime 提供的 Page Operation
与 Locator。Existing Owner Tab 和 Former Task Tab 不会被复用。Completion 与 Cancellation
会 Detach CLI Session、回收 Subprocess，并删除 Private Runtime Directory。

Probe Request：

```json
{
  "schema_version": 1,
  "operation": "probe",
  "invocation_id": "opaque-runtime-id",
  "provider": "gmail",
  "account": "default"
}
```

Send Request：

```json
{
  "schema_version": 1,
  "operation": "send",
  "invocation_id": "opaque-runtime-id",
  "provider": "gmail",
  "account": "default",
  "message": {
    "recipient": "recipient@example.com",
    "subject": "Optional subject",
    "body": {"format": "text", "content": "Message body"}
  }
}
```

## Failure Contract

| Code | 含义 |
|---|---|
| `email_not_configured` | 请求的/默认 Provider 未启用。 |
| `email_login_required` | 需要手动登录。 |
| `email_account_ambiguous` | Provider 或 Default Selection 有歧义。 |
| `email_provider_unavailable` | Controller、Bridge 或 Script Runtime 不可用。 |
| `email_page_contract_changed` | Provider Evidence 不再匹配 Handler Contract。 |
| `email_invalid_input` | Recipient、Subject、Body 或 Runtime Binding 无效。 |
| `email_draft_conflict` | Existing Draft State 使新发送不安全。 |
| `email_draft_verification_failed` | 无法验证 Compose Value，不激活 Send。 |
| `email_send_control_unverified` | 无法唯一验证 Send Control。 |
| `email_send_outcome_unknown` | 邮件可能已发送，绝不自动重试。 |
| `email_script_timeout` | Send Effect 前 Probe Timeout。 |
| `email_script_invalid_output` | Provider Handler 违反严格 Result Contract。 |
| `email_admission_stale` | Admission 后配置或 Credential Generation 发生变化。 |

Selector、Page Text、Raw Diagnostic、Profile/Socket Path、Page ID、Task Identity、Token 和
Cookie 不进入 Public Setting 或 Error Payload。

## 验收边界

- Catalog 与 Semantic Routing 暴露独立的 Read 和 Send Operation。
- Provider Resolution 和 Admission Fact 保持 Runtime-owned。
- Workflow 创建前必须通过新的只读 Probe。
- Workflow 只暴露一个 Email Tool，不暴露 Generic Browser Tool。
- Send Approval 绑定 Exact Content 与全部 Frozen Admission Fact。
- Read 将一封邮件来源保存为文件并返回有界采集回执，不请求发送审批。
- Approval 后重新检查 Provider Setting 与 Credential Generation。
- Send 最多尝试一次，Unknown Outcome 绝不重试。
- 每个 Provider Operation 使用一个 Bridge-allowlisted Task Tab。
- Existing Owner Tab 永远不会被选中、读取、修改或关闭。
- 不存在 Container Chromium、Cookie/Profile Copy、CDP Path 或 Browser Fallback。
- QQ 邮箱不进入 Generic Destination Registry。
- Provider Setting 在 Memory、File 与 PostgreSQL Store 中行为一致。

发送附件、Reply、Draft 或 Multi-account 支持需要独立 Capability 与 Product Contract，
不得作为未经评审的模式加入 `browser.email` r2。
