# 邮件用户脚本：处理器契约

> 语言：简体中文 | [English](../../docs/mail-userscripts-contract.md)
>
> 状态（2026-11-27）：App-CLI 退役后已在 work2 生产环境运行（[迁移记录](app-cli-retirement-automation-script-migration.md)），
> MCP 执行器是唯一的邮件执行器。QQ 的 `probe`、`discover`、`capture` 与时间线轮次已在真实邮箱上运行。
> 本文是 `tools/mail-userscripts` 与 Gateway
> `internal/emailautomation`（MCP 执行器）之间的契约。
> 修改时须同时改两侧并更新修订号。

## 1. 脚本

每个服务商（`qq_mail`、`gmail`、`outlook`）安装为**两个**用户脚本，由
`tools/mail-userscripts/build.mjs` 生成到 `tools/mail-userscripts/dist/`：

| 文件 | 授权 | 运行时机 | 作用 |
| --- | --- | --- | --- |
| `<provider>-mail-reader.user.js` | `none` | `document-start` | 从 App-CLI 移植的 Network Reader（`window.SparkClawMailReader`，版本 `0.2.0`）和处于休眠的页面观察器。它必须在沙箱外运行，因为它要包装页面自身的 `fetch`、`XMLHttpRequest` 和 `WebSocket`。 |
| `<provider>-mail-handlers.user.js` | `GM.mcp`、`GM_getValue`、`GM_setValue`、`GM_xmlhttpRequest`；`@connect 127.0.0.1` | `document-end` | 用 `GM.mcp.register` 注册 MCP 处理器。通过 `unsafeWindow.SparkClawMailReader` 访问 Reader，通过 `unsafeWindow.__sparkclawMailObserver` 访问观察器队列。 |

两个脚本都带有 `@noframes`、该服务商的 `@match` 源和 `@version <revision>`。
`dist/manifest.json` 记录每个文件的 SHA-256 和修订号。构建还会写出 Gateway 投影
`services/gateway/internal/emailautomation/mail_userscripts.json`
（`script_revision`、处理器名称、登录 URL、源，以及来自 `src/providers.mjs` 的每个服务商操作的
脚本 ID、修订号和 Gateway 截止时间）；它是 Gateway 唯一的邮件脚本契约。检查模式（`npm run check`）
在两者任一过期时失败。操作修订号参与准入绑定，因此修改它需要与 Gateway 配对发布。

六个脚本共用一个修订号字符串，例如 `"mail-userscripts.1"`。任何生成字节发生变化时修订号都要
变更。

## 2. 信封

每个处理器以操作名注册（`probe`、`discover`、`collect_page`、
`capture`、`read`、`enumerate_thread`、`mark_read`、`observe`、`send`）。每个处理器自行校验
`params`（扩展不强制执行 `inputSchema`），并且**返回**以下信封——对已知情况绝不抛出异常：

```json
{
  "envelope": 1,
  "script_revision": "mail-userscripts.1",
  "provider": "qq_mail",
  "operation": "discover",
  "result": {}
}
```

`result` 是下文的操作结果，或者错误结果：

```json
{"schema_version": 1, "status": "error", "provider": "qq_mail", "code": "email_login_required"}
```

`code` 须匹配 `^[a-z0-9_]{1,64}$`，取自 Gateway 已有映射的词表
（`emailautomation/script_contract.go` 中的 `scriptErrorCodes` 以及规范的 `email_*` 错误码）。
抛出的异常到达 Gateway 时是一次 MCP `failed` 调用；Gateway 对读取类操作将其视为
`email_provider_unavailable`，对发信则视为**未知**。

如果信封中的 `script_revision`、`provider` 或 `operation` 与请求不一致，Gateway 拒绝该信封。
结果中从不包含邮件正文、原件或附件字节，只包含元数据。

## 3. 公共参数

所有处理器收到的 `input` 对象与 App-CLI 脚本收到的相同（`schema_version: 1`、
`operation`、`invocation_id`、`provider`、`account: "default"`、各操作字段），另加：

| 字段 | 含义 |
| --- | --- |
| `operation_id` | Gateway 的操作标识；等于 MCP `callId`。 |
| `save_directory` | `GM.mcp.saveFile` 使用的相对目录（`mail/<hex>`），只出现在需要保存文件的操作中。 |

处理器必须以 `invalid_request` 拒绝未知的顶层字段（发信时为
`email_send_invalid_input`）。

## 4. 读取侧处理器

服务商 URL、模板、解析和身份核验仍只归 Reader 所有。处理器把 App-CLI 的页面编排
（`lib/network-reader.mjs`、`read.mjs`、`runtime/mail-page.mjs` 中的轮次准备）移植到页面内。

