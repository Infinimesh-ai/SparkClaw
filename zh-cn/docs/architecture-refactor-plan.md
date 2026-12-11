# 整体架构重构方案

> 语言：简体中文 | [English](../../docs/architecture-refactor-plan.md)

日期：2026-12-09。状态：代码已实施到 `1de1d318`（work2 运行 `0deb31a0`），遗留项见[第 11 节](#11-执行状态与遗留项)。代码调查基于 `5ab98e09`；按第 8 节清除历史后，该提交对应 `2211855c`。

本文记录 2026-12-09 的全项目审查结论和重构方案。执行流程遵循[重构手册](refactor-playbook.md)，判定标准是[工程基线](engineering-baseline.md)。

## 1. 结论

主干架构已经收敛，不需要推倒重来：意图路由只剩一个决策点，工作流执行只剩一套阶段循环，旧的浏览器路径和 Embedding 已删干净。

问题集中在四处：

1. 同一业务规则有多份实现，并且已经分叉。
2. 领域代码堆在共享包里。
3. 退役的组件仍在编译、构建和部署脚本里。
4. 传输路径不止一套：link 层之外还有旧 Bridge、局域网直连 MCP 和三套配对流程。

## 2. 已确定的决定

以下由项目负责人在 2026-12-09 确认：

| 编号 | 决定 |
|---|---|
| D1 | 所有涉及传输的入口统一走 link 层。LocalMind 的 MCP 接入改走 link 层，与三端相同。 |
| D2 | `data/qualifications` 从仓库删除，并从 git 历史中清除。 |
| D3 | 文件存储后端不再支持。默认后端改为 Postgres。 |
| D4 | JingSi 运行时和 `happyapproval` 保留。 |
| D5 | 手机和手表仓库不使用旧 HTTP 路由，这些路由可以删除。 |
| D6 | 当前没有未完成的旧修订 run，旧 workflow 修订可以直接删除。 |
| D7 | 设备配对只走官网。本地的 ISCP 配对和 `/api/pairing/*` 删除。 |
| D8 | 主机 WebChat 设置页的客户端列表不保留，随 `/api/clients` 一起删除。 |
| D9 | JingSi 接入 link 层暂不考虑。运行时代码保留，旧 Bridge 删除后它没有传输入口，直到另行设计。 |
| D10 | Gateway 主动调用 LocalMind 的 MCP 服务（出站）保持 HTTP，不改。 |
| D11 | 自建官网新增 `service` 设备类型。 |
| D12 | 清除 git 历史在阶段 0 完成并推送之后立刻执行。 |

## 3. 审查方法与可信度

- 网关 `go build ./...` 和 `go vet ./...` 通过。没有运行全量测试。
- 审查分六个区域进行：编排核心、传输与 HTTP、存储与配置、邮件与浏览器、工具与业务模块、客户端与文档。
- 下文"已核实"表示主审查逐条对过代码；"待核实"表示只有分区审查的结论，实施该项前必须先确认。
- "无生产引用"的结论来自全仓检索，不是编译器级分析。

## 4. 错误

### 4.1 高

| 编号 | 问题 | 位置 | 可信度 |
|---|---|---|---|
| E1 | 审批决议有四份实现。HTTP 和 link 共用完整版；Bridge、Telegram、微信直接调 `store.ResolveApproval`，不做输入表单校验和 MCP 审批校验。 | `gateway/approvals_endpoints.go`、`iscpbridge/adapter.go:611`、`telegram/dispatcher.go:301`、`weixin/approval.go:49` | 已核实 |
| E2 | run 状态靠回复文本判定：以"无法完成"开头或包含 "pending approval" 的回答会被记成 blocked。 | `agent/answer_status.go:24`、`agent/agent.go:738` | 已核实 |
| E3 | 操作员开关按工具名前缀判定。"工作区文件"开关不覆盖 `pdf.`、`text.`、`document.`、`images.` 和 MCP 动态工具。 | `policy/operator_controls.go:28` | 前缀表已核实 |
| E4 | 同一会话操作，HTTP 比 link 少做事。HTTP 删除不检查运行中、不做目标会话收尾、不删上传文件；HTTP 改名不校验空标题。 | `gateway/sessions_endpoints.go:128,157`、`gateway/link_handlers.go:214,269` | 已核实 |
| E5 | run 收尾逻辑约 8 份拷贝且已分叉。审批后恢复的路径只分三种状态，被取消或再次遇到登录阻塞的 run 会记成 blocked。 | `agent/agent.go:571-663`、`agent/workflow_dispatcher.go:117-193` 等 | 待核实 |
| E6 | CI 调用不存在的脚本 `qualify:desktop-host`；`services/link` 是独立模块，没有任何 CI 任务。 | `.github/workflows/ci.yml:185,270` | 已核实 |
| E7 | 仓库提交了真实邮件抓取：186 个文件，含 15 封 `.eml`，已推到远端。 | `data/qualifications` | 数量已核实 |
| E8 | 共享授权逻辑里有 `mcd.` 应用名分支，违反工程基线第 11 条。 | `gateway/execution_authorization.go:58-76`、`toolhub/execution_scope.go:107` | 已核实 |

### 4.2 中和低（均待核实）

- `domain.call` 没有设备类别限制，手表和手机可以调用凭据和邮件方法（`services/link/contract/ops.go:137`）。
- 邮件发送准入读取 `store.(mailboxSignalReader)`，断言不成立时返回"可用"（`emailautomation/send_admission_cache.go:185`）。
- 邮件准入绑定的是 Playwright bridge 的凭据代数，但邮件已不经过该 Controller（`emailautomation/mcp_runner.go:257`）。
- 7 张 Postgres 表没有保留策略：`message_receive_records`、`message_delivery_records`、`channel_inbox_updates`、`medicine_operation_receipts`、`iscp_onboardings`、`pairing_codes`、`eval_runs`。
- APNs 回退到无超时的 `http.DefaultClient`（`apns/apns.go:280`）。
- 目标复盘的后台模型调用没有超时（`gateway/link_domain_goals.go:622`）。
- `GET /readyz` 会创建目录；每个带 token 的请求都写一次 `TouchClient`。
- OCR 状态靠 `err.Error()` 是否包含 "busy"、"timed out" 判定（`toolhub/document_ocr_runtime.go:302`）。
- 两处 `text[:512]` 按字节截断，会切坏中文（`xfeed/mcp.go`、`emailautomation/mcp_host.go`）。
- 桌面主进程有 95 处空 catch，没有诊断日志。
- 共享路由 prompt 写死了药箱和文档的领域规则（`agent/intent_direct_decision.go:28`）。
- `app` 包导入 `clarification`，不再是纯类型叶子（`app/types.go:9`，已核实）。

## 5. 冗余

### 5.1 退役仍在编译

| 内容 | 规模 |
|---|---|
| 旧 Bridge 栈：`iscpbridge` 的大部分、`iscpcontrol`、`iscpduplex`、`iscpauth`、`iscplocalissuer`、`iscplocalenroll`，以及 `cmd/iscp-bridge`、`cmd/iscp-local-issuer`、`cmd/iscp-local-enroll`、`cmd/iscp-relay-origin-migrate` | 约 1.2 万行，测试约 7 千行 |
| `tools/browser-surface-host` | 约 2.6 千行 |
| `internal/evaluator`、`cmd/evaluator`、`eval/golden` 下两个无引用的 yaml | 约 1.1 千行 |
| `agent` 中规则路由和 ReAct 时代的 54 个无引用声明 | 约 535 行 |
| 桌面 `client-store.mjs` 的 9 个无调用方法，以及暴露但渲染层不用的 IPC 通道 | 待统计 |
| `packages/tool-schema`、`packages/policy-engine` | 4 个文件 |
| 邮件 `EnumerateThread` 链、`CaptureForOwner`、wake 分支 | 约 200 行 |
| 无人读取的配置项：`Gateway.RemoteAccess`、`Memory.WritePolicy`、`Sandbox.WorkspaceAccess`、`Sandbox.HostAccess`、`JingSiLANConfig`、`configs/sandbox.policy.json`、`configs/logging.json` | — |
| 微信旧表 `weixin_chat_sessions`、`weixin_chat_messages`：没有写入方 | — |

`iscpduplex` 与 `services/link/relay/duplex` 逐文件只差一行。

### 5.2 同一事实多处定义

- 工具名在 `toolhub` 之外重述约 367 处。新增一个工具要同时改 `registry.go`、`definitions.go`、`app` 常量和 `capability` 目录。
- 邮件 provider 字符串分支约 11 处；登录态判定有 3 份字符串表；语言判定有 3 份。
- 桌面端路由表有 3 份：`workbench-proxy-policy.mjs`、`link-domain-routes.mjs`、`api/client.ts`。
- 前端契约类型全部手写（`api/types.ts` 73 个类型），没有生成，也没有与 Go 侧对账的测试。
- 配置默认值在 `config/defaults.go` 和 `configs/sparkclaw.default.json` 各一份。
- `store/operation.go` 有 245 个操作常量和 245 条重复的规格。
- 邮件脚本契约有两份：`provider_scripts.json` 和 `mail_userscripts.json`，前者的生成脚本已不存在。

### 5.3 同一机制多套实现

- 幂等操作账本 6 套：MCP 操作、邮件发送操作、邮件命令回执、药箱操作回执、投递对账、文件后端的未知结果围栏。
- Telegram 与微信各有一套分发器：建会话、入站去重、出站记录、审批文本解析各写一遍。
- LocalMind 与通用 MCP 管理器各有一套发现循环和动态工具注册。
- Relay 客户端 2 个；配对流程 3 套。
- 27 个只为恢复旧 run 而保留的 workflow 修订。
- settings 域在 HTTP 和 link 各写一遍，校验和错误码不同。

### 5.4 领域代码放错位置

- `agent` 共 4.6 万行，其中约 2.2 万行是领域代码：文档 6.6 千、浏览器 5.6 千、麦当劳 2.9 千、目标 2.5 千、药箱 1.3 千。
- `toolhub` 共 2 万行，导入 23 个内部包，同时包含文档、浏览器、PPT 视觉检查、天气卡片、表格补丁。
- 目标和药箱的业务逻辑写在 HTTP 包里（`gateway/link_domain_goals.go` 1319 行）。
- 一个业务域分散在多个包：麦当劳涉及 `agent` 17 个文件、`toolhub` 9 个、`gateway` 7 个、`config` 4 个。

### 5.5 文档与仓库

- `docs/` 有 139 篇文档，约 35 篇描述已退役的组件。
- `architecture.md` 开头仍是 Workbench 一节；`README.md` 等仍写"桌面把历史存在本机"。
- 根目录有 9 月的一次性设计检查记录：`design-qa.md`、`design-qa-workbench.md`、`design-qa-artifacts/`。
- `scripts/` 下有 6 个不在 CI 里的测试脚本；部署脚本仍生成没有读取方的 `local-workbench.json` 等文件。

## 6. 目标架构

### 6.1 传输：只有 link 层（D1）

```
电脑 / 手机 / 手表 ─┐
LocalMind MCP 对端 ─┴─ link 契约 ─┬─ LAN 连接器 ───┐
                                  └─ ISCP 连接器 ──┴─ Gateway internal/link
```

- 任何对端都先在官网加入域，取得设备身份。Gateway 只看到 `Principal`（owner、设备 ID、设备类别）。
- JingSi 运行时的代码保留（D4），但本方案不为它设计 link 入口（D9）。旧 Bridge 删除后，JingSi 没有传输入口；产品配置里它本来就是关闭的。以后要启用时，另写设计接入 link。
- 操作表支持按设备类别限制；`domain.call` 的每个方法声明允许的设备类别。

LocalMind 调用 SparkClaw 的 MCP 接入（6.1.1 为细节）：

| 部分 | 现状 | 新方案 |
|---|---|---|
| 设备身份 | 旧 Bridge 给出 ISCP 身份；局域网直连用随机会话密钥 | 官网新增设备类型 `service`，LocalMind 用接入凭据加入域，得到设备身份 |
| LocalMind 一侧 | 自己实现 ISCP 会话，或直接发 HTTP | 运行 `link-helper` 的本地 MCP 端点模式（stdio），由它把 JSON-RPC 转成 `mcp.dispatch` |
| 契约 | 无 | 新增操作 `mcp.dispatch`，载荷是原样的 MCP JSON-RPC 和截止时间，只允许 `service` 类调用 |
| Gateway 入口 | `/api/bridge/v1/mcp/dispatch` 和 `POST /mcp` | link 处理函数把 `Principal` 转成 `MCPPeerIdentity`，调用现有的 `mcpAccess.Dispatch` |
| 票据与绑定 | 一次性票据兑换成绑定 | 不变 |
| 执行与审批 | 建 MCP 会话消息、运行 run、记操作 | 不变 |

随之删除：

- `POST /api/bridge/v1/dispatch` 和 `POST /api/bridge/v1/mcp/dispatch`。
- `POST /mcp` 局域网直连入口，以及它自带的会话密钥。
- 5.1 所列的旧 Bridge 栈。`gateway` 还在用的 projection 和 activity 先抽到 `internal/projection`。
- `iscppairing`、`/api/iscp-pairing/*`、`settings.mcp.pairing.*`、`/api/pairing/*`。配对只剩官网加入一条路（D7）。
- `/api/clients` 的签发、列表、吊销和删除，以及主机 WebChat 设置页的客户端列表（D8）。
- `services/link/relay` 之外的第二个 Relay 客户端。

完成标准：`internal/gateway` 不导入任何 `iscp*` 包；仓库里只有一个 Relay 客户端和一套配对流程。已在 2.5 达成（2026-12-10）。

范围说明：

- 主机 WebChat 是与 Gateway 同机的本地管理界面，继续用回环 HTTP。它不是设备传输。它自己的登录方式不变。2.7 已核实：它出示 bearer 凭据（`SPARKCLAW_API_TOKEN`、预置 Desktop Client 或已签发的 Client token），不调用 `/api/clients`。2.5 已核实：它也不调用 `/api/pairing/*`，且配对发起原本就只接受回环请求或 Nginx 已不再设置的代理头。`gateway.pairing_required` 保留，作为让受保护 HTTP 路由要求逐客户端凭据的开关；只删除了配对引导的处理。
- Telegram、微信、APNs 是外部平台的协议适配，不属于 link 层。
- Gateway 主动调用 LocalMind 的 MCP 服务（出站）保持 HTTP（D10）。它是对外部服务的调用，不是设备接入。

#### 6.1.1 MCP 接入的设计点

- LocalMind 不需要实现 link 协议。它把 SparkClaw 配成一个普通的本地 MCP 服务；握手、凭据续期、局域网与 Relay 的自动切换都在 `link-helper` 里。其他第三方 MCP 客户端用同一个端点接入。
- `service` 类只能调用 `ping`、`device.describe` 和 `mcp.dispatch`。会话、审批和 `domain.call` 一律拒绝。
- 身份映射：域 ID 和设备 ID 取自 `Principal`，密钥指纹取官网目录里的设备指纹，会话 ID 取 link 连接的标识。绑定表的字段不变，`ISCPSessionID` 以后再改名。
- 两层授权都保留。官网加入决定设备能否连上；票据绑定决定它能做什么、绑定哪个会话。在官网吊销设备，连接立即断开；在设置里吊销绑定，调用立即被拒。
- 设置页：票据签发、绑定列表、"ISCP 接入"和"局域网接入"两个开关保留原位置，开关改为对应 link 的路径（`iscp` 或 `lan`）。原来的 ISCP 配对入口保留位置，点击后给出官网加入的指引，不再在本地发起配对（D7）。
- 现有的"提交操作再查询结果"是一问一答，直接适用，不需要订阅。
- 旧绑定按旧设备身份记录，不能沿用。切换时重新签发一次票据并绑定，旧绑定作废。

依赖和未核实的地方：

- LocalMind 所在的机器要能运行 `link-helper`。如果它不能启动子进程，改为直接嵌入 `services/link` 的 `linkclient` 库。
- 自建官网（`services/link/devconsole`）目前只认 `sparkclaw`、`desktop`、`phone`、`watch` 四种类型。新增 `service`（D11）要改签发和目录，改动量未评估。
- LocalMind 一侧的配置和 SparkClaw 配对发布。

### 6.2 存储：Memory 加 Postgres（D3）

- 删除 `FileStore`、`Snapshot` 和文件耐久层（约 3.3 千行，另有约 10 个测试文件）。
- 默认后端改为 `postgres`：`config/defaults.go`、`configs/sparkclaw.default.json`、`docker/compose.yaml`、`store/runtime.go`。
- 配置写 `file` 时启动失败并给出明确错误，不静默回退。
- `MemoryStore` 保留，用于瞬时执行存储、评测、`link-qualification-backend` 和测试。
- `cmd/ezmcd-session-probe` 改用 Memory 或删除。
- 不做文件数据到 Postgres 的迁移：生产环境一直是 Postgres。
- 新增 repository 时只改两处实现。装配收敛为一个 `Repositories` 值，取代 23 个位置参数的 `newRepositorySet`。

### 6.3 业务规则：一处实现，多个入口

- 审批决议抽成 `internal/approval` 服务。HTTP、link、Telegram、微信只做协议映射。
- 会话、设置、目标、药箱的业务逻辑放进各自的服务包。入口返回带类型的错误，不再用 HTTP 状态码当业务契约。
- run 的结果带类型化 outcome；收尾统一为一个 `finishRun`。

### 6.4 工具与领域：注册表是唯一事实来源

- 工具名、风险、所需授权位、结果适配、审批文案都从注册项派生。
- 操作员开关和执行授权读注册项的元数据，不再匹配名称前缀。
- `toolhub` 拆成 `toolhub/core` 和按领域的子包（文档、浏览器、天气、麦当劳、药箱、日程）。各领域向 core 自注册，core 不导入领域包。
- `agent` 的领域代码按同样的划分下沉为子包，通过 Profile 接口接入阶段循环。
- 邮件 provider 的差异写成 `Provider` 上的能力字段。

## 7. 实施阶段

每个阶段独立交付。行为修复和机械搬迁不放在同一个提交里。

### 阶段 0：修错误

| 项 | 内容 | 验收 |
|---|---|---|
| 0.1 | 统一审批决议服务（E1） | 四个入口对同一审批执行相同检查；通道测试迁移后通过 |
| 0.2 | 类型化 run outcome，删除文本匹配（E2） | 以"无法完成"开头的正常回答记为 completed |
| 0.3 | 操作员开关和 `mcd.` 授权改读注册元数据（E3、E8） | 表驱动测试覆盖全部已注册工具 |
| 0.4 | 会话删除和改名抽成共用函数（E4） | HTTP 与 link 的行为一致 |
| 0.5 | 修 CI：去掉不存在的脚本，增加 `services/link` 的 vet 和测试（E6） | CI 通过 |
| 0.6 | 4.2 中改动小的项：超时、字节截断、静默断言 | 各有一条测试 |

0.1、0.2、0.3 会改变外部可见行为，按重构手册单独提交并在报告中列出。

### 阶段 1：清历史与删除

| 项 | 内容 |
|---|---|
| 1.1 | 清除 `data/qualifications` 的 git 历史（D2），步骤见第 8 节。在阶段 0 完成并推送之后立刻执行（D12），这样历史只重写一次。 |
| 1.2 | 删除文件后端，默认值改为 Postgres（D3，见 6.2）。 |
| 1.3 | 删除 27 个旧 workflow 修订和 `legacyWorkflowProfile` 包装（D6）。保留 `completeRetiredLegacyRun` 作为兜底。 |
| 1.4 | 删除没有客户端的 HTTP 路由（D5）：`/api/v1/executions*`、`/api/v1/installations`、`/chat`、`/api/tools/{name}/invoke`、`/api/profiles*`、`/api/message-history`、`/api/deliveries*`。删除前同步改 `scripts/run-eval.sh` 和 `gateway/evals.go`。 |
| 1.5 | 删除 5.1 中除旧 Bridge 栈以外的全部内容。 |
| 1.6 | 文档归档：`docs/` 只留当前参考；已实现的设计移到 `docs/designs/`，退役内容移到 `docs/archive/`，带日期的报告移到 `docs/reports/`。`zh-cn` 镜像同步移动。改写 `architecture.md` 开头和 `README.md` 的陈旧描述。 |

### 阶段 2：传输统一（D1）

| 项 | 内容 |
|---|---|
| 2.1 | 契约和官网：新增 `service` 设备类型和 `mcp.dispatch` 操作；操作表按设备类别限制，`domain.call` 的方法声明允许的类别。更新[连接协议](link-contract.md)和测试向量。 |
| 2.2 | Gateway：增加 `mcp.dispatch` 处理函数；`link-helper` 增加本地 MCP 端点模式。 |
| 2.3 | LocalMind 所在机器加入域，改用本地端点，重新签发票据并绑定。在 work2 分别验证 Relay 和局域网路径：`tools/list`、一次普通调用、一次需要审批的调用、吊销后被拒。 |
| 2.4 | 把 projection 和 activity 抽到 `internal/projection`。 |
| 2.5 | 删除旧 Bridge 栈（含其中的 JingSi 入口，D9）、`POST /mcp`、`iscppairing` 及其路由、`/api/pairing/*`、第二个 Relay 客户端，以及 Dockerfile 和部署脚本里的对应条目。 |
| 2.6 | 设置页的 ISCP 配对入口保留位置，改为给出官网加入的指引（D7）。 |
| 2.7 | 删除 `/api/clients` 和主机 WebChat 设置页的客户端列表（D8）。先确认主机 WebChat 自己的登录不依赖它。 |

2.5 原定在 2.3 验证通过之后执行。2026-12-10 项目负责人决定不等 2.3；2.5 与 2.6 已实现，2.3 仍待在 work2 上验证。

### 阶段 3：单一事实来源

- 工具名、结果适配、审批文案从注册表派生；删除 `toolhub` 之外的工具名字面量。
- 邮件 `Provider` 能力化；登录态判定合成一处带类型的结果；语言判定合成一处。
- 桌面端白名单由 `TYPED_ROUTES` 派生；增加一个测试，把域方法名与 Go 侧对账。
- 配置默认值只留一份；`store/operation.go` 改为生成。
- 邮件脚本契约合并为 `build.mjs` 的单一产物。脚本修订号参与准入绑定，需要配对发布。

### 阶段 4：服务层与领域下沉

- 目标、药箱、设置的业务逻辑从 `gateway` 迁到服务包，HTTP 和 link 共用。
- 统一 `finishRun`（E5）。
- `toolhub` 和 `agent` 按领域拆子包。先拆天气和 PPT 检查，再拆文档、浏览器、麦当劳、药箱、目标。
- 共享路由 prompt 里的领域规则移到各 Profile。

拆包是纯搬迁，逐个领域做，每个领域一个提交。

### 阶段 5：存储与通道收敛

- 增加统一的保留策略任务，覆盖 4.2 所列的表。幂等账本的保留窗口要长于最长的对账周期。
- 抽出共享的幂等回执原语，逐个替换 5.3 的账本。
- Telegram 与微信共用一个通道无关的分发器。
- LocalMind 并入通用 MCP 管理器，作为带契约校验的 profile。
- 把旧领域的 store 实现迁到邮件已采用的"引擎加记录接口"模式。

这一阶段涉及 run、投递和 MCP 的核心表，风险最高，一次只动一个领域。

### 另行立项

`App.tsx` 与 `LocalWorkbench.tsx` 两个外壳的合并，以及约 190 处内联文案并入 i18n。这两项会碰界面，按项目的 UI 变更边界，要逐项回归原有交互。

## 8. 清除 git 历史的步骤（D2）

这是不可逆操作，会改写全部提交哈希。执行前需要负责人再次确认。时点：阶段 0 的提交全部推送之后（D12）。

1. 把 `data/qualifications` 复制到仓库之外的私有目录。
2. 确认本地 `main` 上所有要保留的提交都已合入；列出仍在使用的 worktree 和分支。
3. 用 `git filter-repo --path data/qualifications --invert-paths` 改写历史。
4. 把 `data/qualifications/` 加入 `.gitignore`，并改写引用它的两篇设计文档。
5. 强制推送 `main` 和所有保留的分支、标签。
6. 所有检出重新克隆：本机、work2、各 worktree。
7. 向 GitHub 申请清理不可达对象和缓存视图。

后果：

- 历史文档、发布记录和镜像标签里的旧提交哈希不再能解析。镜像标签作为历史名称保留。
- 已推送的内容应视为已经外泄。清历史只是阻止以后继续传播。

## 9. 待确认

| 编号 | 问题 | 默认做法 |
|---|---|---|
| Q2 | LocalMind 所在的机器能否运行 `link-helper`？ | 能；不能时改为嵌入 `linkclient` |
| Q3 | 已确认（2026-12-09）：旧 Bridge 不再启用。 | 删除前在 work2 确认没有残留进程 |
| Q4 | 已确认（2026-12-09）：`emaildiagnostics` 及其命令保留为离线工具。 | — |
| Q5 | 已确认（2026-12-09）：评测代码移出生产二进制后，WebChat 的评测页面入口保留并禁用。 | — |
| Q6 | JingSi 以后如何接入 link（D9）。 | 启用 JingSi 之前另写设计 |

## 10. 验证

- 每个阶段开始前按重构手册第 0 步记录测试基线。
- 每个提交后运行 `go build ./...`、`go vet ./...` 和受影响包的测试；阶段结束时运行网关和 `services/link` 的全量测试。
- 前端改动运行 `tsc -b` 和 `npm run build`；纯搬迁用产物体积对比作为行为不变的证据。
- 阶段 2 需要真机验证：电脑、手机、手表各自的局域网和 Relay 路径，以及 LocalMind 的 MCP 调用。
- 涉及界面的改动，验证要覆盖原有交互，不只是新功能。

## 11. 执行状态与遗留项

2026-12-10 按 `1de1d318` 检查。`go build ./...`、`go vet ./...` 以及 gateway 和 `services/link` 的全量测试通过；在 Node 26 下，WebChat 测试（608 个）和构建、桌面测试（389 通过、2 跳过）、workbench 契约和受管脚本检查、本地预览构建通过。work2 仍运行已部署的 `0deb31a0`；其后的提交均未推送或部署。本轮改动见[重构报告](reports/architecture-refactor-report-20261210.md)。

### 11.1 结构

| ID | 项 | 状态 |
|---|---|---|
| L1 | `agent` 的依赖方向 | 已完成。领域子包经 `workflowprofile` 接口和核心扩展点（`hooks_*.go`）接入核心；只有组合文件 `domains*.go` import 它们，由 `domain_imports_*_test.go` 守护，后续轮次（11.6）之后守护测试不再有例外。 |
| L2 | `agent` 顶层的领域代码 | 已完成。文档、浏览器、天气和目标文件已移入各自子包；邮件和日程新建了 `agent/mail` 和 `agent/schedule`；浏览器登录交接变为通用的 `login_handoff.go`（11.6）。本轮范围外的 profile（AI 对话、LocalMind、编码代理、会话回答、联网搜索）仍在顶层。 |
| L3 | `toolhub/core` import 领域包 | 已完成。领域相关的 host 方法移到各领域包自己的 `Host` 接口；由 `core/imports_test.go` 守护。 |
| L4 | 工具名字面量 | 已完成。分类结果：`toolhub`/`toolspec` 之外的生产代码没有工具名字面量；剩下同名的字符串是 `app` 中类型化的能力、工作流和结果适配器 ID，以及一个 store 操作 ID。由 `toolspec/literals_test.go` 守护。 |
| L5 | 日程工具在 `toolhub` 顶层 | 已完成：`toolhub/schedule`。 |

### 11.2 验证

| ID | 遗留项 | 完成标准 |
|---|---|---|
| L6 | 2.3 未验证。LocalMind 经链路层的 MCP 访问没有在 work2 上跑过，而旧入口已在 2.5 删除，这条路径既无证据也无回退。 | 在 work2 上分别经 Relay 和 LAN：`tools/list`、一次普通调用、一次需要审批的调用、撤销后被拒绝。需要 LocalMind 所在机器先经控制台加入。 |
| L7 | 第二阶段的真机验证不完整。已记录：Mac 和手机经 Relay 收发消息。未记录：手表，以及任何客户端的 LAN 路径。 | 桌面、手机、手表在每条路径上各有一次有记录的收发。 |
| L8 | 2026-12-09 的手工清单是对重构前的 Gateway 跑的，之后没有重跑。 | 对包含本轮改动的已部署版本重跑清单，或逐项注销。 |

L9（桌面和 WebChat 测试）已完成，见本节第一段。

### 11.3 第 4.2 节的小项

全部完成：OCR 结果改为类型化错误（`documentocr.Classify`）；`GET /readyz` 只检查运行目录，目录由启动时创建；Bearer 认证每分钟最多写一次 `TouchClient`；`app` 重新成为纯类型叶子包（`app/leaf_test.go`）；一个测试把 27 个 WebChat 契约类型与 Gateway 的 JSON 字段对账（发现并删除了 `ModelCall.fallback`）；桌面主进程把 76 处被忽略的 promise 拒绝记入有上限的诊断日志，剩下的 12 个空 `try`/`catch` 都是预期失败。前端类型仍是手写的，生成它们是可能的后续步骤。

### 11.4 文档与后续

- 已完成：[重构报告](reports/architecture-refactor-report-20261210.md)、`CHANGELOG.md`、[重构手册](refactor-playbook.md)的速查。
- 需要决定：被动通知收件箱没有写入方。它唯一的写入方是 LocalMind 经旧 Bridge 推送的文档和评论提及。恢复它需要为 `service` 类新增链路操作（6.1.1 只允许 `ping`、`device.describe` 和 `mcp.dispatch`）并改 LocalMind；另一种做法是下线收件箱及其 WebChat 入口。
- 第 8 节第 7 步未做：请 GitHub 删除不可达对象和缓存视图。

### 11.5 过程

第 7 节要求每个阶段单独交付。代码是一次写完的（调查基线之后约 150 个提交），一次部署，schema 从 27 升到 31；回滚依赖部署时的冷备份。提交确实保持了一个主题一个提交，行为修复和机械移动没有混在一起。

### 11.6 后续轮次（2026-12-10）

[重构后续计划](refactor-followup-plan.md)的代码项（F1、G1 至 G6、F6、F9）位于本地 `main` 的 `43ac6452` 至 `ef8fb238`，未推送、未部署；`go build ./...`、`go vet ./...` 以及 gateway 和 `services/link` 全量测试通过。提交列表、各堆积的审查结果和完整表格见[重构报告](reports/architecture-refactor-report-20261210.md)。摘要：

| 度量 | 之前（`347a8670`） | 之后（`ef8fb238`） |
|---|---|---|
| 非测试行数：`agent` 整树 / 顶层 / `agent/browser` / `workflowprofile` | 48,575 / 27,733 / 3,269 / 2,404 | 48,320 / 26,218 / 4,651 / 2,282 |
| 非测试行数：`toolhub` 整树 / 顶层 | 21,526 / 4,085 | 21,512 / 4,071 |
| G2 `workflowprofile` 的单领域符号 | 97 | 89（74 个由核心调用，15 个记录了理由） |
| G3 核心中的 `workflowprofile` 别名 | 128 | 0 |
| G4 最大接口 / 超过 8 个方法的接口 / 超过 1000 行的文件 | 16 / 12 / 16 | 16 / 12 / 14 |
| G5 以领域命名的文件：`agent` / `toolhub` | 9 / 9 | 7 / 8 |
| G6 共享层对领域包的 import | 1 | 0 |

`browser_login_block.go` 变为 `login_handoff.go`：核心保留暂停与恢复的生命周期，每个登录决定都问 `workflowprofile.LoginHandoffProfile`（8 个方法），由 `agent/browser` 提供。黄金测试记录了交接的审计序列，它没有变化。`internal/ratchet` 中的棘轮在数字上升时失败。
