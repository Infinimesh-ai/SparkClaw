# App-CLI 退役：邮件改走 Automation Script MCP

> 语言：简体中文 | [English](../../docs/app-cli-retirement-automation-script-migration.md)
>
> 日期：2026-11-27。状态：**已切换，App-CLI 已删除**（2026-11-27）。work2 上所有邮件操作经由
> Automation Script MCP 运行；App-CLI 代码、发布固定、Controller 宿主与 Gateway runner 均已删除。
> 处理器契约及移植中发现的偏差见[邮件用户脚本：处理器契约](mail-userscripts-contract.md)；执行记录见 §14，
> 线上记录与当前待定项（2026-11-30 更新）见 §15。
> 核对的源码：SparkClaw `main` `89b36214`、
> App-CLI 发布 `0.3.0-sparkclaw.41`、Automation Script `8d98fa3f` 及本地 `mail-collection` 项目。
> 所有者决定（2026-11-27）：项目处于开发阶段，接受迁移成本，App-CLI 完全退出架构，发信也一并迁出。
> 本文为 SparkClaw 本地工作，不涉及项目簇协调。

## 1. 决定

邮件的浏览器操作从 App-CLI 迁到 Automation Script 扩展管理的用户脚本。Gateway 通过扩展的
MCP 服务调用脚本、接收 JSON 结果，并导入脚本保存的文件。迁移结束时删除 App-CLI、其执行器、
台账、发布钉死配置，以及 Browser Controller 中只为 App-CLI 存在的部分。

全程遵守三条规则：

1. **持久状态只归 Gateway。** 发信下发记录、操作标识、未知结果的裁决都保存在 Gateway 数据库。
   扩展的结果只在内存保留五分钟，只当作传输通道。
2. **邮件仍然只走浏览器网络。** 不引入 IMAP、SMTP、OAuth 或邮箱服务商 API。脚本使用已登录
   网页客户端自身的请求，与现在的 Network Reader 相同。
3. **现有界面不变。** 邮件页面、草稿裁决入口、设置和登录入口保留原组件和行为。迁移期间某项
   能力暂不可用时，保留入口并禁用操作。

不受影响：通用浏览器操作（`page.*`、`tabs.*`）、AI 对话导出、桌面客户端内嵌 Controller、连接层。

## 2. 现状

目前一次邮件操作经过以下环节：

```text
Gateway emailautomation
  → browsercontrol HTTP 客户端
  → Browser Controller /v1/run-script
  → AppCLIClientFactory → MailboxClient → ProductClient
  → python -m app_cli --machine → executor.sock → 执行器服务
  → POST /v1/application-host（回调 Controller）
  → HostPage → Playwright CLI → Browser Bridge → Chromium 页面
  → Tampermonkey Network Reader（window.SparkClawMailReader）
```

App-CLI 提供两类能力：

| 角色 | 内容 | Gateway 中的使用方 |
| --- | --- | --- |
| 页面操作 | `qq_mail`、`gmail`、`outlook` 各九个操作：`probe`、`discover`、`collect_page`、`capture`、`read`、`enumerate_thread`、`mark_read`、`observe`、`send`（含回复和只读的 `reconcile`） | `emailautomation`、`emailmanagement` |
| 发信安全 | `op3` 操作号、epoch 的排空与封存、下发台账、`ack_result`、`resolve`、查询结果 | `emailmanagement/compose.go`、`lifecycle_maintenance.go` |

桌面客户端不打包 App-CLI 运行时，只带三份从 App-CLI 包中抽出的 Reader 用户脚本
（`apps/desktop/src/preload/managed-scripts.cjs`）。

## 3. 目标架构

```text
Gateway emailautomation（脚本执行器）
  → internal/mcpclient（Streamable HTTP、Bearer 令牌、127.0.0.1）
  → Automation Script MCP 服务（--http）
  → Automation Script 扩展
  → 已登录邮箱标签页中的 SparkClaw 邮件脚本（GM.mcp 入口）

文件：脚本 → GM.mcp.saveFile → 浏览器下载目录 → Gateway 导入
事件：脚本 → GM.mcp.report → Gateway 轮询 script_results(afterSeq)
```