在每个指定了账号的接收侧操作之前，处理器先运行 Reader 的
`resetRound({account_address})`（即 App-CLI 的 `prepareMailRound`），最多等待 5 秒，直到 Reader
就绪且账号身份完成加载。

### 4.1 `probe`

输入：`{schema_version, operation: "probe", invocation_id, provider, account}`。
结果：`{schema_version: 1, status: "ready", provider, account_hint?}`；`account_hint` 的掩码方式
与 App-CLI 完全相同（最多保留开头两个字符，接 `***@`，域名小写）。
页面未登录 → `email_login_required`；源不正确 → `email_provider_origin_invalid`。

### 4.2 `discover`、`enumerate_thread`

输入和结果与 App-CLI 完全相同（`read.mjs` 中的 `discoverEmail`、`enumerateThread`）。续传标记
格式（`n1:` base64url JSON、`<sha256>:<offset>`）不变，因此 Gateway 已持久化的续传标记仍然有效。
SHA-256 使用 `crypto.subtle` 计算。

### 4.3 `capture` 和 `read`

输入与 App-CLI 相同，另加可选的 `pinned`：

```json
"pinned": {"account_address": "...", "provider_message_id": "...", "provider_selection_id": "...", "folder": "inbox"}
```

当 Gateway 的单次调用采集日志中已记有选中的身份时，Gateway 发送 `pinned`，使重试重新选中同一
封邮件（即 App-CLI 的日志钉选）。处理器像 App-CLI 一样运行
`collectUnread` / `collectNetworkListed`，然后获取原件（§6），并返回：

```json
{"schema_version": 1, "status": "collected", "provider": "gmail",
 "message": {"account_address": "a@example.com", "provider_message_id": "...",
             "provider_selection_id": "...", "provider_thread_id": "...", "provider_native_id": "...",
             "folder": "inbox", "received_at": "2026-11-27T01:02:03Z", "read_state": "unread",
             "rfc_message_id": "<...>"},
 "original": {"fileId": "...", "path": "/abs/Downloads/automation-script/mail/<hex>/message.eml",
              "size": 1234, "sha256": "sha256:<hex>", "mimeType": "message/rfc822"}}
```

`status: "empty"`（无 `message`、无 `original`）只允许出现在未钉选且不带 `sent_match` 的 `read`
中。日志、暂存、`capture.json`、索引指针和回执由 Gateway 写入
（App-CLI `read-capture.mjs` 的文件逻辑，现为 `emailautomation/capture_store.go`）。

### 4.4 `collect_page`

输入为 App-CLI 的 `collect_page` 输入加 `save_directory`。处理器执行 App-CLI 的发现步骤
（`collectEmailPage.discover`），然后对每个不在 `discovery.skip_provider_message_ids` 中的目标
（加上 `retry_targets`；保留目标使用 `prepareRetainedOriginal`）选中并保存其原件。单个目标失败
不会中止整页。结果：

```json
{"schema_version": 1, "provider": "outlook", "account_address": "...",
 "discovery": { "...": "App-CLI discovery object" },
 "captures": [{"target": {}, "message": {}, "original": {}}],
 "failures": [{"target": {}, "error_code": "email_capture_invalid",
               "failure_scope": "mail_specific", "qualified": true}]}
```

`failure_scope` 和 `qualified` 沿用 App-CLI 的 `pageFailure`。`page_id`、`status`、
`observed_at`、批次日志和每张回执都由 Gateway 计算，因此重放的结果会产生相同的 Store 输入。

### 4.5 `mark_read`

输入与 App-CLI 相同（`target`、`committed_capture`），另加 `confirm_only: boolean`。
`read-state.json` 归 Gateway 所有：当上一次尝试可能已发出远端写入时，Gateway 发送
`confirm_only: true`。处理器重新选中钉选的目标（不采集），并调用 Reader 的
`markRead` 或 `confirmRead`。结果：`{schema_version: 1, provider, target, read_state, observed_at}`，
其中 `read_state` ∈ `read`、`unknown`。

### 4.6 `observe`

输入：`{schema_version: 1, operation: "observe", invocation_id, provider, account: "default",
account_address, observer_id}`。

Reader 脚本在 `document-start` 时安装页面观察器（App-CLI `runtime/mail-observer-page.mjs`，
以 `mail-notification-rules.mjs` 作为分类器），处于休眠状态。`observe` 为 `account_address`
激活它，每个文档只激活一次，并返回
`{schema_version: 1, status: "watching", provider, document, sequence}`。