| 部分 | 归属 | 变化 |
| --- | --- | --- |
| `emailmanagement`（存储、MIME、时间线、草稿、界面接口） | Gateway | 生命周期维护改为发信台账（§7），其余不变 |
| `emailautomation` | Gateway | 对上的 Go 接口不变，下层执行器按 MCP 重写 |
| `browsercontrol` | Gateway | 删除 `script.go`、`lifecycle.go`、`mail_observer.go`，保留通用会话代码 |
| Browser Controller | `tools/browser-controller` | 删除邮件路由和 App-CLI 客户端，保留通用操作 |
| 邮件用户脚本 | `tools/mail-userscripts`（新增） | 从 App-CLI 的 Reader 和发信模块移植 |
| Automation Script 扩展与 MCP 服务 | 独立仓库，钉死构建 | 取代 Tampermonkey 作为受管脚本管理器 |
| App-CLI | — | 移除 |

## 4. Gateway 依赖的 MCP 约定

依据 `automation-script/mcp/README.md`（`8d98fa3f`）核对。

| 工具 | 用途 |
| --- | --- |
| `tabs_list` | 找到某邮箱账号对应的已授权标签页 |
| `script_handlers` | 确认预期入口和脚本修订号已注册 |
| `script_call` | 以 `callId`、`params`、`wait:false` 调用入口 |
| `script_results` | 按 `callId` 轮询单次调用；按 `afterSeq` 轮询上报 |
| `script_files` | 结果丢失时找回文件信息 |
| `file_storage` | 读取保存目录和已确认的下载根目录 |

决定设计的限制：

| 限制 | 结果 |
| --- | --- |
| `script_call` 最多等待 25 秒 | 所有调用使用 `wait:false`，Gateway 轮询 `script_results`，直到脚本约定中的操作期限 |
| 结果和文件信息在内存保留 5 分钟；扩展重启、断开连接或关闭标签页即丢失 | 读类操作结果丢失时重试；发信结果丢失时记为 `unknown`，绝不重试（§7） |
| `callId` 只在结果保留期间去重 | 持久幂等由 Gateway 和脚本自身的持久标记实现 |
| 参数、结果和上报各限 256k 字符 | 正文、原件和附件不经过 JSON，只传元数据 |
| `saveFile` 单文件 16 MB、同时 4 个，保存到浏览器下载目录 | 见 §6.3 |
| 调用超时后页面内代码继续运行 | Gateway 不因超时用新 ID 重发有副作用的操作 |
| 页面刷新会取消未完成调用 | 按结果丢失处理 |

MCP 请求成功不等于脚本成功：Gateway 必须检查 `result.status` 和入口自身的结果字段。

## 5. 邮件用户脚本

### 5.1 来源

脚本在 SparkClaw 的 `tools/mail-userscripts` 下编写，每家邮箱一份，由共享模块构建。页面逻辑
从 App-CLI 移植，这部分逻辑已在 work2 上验证过：

- `assets/mail/*-mail-reader.user.js` 和 `userscripts/lib/reader-core.mjs`（观察请求、学习原生
  请求模板、下载原件）；
- `applications/mail/*-send.mjs`、`lib/native-send.mjs`、`userscripts/lib/qq-sendmail-v1.mjs`
  （QQ 原生发信；Gmail 和 Outlook 发信）；
- `applications/mail/lib/read-capture.mjs` 和 `*-login-probe.mjs` 中在页面内运行的部分。

`mail-collection` 作为参考：Automation Script 接口用法、Outlook 原生 `CreateItem` 发信、Gmail
原件下载。其脚本不直接采用：它们使用较早的 `GM_saveFile` / `GM_reportResult` 名称，发信脚本
轮询本地服务而不是响应 `script_call`，并且都不支持上传附件。