每条观察结果用 `GM.mcp.report(value)` 发送（不绑定调用），其中 `value` 是 App-CLI 的观察结果：
`{observer_id, document, sequence, kind, account_ok, reason?, targets?}`，`kind`
∈ `document`、`liveness`、`channel_open`、`channel_closed`、`degraded`、`mailbox_changed`。
一个文档的第一个事件为 `kind: "document"`、`sequence: 1`。15 秒一次的 `liveness` 心跳也会转发，
以保持序号连续。原因未知的 `mailbox_changed` 以及任何未知类型，都以 `degraded` 转发，原因为
`unclassified_notification`；无效的 `targets` 被丢弃，变更信号保留。当页面队列丢弃事件时，处理器
先报告 `{kind: "degraded", reason: "buffer_overflow", dropped}`，其中 `dropped` 为累计总数。Gateway
用 `script_results({tabId, scriptId, afterSeq})` 读取报告；出现序号缺口、新文档、`dropped` 增长
或重连时，转为 `resync_required`，Gateway 运行常规对账。

## 5. `send`

输入为 App-CLI 的托管发信输入（`mode`、`account_address`、`reply_target`、`message.to`、
`message.cc`、`subject`、`body`），附件为
`{name, size_bytes, sha256, url}`（§7），另加 `operation_id`。`mode: "reconcile"` 为只读。

结果：

| `status` | 字段 | 含义 |
| --- | --- | --- |
| `sent` | `recipient_digest`、`provider_message_id?`、`provider_thread_id?` | 服务商返回了回执 |
| `not_sent` | `recipient_digest`、`rejection: {reason, provider_code}` 或 `pre_dispatch: {reason}` | 提交前被拒绝，或被列出的服务商错误码拒绝 |
| `unknown` | `recipient_digest`、`reason?` | 可能已经提交 |

`recipient_digest` 为 `JSON.stringify({to, cc})` 的 `sha256:` 摘要，与 App-CLI 相同。旧式单收件人
请求以 `mode: "compose"`、`to: [recipient]` 发送；已核验的邮箱地址由 Gateway 提供。
`pre_dispatch.reason` 取值为 `EMAIL_ATTACHMENT_UPLOAD_UNVERIFIED`、`EMAIL_ATTACHMENT_UPLOAD_FAILED`、
`EMAIL_ATTACHMENT_UNVERIFIED`、`BROWSER_EXTENSION_UNAVAILABLE`、
`EMAIL_ATTACHMENT_CONTROL_UNAVAILABLE`、`EMAIL_DRAFT_FIELDS_UNVERIFIED` 之一。`rejection.reason` 为
`PROVIDER_LOGIN_REJECTED`、`PROVIDER_PARAMETER_REJECTED` 或 `PROVIDER_TEMPORARILY_REJECTED`。
`not_sent` 的证明由 Gateway 自行构建；脚本从不接触台账数据。

**页内标记。** 在不可撤销的提交之前，处理器立即保存
`GM_setValue("send:" + operation_id, {state: "submitting", at})`，收到回执后保存
`{state: "sent", receipt}`。如果一次 `send` 调用（非 `reconcile`）的 `operation_id` 已有标记，则
返回已保存的回执作为 `sent`，或者返回 `unknown`，不操作页面。处理器在启动时清除超过 30 天的标记。

**对账（reconcile）** 用与 App-CLI 相同的证据查找已发送文件夹，找到则返回带服务商 ID 的 `sent`，
找不到则返回 `unknown`。它从不返回 `not_sent`。

任何提交之前的错误（草稿核验、收件人编辑器、发送控件）使用 §2 的错误结果和 App-CLI 的错误码；
Gateway 将其映射到现有的草稿失败码。

当前处理器中的服务商策略：

| 服务商 | 发信 | `sent` 的证据 | 已知限制 |
| --- | --- | --- | --- |
| QQ | 单收件人、无抄送、无附件的撰写通过 Reader 走原生 `qq_sendmail_v1`；其余情况走 App-CLI 的 DOM 流程 | 响应中的成功标志以及 `mailid` 和 `messageid`；DOM 流程：已发送列表首行出现主题摘要相同的新行 | 附件使用撰写界面的文件输入框；回复会在 QQ 自身的阅读视图中打开收件箱第一页里的目标邮件，更早的邮件或其他文件夹中的邮件返回 `email_reply_target_unverified` |
| Gmail | App-CLI 的 DOM 流程，使用合成事件；回复走 Gmail 的 hash 路由 | 撰写窗口关闭并出现新的 "Message sent" 提示 | 收件人标签和正文的合成事件未经真实环境验证；假定撰写根节点中只有一个文件输入框 |
| Outlook | OWA 自身的 `CreateItem` / `SendAndSaveCopy`（来自 `mail-collection`） | `ResponseClass: Success`、一个条目、响应后邮箱身份不变 | 附件以 `email_attachment_control_unavailable` 拒绝；只能回复收件箱中的目标；不返回服务商 ID |