App-CLI 在 Node 或 Python 中运行、不需要页面的逻辑移到 Go：写采集清单、暂存附件、通知规则、
准入缓存。

### 5.2 入口

每份脚本声明 `@grant GM.mcp`、`@grant GM_getValue`、`@grant GM_setValue`、
`@grant GM_xmlhttpRequest` 和 `@connect 127.0.0.1`，并用 `GM.mcp.register` 为每个操作注册一个
入口。入口名与现有操作名相同，因此 `provider_scripts.json` 仍是每家邮箱九个操作，
`emailautomation/provider.go` 中的注册表检查保留。

| 操作 | 入口结果 | 文件 |
| --- | --- | --- |
| `probe` | 登录状态、账号身份 | — |
| `discover` | 邮件引用和游标 | — |
| `collect_page` | 时间线页；通过 `report` 报告进度 | 每封邮件一份原件 |
| `capture` / `read` | 邮件元数据、文件回执 | 原件 |
| `enumerate_thread` | 会话成员 | — |
| `mark_read` | 结果及邮箱侧证据 | — |
| `observe` | 启动或确认页面监听；事件通过 `GM.mcp.report` 上报 | — |
| `send` | 回执，或 `unknown`（§7） | 读取暂存附件（§6.2） |
| `send` 且 `mode: reconcile` | 只读查询已发送 | — |

扩展不按 `inputSchema` 校验，每个入口自行校验参数。每个结果带 `script_revision`，与约定不一致
时 Gateway 拒绝该结果。

`provider_scripts.json` 中的 `app` 和 `command` 字段改为 `handler`；`timeout_ms` 仍作为
Gateway 侧的期限。

## 6. 文件

### 6.1 采集

1. 脚本下载原件，在页面内计算 SHA-256，以目录 `mail/<操作号>/` 调用 `GM.mcp.saveFile`。
2. 入口为每个文件返回 `{fileId, path, size, sha256, mimeType}`。
3. Gateway 只接受解析后位于 `file_storage` 所报告的 `<下载根目录>/<目录>/mail/` 之内的路径，
   拒绝符号链接，并重新计算大小和 SHA-256。
4. Gateway 把文件移入现有布局
   `email/YYYY/MM/DD/<scope>/<mailbox>/<mail>/source/<capture>/`，并自行写入 `capture.json`。
   `capture_verify.go` 及其下游读取的清单与现在相同。
5. 导入后删除该操作的保存目录。启动时清理中断操作留下的目录。

在 work2 上 Gateway 与浏览器同机，下载目录可直接读取。Gateway 启动时读取 `file_storage`，
下载根目录尚未确认或不可读时拒绝邮件操作。

### 6.2 发信附件

附件内容无法通过 MCP 参数送入页面。Gateway 现在已把发信附件暂存到
`.sparkclaw-mail-send-<hex>/`，另外增加一个只监听本机的端点，每个文件一个地址，使用与操作号
绑定、随操作过期的一次性令牌授权。`send` 参数为每个附件携带 `{name, size, sha256, url}`。
脚本用 `GM_xmlhttpRequest` 逐个取回，核对大小和 SHA-256，再通过邮箱自身的上传请求（QQ、
Outlook）或写入写信输入框的 `File`（Gmail）附加。

附件发信必须在发信切换（§10，M4）之前达到与 App-CLI 相同的能力。

### 6.3 大小限制

`saveFile` 的 16 MB 上限是我们自己扩展分支中的常量。M0 测量现有存储中最大的原件。如果存在
超过 16 MB 的原件，在 M2 之前在分支中提高上限；否则超限原件以 `source_too_large` 失败，并通过
现有失败提示显示。

## 7. Gateway 发信台账

它取代 `op3` 操作号、epoch、排空与封存、`ack_result`、授权头和 App-CLI 台账。这些机制是为了
让两个有状态进程保持一致；状态只有一个主人后不再需要。

**标识。** 每次发信尝试一个操作号，由 Gateway 生成，在下发之前写入草稿。它同时作为 `callId`
并放入 `params`。

**状态**，保存在以操作号为键的新表中：

| 状态 | 写入时机 | 含义 |
| --- | --- | --- |
| `reserved` | `script_call` 之前 | 尚未到达页面 |
| `dispatched` | `script_call` 返回 `pending` 之后 | 页面随时可能执行 |
| `sent` | 入口返回邮箱回执 | 终态 |
| `not_sent` | 入口在提交前明确拒绝 | 终态；可创建新的尝试 |
| `unknown` | 结果丢失、超过期限，或入口报告提交结果不明 | 需要核对或由所有者裁决 |

**规则。**

1. `dispatched` 的操作不会被自动代码再次下发，无论使用什么 ID。
2. `script_call` 在被接受之前失败（连接被拒、4xx），状态回到 `not_sent`。失败情况不明确
   （请求写出后连接中断）时记为 `unknown`。
3. Gateway 启动时，所有 `reserved` 记录改为 `not_sent`，所有 `dispatched` 记录改为 `unknown`。
4. `unknown` 只有两种结束方式：只读的 `reconcile` 入口在已发送中找到该邮件（→ `sent`），或
   所有者通过现有裁决入口处理（`confirmed_sent`、`confirmed_not_sent`、`accept_unknown`）。
   核对没有找到邮件不能证明 `not_sent`。

**页面内的第二道保护。** 在不可逆的提交之前，脚本用 `GM_setValue` 写入操作号。入口收到已标记
的操作号时，有回执则返回保存的回执，否则返回 `unknown`，绝不再次提交。该标记在扩展重启后
仍然存在，并能覆盖 Gateway 违反规则 1 的缺陷。

**切换前提。** 发信路径切换之前，所有 `op3` 发信必须已是终态或已由所有者裁决。旧记录保留为
历史，不做转换。

## 8. 监听

`observe` 在每个标签页启动一次页面监听。新邮件事件通过 `GM.mcp.report` 上报。Gateway 轮询
`script_results({tabId, scriptId, afterSeq})`，接入现有的 `emailmanagement` 监听循环，取代
`/v1/mail-observers/{reconcile,events,ack}`。

上报不是持久的。只要 `dropped` 增加、序号重置、标签页刷新或连接重建，Gateway 就对该邮箱运行
现有的核对（`discover`）。因此事件只是唤醒信号，正确性与现在一样来自核对。

## 9. 标签页、登录与授权

- **标签页。** 扩展的托管模式为每个邮箱登录地址打开并授权一个标签页。标签页被关闭后约一分钟内
  会重新打开；浏览器重启或标签页被替换后会重新授权。Gateway 通过 MCP `tabs_list` 按来源查找
  邮箱标签页，不自己打开：Controller 会话释放时会关闭它打开的页面。打开邮箱登录时等待托管
  标签页出现。长时间打开的邮箱页面可能失效（一个 QQ 邮箱标签页在两天后每次列表都失败，刷新后恢复）；
  收信类处理程序返回页面失效类错误时，Gateway 刷新该标签页并重试一次，每个邮箱十分钟内最多一次。
- **登录地址。** 三家邮箱的登录地址从 App-CLI 绑定文件移到 `provider_scripts.json`。邮件的
  `openProviderLogin` 从这里读取；AI 平台分支不变。
- **授权。** 扩展要求批准 MCP 连接，并逐标签页授权后刷新。在 work2 上必须无人值守地完成这些
  配置。这是 M0 首先验证的内容，未通过则不进入后续阶段。
- **调度。** 从通用 acquire 路径中移除 `drainIdleMailReads` 和 `reserveApplication`。Gateway 的
  邮箱锁（`provider_lock.go`）是每个邮箱邮件操作的唯一串行化手段。同一浏览器中邮箱标签页与
  通用会话能否并行，在 M1 测量。