对账使用 QQ 的已发送查找（单收件人、无抄送），其余情况只用页内标记；没有标记时返回 `unknown`。

Outlook 兼容修复（修订 10）：通过 OWA 的 Rspack 或 Webpack 模块入口解析原生能力。
从缓存启动时，读取当前邮箱的原生文件夹状态，要求主文件夹树已完整加载；部分加载、
其他邮箱或层级不完整时仍拒绝收信。发送和原文下载使用同一模块入口选择规则。
账号核验、发送前标记与未知结果保护保持不变。

修订 11 使用已核验邮箱的原生默认 SMTP 别名作为 Outlook 发件地址，内部账号标识
仍用于账号核验。回执对账始终读取原发送操作的标记，即使本次只读查询使用了新的
调用编号。缺少回执时仍保留未知结果，不允许自动重发。

修订 12：回复时，如果预填的收件人栏已经正好是要求的地址，且没有未完成的输入，就保留原样。
Gmail 的收件人标签没有删除控件（中文界面下唯一带标签的元素是提示"按 Delete 键可移除此条状标签"），
也不响应合成的 Delete 和 Backspace，所以先清空再重填会让每次 Gmail 回复都以
`email_recipient_verification_failed` 失败。收件人不同的栏仍会清空后重填，最后的回读仍检查所有字段。

修订 13 和 14 修复了经批准的实发中发现的 QQ 带附件写信问题（带附件时 QQ 走写信界面，而不是原生请求）。
正文回读现在把单位矩阵 `matrix(1, 0, 0, 1, 0, 0)` 视为无变换，并接受绝对定位、透明、不可交互的伪元素：
QQ 编辑器根节点同时具有这两点（`::before {content: "n"; color: transparent}`），导致回读退回 `innerText`，
每个空行被多算一次。QQ 发送的是草稿状态里的主题，而不是输入框的值：在没有系统焦点的邮箱窗口里，
输入的主题留在输入框中，状态却仍为空，QQ 于是把第一个附件的文件名当作主题发出。修订 14 通过草稿自身的
`updateData` 写入主题，并从草稿状态回读，且仅在输入框显示相同文字时才算通过。修订 13 还补发了合成的
`focus` 和 `focusin` 事件，这并没有更新草稿状态，修订 14 已将其移除。

修订 15 识别 Outlook 的 `MailComposeActions` 加载器中嵌套的 Rspack 回调，先加载外层声明的代码包，
再查找发送服务。OWA 可把默认地址选择逻辑拆到另一个模块。脚本会验证构造 SMTP 发件人的函数
确实调用了导入的地址选择函数，同时兼容原来的内联实现。找不到匹配或匹配不唯一时，在写入提交标记前停止。
获取原生发件人时仍只传入已核验的邮箱。

## 6. 原件

Reader 的 `prepareOriginal` / `prepareRetainedOriginal` 把原件保留在页面中，对小邮件返回
`inline_base64`，否则返回 blob 锚点 `#sparkclaw-mail-original`。处理器取得字节（解码内联数据，
或对 blob URL 执行 `fetch(anchor.href)`），用 `crypto.subtle` 计算 SHA-256，检查大小，并检查
`message.rfc_message_id`（存在时）与 `Message-ID` 头一致，然后这样保存：

```js
GM.mcp.saveFile({name: 'message.eml', directory: params.save_directory + '/' + index,
                 data: blob, mimeType: 'message/rfc822'})
```

`index` 是从零开始的采集序号（`capture`/`read` 为 `0`）。返回的 `path` 和 `size` 复制到
`original` 中；`sha256` 由处理器自行添加。超过 16 MB 的原件以 `source_too_large` 失败
（在 `collect_page` 中为单目标失败）。

Gateway 只接受位于 `file_storage` 的 `<downloadDirectory>/<directory>/mail/` 之内、且不含符号
链接的 `original.path`，并在移动文件前重新计算大小和 SHA-256。

## 7. 附件