## 10. 阶段

每个阶段以所列检查结束。M5 之前 App-CLI 保持安装，作为回退。

| 阶段 | 工作 | 结束检查 |
| --- | --- | --- |
| **M0 可行性** | 在 work2 的 Chromium 配置中加载钉死的扩展；无人值守地完成连接批准和标签页授权；把 MCP 服务作为用户单元运行；测量已存储的最大原件 | 浏览器重启后，无需人工操作即可对已登录 QQ 标签页中的测试入口成功 `script_call`；`saveFile` 的输出 Gateway 可读 |
| **M1 执行器** | `emailautomation` 下的 MCP 脚本执行器；文件导入（§6.1）；三家邮箱的 `probe`；按操作通过配置选择执行器 | 三家邮箱的 `probe` 与 App-CLI 一致；通用浏览器测试仍通过 |
| **M2 读取路径** | `discover`、`collect_page`、`capture`、`read`、`enumerate_thread` | 两种执行器同步同一邮箱，原件 SHA-256 完全一致 |
| **M3 监听与已读** | 基于上报的 `observe`；`mark_read` | 每家邮箱自然到达的一封邮件无需人工操作即入库 |
| **M4 发信** | 发信台账（§7）；附件端点（§6.2）；三家邮箱的 `send` 和 `reconcile` | 在所有者批准真实发信的前提下：每家邮箱完成新邮件、回复、带附件发送；强制丢失结果时得到 `unknown` 且没有第二封邮件；裁决入口照常可用 |
| **M5 切换** | work2 上所有操作默认使用 MCP 执行器；停止但保留 App-CLI 单元 | 约定的观察期内没有回退 |
| **M6 移除** | 删除 §11 的全部内容；更新文档 | 构建、测试和文档检查通过，除历史记录外不再引用 App-CLI |

M4 中的每次真实发信都需要所有者明确批准。

## 11. 移除清单

| 范围 | 移除内容 |
| --- | --- |
| 供应包与钉死配置 | `vendor/app-cli`、`configs/app-cli-release.json`、`configs/browser-components.json` 中的 `app-cli` 条目 |
| Controller 源码 | `app-cli-client.mjs`、`host-driver.mjs`、`host-page.mjs`、`cli-runtime.mjs`、`cli-read-batch.mjs`、`cli-page-transport.mjs`、`page-transport.mjs`、`cli-page-guards.mjs`、`cli-download.mjs`、`application-hook.cjs`、`mail-observer-feed.mjs`、`provider-script-contract.mjs`；`http-server.mjs` 中的邮件路由；`install-playwright-downloads.mjs` 中的 App-CLI 钩子补丁；`package.json` 中的运行时依赖 |
| Controller 测试 | App-CLI 和邮件相关的测试文件与夹具（52 个中约 40 个） |
| Gateway | `browsercontrol/{script,lifecycle,mail_observer}.go`；`emailautomation/{lifecycle,playwright_runner}.go`；`emailmanagement/lifecycle_maintenance.go`；`app/ids.go` 中的 `op3` 函数；`emaildiagnostics` 台账读取器；`internal/progressanchor` 和 `cmd/progress-anchor` |
| 脚本与 CI | `install-app-cli.py`、`qualify-app-cli-release.py`、`sync-app-cli-projections.mjs`、`app-cli-artifacts.mjs`、`app-cli-projections.mjs`、三个 `build-*-release.py`、`qualify-playwright-email.sh`、`mail-control-gate.mjs`、`setup-browser-controller.sh` 和 `setup-browser.sh` 中的 App-CLI 部分、CI 中鉴定发布的步骤 |
| 部署 | work2 上的执行器和维护单元、`executor.sock`、授权目录、签发密钥、台账文件（先归档） |
| 浏览器组件 | 作为邮件脚本管理器的 Tampermonkey；AI 对话导出脚本是否一并迁移另行决定 |

桌面客户端的三份 Reader 来自 App-CLI 包。客户端不在任何邮件采集路径上。M6 在确认没有使用方
之后，从 `managed-scripts.json` 中移除这些条目；客户端的可见行为不变。

## 12. 部署与版本钉死

- 扩展构建和 MCP 服务在 `configs/browser-components.json` 中按提交和摘要钉死，由
  `scripts/browser_components.py` 安装。
- MCP 服务作为用户单元与 Controller 并列运行，使用 `--http` 模式监听 `127.0.0.1`，令牌来自
  仅服务用户可读的文件。
- Gateway 配置增加端点、令牌文件和按操作选择执行器的开关。邮件 MCP 服务是 `emailautomation`
  内部的专用客户端，不注册到 `mcp_servers`，其工具不向模型暴露。
- 用户脚本从 `tools/mail-userscripts` 按记录的修订号安装；已安装修订号与预期不一致时，操作以
  明确错误失败。
- M5 之前的回退方式是把配置改回 App-CLI 执行器。

## 13. 风险与待定项

状态于 2026-11-30 更新（两次）；线上证据见 §15。

| 项目 | 状态 |
| --- | --- |
| work2 上无人值守的连接批准和标签页授权 | 已在 M0 中通过分支的受管模式验证 |
| 长时间 `collect_page` 期间扩展后台重启 | 通过逐文件上报和重试缓解；没有单独的测量记录 |
| 超过 16 MB 的原件 | 未测量 |
| 同一浏览器中邮箱标签页与通用会话并行 | 未测量；每个邮箱标签页现在是其独立最大化窗口中的活动标签页 |
| 通过写信输入框上传附件（Gmail、QQ DOM 路径） | Gmail 已线上验证（1130-K）。QQ 送达了附件（1130-J），但主题错误；修订 14 已修复，尚未用真实发信确认。Outlook 拒绝附件 |
| 新发信台账相对 App-CLI 台账未经检验 | 强制丢失结果由夹具测试覆盖；一次线上结果丢失（1130-F）保持 `unknown`，没有产生第二封邮件 |
| work2 到 Outlook 的 TLS 路径 | 2026-11-30 握手超时，未做任何改动后恢复；原因未修复，可能复现 |
| 我们的扩展分支需要跟随上游 Violentmonkey | 持续维护成本，取代原来的 App-CLI 分支 |

## 14. 执行记录（2026-11-27）

| 阶段 | 结果 |
| --- | --- |
| M0 | 分支增加受管模式：root 安装的 `sparkclaw-managed.json` 让扩展无需批准即连接，在邮件文档的 MCP 通道建立前完成授权，重连后重新授权并刷新，并为每个提供商保持一个标签页。在 work2 上扩展已连接，6 个用户脚本经 MCP 安装，QQ 与 Outlook 标签页注册了处理器，QQ 的 `probe`、`discover` 和 `capture`（原件经 `saveFile` 保存，大小与 SHA-256 校验一致）在真实邮箱上成功。 |
| M1–M4 | 已在 Gateway（`mcp_host`、`mcp_runner`、`mcp_capture`、`capture_store`、`mcp_send`、`send_ledger`、`mcp_observer`、`attachment_server`）和 `tools/mail-userscripts` 中实现，由夹具测试覆盖。 |
| M5 | work2 上 Gateway `sparkclaw-gateway:mail-mcp-4b16d7ddf500` 替换了 `push-89b36214`（schema 24 → 25，记录无丢失；冷备份位于 `/var/backups/sparkclaw-mail-mcp-4b16d7ddf500`）。App-CLI 执行器与 progress anchor 单元已停止并禁用。QQ 的时间线轮次与观察器经 MCP 运行。 |
| M6 | 已从 Gateway、Browser Controller（保留 AI 平台登录与通用操作）、脚本、CI、`vendor/app-cli` 和 `configs/app-cli-release.json` 中删除 App-CLI。 |

与设计的偏差：