Gateway 从回环监听器为每个暂存附件提供一次下载：
`http://127.0.0.1:<port>/mail-attachments/<operation_id>/<index>?token=<token>`。令牌只能使用
一次，随操作结束而失效。处理器用 `GM_xmlhttpRequest`（`responseType: 'arraybuffer'`）获取，
在产生任何服务商侧效果之前核验 `size_bytes` 和 `sha256`，然后把 `File` 设置到撰写界面的文件
输入框（QQ、Gmail），并等待 App-CLI 的附件行证据。Outlook 附件暂不支持（§5）。

撰写时每个文件暂存在工作区根目录下，记录的是相对该根目录的路径
（`.sparkclaw-mail-send-<hex>/<index>/<name>`）。附件端点通过 `os.Root` 在同一根目录下打开它，
因此不会读到工作区以外的文件。2026-11-30 之前，端点按 Gateway 进程的当前目录去打开这个相对路径，
每个真实附件都返回 410，所有带附件的发送都在提交前以 `email_attachment_invalid` 失败。

## 8. Gateway 侧

| 关注点 | 文件 |
| --- | --- |
| MCP 会话、标签页与脚本查找、调用与轮询 | `emailautomation/mcp_host.go` |
| 基于 MCP 的 `ScriptRunner`：probe、discover、会话串、标记已读、登录 | `emailautomation/mcp_runner.go` |
| `read`、`capture`、`collect_page` 及其日志 | `emailautomation/mcp_capture.go` |
| 采集布局、清单、指针、恢复（移植自 `read-capture.mjs`） | `emailautomation/capture_store.go` |
| `send` 与对账 | `emailautomation/mcp_send.go` |
| 基于报告的观察器传输 | `emailautomation/mcp_observer.go` |
| 发信台账 | `store/email_send_operation.go`（记录类型 `send_operation`，Postgres 迁移 `0025`）、`emailautomation/send_ledger.go` |
| 附件端点 | `emailautomation/attachment_server.go` |
| 组装与重启恢复 | `cmd/sparkclaw/mail_runner.go` |

脚本所依赖的 Gateway 行为：

- 同一服务商的处理器调用串行执行，因为 Reader 每个文档只保留一份轮次状态。
- `dispatched` 在 `script_call` 之前立即写入台账，因此在受理与后续写入之间发生崩溃时，结果只会
  表现为 `unknown`，绝不会是 `not_sent`。
- 被 MCP 服务拒绝的调用（工具错误、未知标签页）为 `not_sent`；请求写出之后的传输失败、结果
  丢失、超时、`failed` 或 `cancelled` 调用、无效信封或修订号不同的脚本，均为 `unknown`。
- 调用日志中已有已提交回执的 `read` 和 `capture` 直接返回该回执，不再调用页面；App-CLI 在这种
  情况下会重新观察已读状态。
- `mark_read` 写入 `read-state.json`（调用前为 `pending`，调用后为 `confirmed` 或 `unknown`），
  并在 `pending` 或 `unknown` 状态之后发送 `confirm_only`。
- 读取侧的调用 ID 由调用派生，因此在扩展的五分钟保留期内重试，会复用保留的结果及其文件。

## 9. 配置

Gateway 配置中的 `adapters.browserAutomation.mailScripts`。设置 `tokenFile` 后邮件浏览器自动化才可用；
未设置时邮件操作返回 `email_not_configured`。

| 字段 | 默认值 | 含义 |
| --- | --- | --- |
| `endpoint` | `http://127.0.0.1:5678/mcp` | 以 `--http` 模式运行的 Automation Script MCP 服务；仅限回环地址 |
| `tokenFile` | — | Bearer 令牌文件的绝对路径，权限 `0600` |
| `socketPath` | — | 承载该端点的 Unix 套接字（供容器内 Gateway 使用的宿主机转发） |
| `attachmentSocket`、`attachmentURL` | — | 附件端点监听的 Unix 套接字，以及浏览器访问它的回环地址 |
| `downloadDirectory` | — | Gateway 视角下的浏览器下载根目录，在扩展确认之前使用 |
| `pollIntervalMs` | `750` | `script_results` 轮询间隔的上限 |

环境变量覆盖：`SPARKCLAW_MAIL_SCRIPTS_ENDPOINT`、`SPARKCLAW_MAIL_SCRIPTS_TOKEN_FILE`、
`SPARKCLAW_MAIL_SCRIPTS_SOCKET`、`SPARKCLAW_MAIL_SCRIPTS_ATTACHMENT_SOCKET`、
`SPARKCLAW_MAIL_SCRIPTS_ATTACHMENT_URL`、`SPARKCLAW_MAIL_SCRIPTS_DOWNLOAD_DIRECTORY`。宿主机安装见
`scripts/mail_mcp.py`（参见[浏览器组件](browser-components.md)）。