- work2 上 Gateway 运行在桥接网络的容器中，因此由 `sparkclaw-mail-bridge.service` 把一个 Unix 套接字转发到 MCP 服务，并把一个回环端口转发到 Gateway 的附件套接字；`mailScripts` 新增 `socketPath`、`attachmentSocket`、`attachmentURL` 和 `downloadDirectory`。
- `dispatched` 在 `script_call` 之前写入，因此接受后崩溃只会留下 `unknown`。
- 每个提供商有两个用户脚本：Reader 必须在无沙箱环境中运行，才能包装页面自身的 `fetch`、`XMLHttpRequest` 和 `WebSocket`。
- Tampermonkey（仅用于 AI 对话导出）固定为 5.5.1，因为 5.5.0 已不再提供；其补丁改为按结构识别压缩后的符号名。
- App-CLI 留下的 unknown 状态 op3 发送，在所有者处置时被收入 Gateway 台账。

撰写时仍未完成（已由 §15 取代）：

- work2 无法与 Google、Microsoft 的主机建立 TCP 连接（DNS 正常，连接挂起），因此 Gmail 与 Outlook 的轮次在任何邮件操作之前即失败；需恢复网络后再做真实读取验证。
- 尚未进行真实发信（新邮件、回复、带附件）：每次都需所有者批准。Outlook 附件被处理器拒绝；Gmail 与 QQ DOM 路径使用合成输入事件，尚未线上验证。
- App-CLI 留下的一封 op3 草稿仍为 `unknown`，需所有者处置。

## 15. 线上记录与待定项（2026-11-29 – 2026-11-30）

work2 运行 Gateway `sparkclaw-gateway:mail-mcp-5a4289184a9c`（schema 25），用户脚本版本
`mail-userscripts.14`，Automation Script `69bd585c`（2.49.10），于 2026-11-30 08:3x UTC 部署。每次切换都保留一个已停止的回滚容器
`sparkclaw-gateway-1-before-mail-mcp-<rev>`。Google 与 Microsoft 的主机已恢复可达，Gmail 与 Outlook
的轮次正常运行；QQ 与 Outlook 的自动轮询保持最新。

真实发信（每次均经所有者批准）：

| 发信 | 结果 |
| --- | --- |
| QQ → Gmail（1129-A） | Gmail 收到并完成采集 |
| QQ → QQ（1129-C） | 已采集并分类 |
| QQ 回复 1129-C | 已收到，并归入同一会话 |
| Gmail → QQ（1129-E） | QQ 已收到 |
| QQ → Outlook（1129-B） | 发到了账号的内部标识而不是邮箱地址；QQ 标记为投递失败 |
| Outlook → QQ（1130-F） | 到达提交标记后约 66 秒返回 `request_failed`；QQ 中未找到。保持 `unknown`，未重发 |
| Outlook → QQ（1130-G） | QQ 已收到；发件人、收件人、主题、纯文本和原件 SHA-256 均已核对 |
| Gmail 回复 1129-A | 第一次在提交前失败（`email_recipient_verification_failed`）；修订 12 后 QQ 已收到，归入同一会话 |
| QQ → Outlook（1130-H） | 与 1129-B 一样发到了内部标识；QQ 标记为投递失败 |
| QQ → Outlook（1130-I） | 发到从 Outlook 自身写信界面"发件人"栏读取的地址；约 70 秒后被 Outlook 收件箱采集 |
| Outlook 回复 1130-I | 第一次在 work2 无法连接微软主机时于提交前失败；重试后 QQ 已收到，归入同一会话 |
| Gmail → QQ 带 PNG 附件（1130-K） | QQ 已收到；附件名、1226 字节和 SHA-256 与发出的文件一致 |
| QQ → Gmail 带 CSV 附件（1130-J） | 前三次在提交前失败（附件端点，然后是主题和正文回读）；第四次 Gmail 已收到，正文和附件 SHA-256 正确，但主题是附件名。草稿保持 `unknown`（没有按要求主题的已发送证据），未重发 |

线上运行中发现并修复的问题：

- 邮箱标签页必须可见且不被节流：每个标签页都是其独立最大化窗口中的活动标签页，浏览器启动参数关闭了后台计时器节流和渲染进程后台化。
- 长时间存活的提供商页面会失效；Gateway 每 10 分钟对每个提供商最多重新加载并重试一次。
- 提供商页面也可能卡死：主线程不再让出，任何调用都不返回，重新加载也保留原渲染进程（QQ，2026-12-09：一个渲染进程 100% CPU 持续 22 小时）。同一提供商连续两次读取调用超过期限后，Gateway 调用扩展的 `tab_replace`，在新标签页打开该提供商的托管 URL 并关闭卡死的标签页，然后重试一次，同样受每 10 分钟一次的限制。没有 `tab_replace` 的扩展仍走重新加载。
- QQ 回复先打开目标邮件行，展开折叠的收件人栏，在失焦时生成收件人标签，并保留 QQ 自己的 `回复：` 主题。
- Outlook 从 service worker 缓存启动，不再请求 `startupdata.ashx`，并改用 Rspack 分块注册表；第 10 版通过任一注册表解析原生模块（见[处理器契约](mail-userscripts-contract.md) §5）。
- 对账使用原始发信操作 ID，Outlook 以邮箱原生的 SMTP 别名作为发件人（第 11 版）。
- 扩展 service worker 在版本升级后仍被缓存，因此每次构建按提交重命名。
- Gmail 回复保留已经匹配的预填收件人：Gmail 的收件人标签无法用合成按键删除（修订 12）。
- 附件端点按 Gateway 进程目录打开暂存文件，每个真实附件都返回 410；现在在工作区根目录下打开（Gateway `171978e8`）。
- QQ 带附件写信走 QQ 的写信界面：正文回读不再因 QQ 编辑器根节点而退回 `innerText`，主题写入并读取 QQ 实际发送的草稿状态（修订 13、14）。
- Gateway 中 Outlook 邮箱记录保存的是账号的内部标识（`outlook_<hex>@outlook.com`），而不是邮箱地址；发往它的邮件无法送达。应从 Outlook 自身写信界面的"发件人"栏读取地址。

2026-11-29 时发信台账为 6 条 `sent`、15 条 `not_sent`、1 条 `unknown`（1130-F）；17 封失败或从未提交的测试草稿已删除，发信记录保留。2026-11-30 的运行增加了上表中的发信；QQ 自动保存了 4 封来自失败尝试和检查的测试草稿，已从 QQ 草稿箱删除。

待定项：

- 1130-F 为 `unknown`，需所有者处置；不会自动重发。
- 1130-J 为 `unknown`：已送达，但主题是附件名。需所有者处置；不会自动重发。
- 修订 14 的 QQ 主题修复只做了不发信的检查（在无焦点窗口中写入并回读状态，以及 QQ 回复的状态与输入框一致），没有用真实的 QQ 带附件发信验证。
- App-CLI 留下的一封 op3 草稿仍为 `unknown`，需所有者处置。
- 未经线上验证：Outlook 附件（以 `email_attachment_control_unavailable` 拒绝）、`mark_read`、超过 16 MB 的原件。QQ 回复只能定位收件箱第一页的邮件。附件以 `application/octet-stream` 类型送达。
- Outlook 邮箱记录保存的是内部标识；修正它会改变邮箱身份，需要单独设计。
- 浏览器重启后，扩展可能把某个标签页的文档报告为 Chrome 的 `www.google.com/search/warmup.html`；有一次 QQ 标签页因此没有处理器，直到再次重启。
- work2 上 Outlook 的 TLS 超时会复现：2026-11-30 微软和 Google 的主机交替超时，QQ 一直可达（§13）。
- M6 紧接 M5 完成，未进行 M5 的观察期；回滚方式是切回上一个 Gateway 容器。
