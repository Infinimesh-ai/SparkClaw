# Changelog

> 语言： [English](../CHANGELOG.md) | 简体中文

所有重要的项目级变更都应记录在这里。

项目目前处于 pre-1.0。Breaking changes 可能发生，但当它们影响 users、operators 或 contributors 时应记录。

## [Unreleased]

### Changed

- 主机浏览器从 Chrome for Testing 换成官方 Google Chrome 稳定版（159.0.8154.112），已有 Profile 的登录保留。
  Google Chrome 不理会 `--load-extension`，因此 Bridge 和 Automation Script 两个目录要在 `chrome://extensions`
  里手动加载一次。见 `docs/browser-runtime.md` 的“加载扩展”。

### Fixed

- JingSi 的任务在主机浏览器里不再沿用别的对话留下的页面；此前可能把那里填过的内容一起提交。被拒绝、失败和取消的任务会关掉自己的页面。
- “当前页面”和它的网址写在一起时算同一个页面，不再反问是哪一个。页面已经关掉时会说明，并请用户给出网址。全角括号里的网址到括号为止。
- 随机编号或摘要里碰巧含有 `2fa` 时，不再当成两步验证提示；此前会让不需要登录的网页任务停在登录待办上。

### Added

- JingSi 的网页任务在主机浏览器里完成后可以带回页面截图（`result_screenshot`，草案）。见 `docs/jingsi-runtime-v1.md` 的 “Result screenshot”。
- JingSi 执行的浏览器位置（`browser_placement`，InfiniCenter 决策 ProjectGroup-2/0061，proposed）：浏览器工具可以在发起
  消息的电脑的内置浏览器里执行，不会改到别处；登录以带类型的待办返回，向网站提交每次都要批准。link 契约的审批增加可选的
  `kind`。见 `docs/jingsi-runtime-v1.md` 的“浏览器的执行位置”。
- 执行 JingSi 保管的目标的一轮（`goal_run`），以及把本机目标一次性交给 JingSi 的接口（InfiniCenter
  决策 0055，proposed）。见 `docs/jingsi-runtime-v1.md` 的“目标的一轮”。
- 可选：把同步到的邮件复制进 JingSi 数据区（`jingsi_runtime_v1.mail_zone_file`，InfiniCenter 决策 0055，
  proposed）。见 `docs/jingsi-runtime-v1.md` 的“数据区中的邮件”。
- JingSi Runtime 应用链路扩展（InfiniCenter 决策 0054，wire 为草案）。Submit 可以携带
  上下文包（最近消息、附件、时区），并声明 `delta`、`progress`、`approval`、`clarification`
  能力，分别对应流式正文、工具进度、经 `POST /v1/execution-approvals:resolve` 决定的审批，以及
  终态 `clarification_required`。JingSi 的 run 不再跨任务读写历史，保留期清理会删除其隐藏会话。
  不带新字段的请求行为不变。JingSi 的 run 只会路由到已授权的能力，没有合适能力时改用文字回答（核心就是
  副作用的请求才失败），缺少授权或工具时以 `capability_not_granted`、`tool_unavailable` 说明，路由时读取提交的记忆摘要，"记一下"直接确认，未授予卡片工具时用文字回答
  天气问题，并可配置助手名称（`jingsi_runtime_v1.assistant_name`）。见 `docs/jingsi-runtime-v1.md`。

- 架构重构（2026-12-09/10，[方案](docs/architecture-refactor-plan.md)）：
  LocalMind 及其他 MCP 客户端经链路层访问 SparkClaw。控制台新增 `service`
  设备类，链路契约新增 `mcp.dispatch` 操作（仅 `service` 可调用；`domain.call`
  的方法现在声明允许调用的设备类），`link-helper mcp` / `mcp-join` /
  `mcp-redeem` 提供本地 stdio MCP 端点。Telegram 与微信共用一个渠道中立的
  dispatcher；一个保留任务清理各台账表；MCP manager 校验 profile 的工具契约。
  桌面主进程把有意忽略的错误记到 `<userData>/logs/desktop-diagnostics.log`
  （有上限，不含请求内容）。

- ISCP 邮件草稿支持审阅并发送 SparkX 桌面工作台数据中已归属的本机文件，
  文件名／大小／哈希绑定草稿版本，经加密文件传输上传冻结字节，另需 `files.read` 权限，
  结果未知时持久防重发。配套本地 App-CLI `.12` 可从已记录补丁重复构建。
  补齐生产默认配置下的原生后台截图及永久授权删除／重启验收；真实邮件
  provider 开放仍需对应账号与投递证据。ASR／TTS 验收暂缓。

- 新增普通 Web 与 Electron 工作台完整认证的本机共享后端链路：部署预置桌面
  Client、Owner 签发一次性 Web Client 凭据，共用一套 Gateway／PostgreSQL／
  workspace，使用认证失效通知 SSE 与有界轮询恢复，严格按 Owner 隔离，并移除
  `18795` 工作台配对监听。一次性 PostgreSQL 与 Docker LAN 资格测试已覆盖独立
  桌面／Web 身份、双向 CRUD、文件、两秒内刷新及伪造本机来源拒绝；重建的 ARM64
  AppImage／DEB 也分别通过认证 HTTP／SSE／WebSocket 制品资格测试。生产上线及
  目标设备麦克风／HTTPS 验收仍是独立发布门槛。
- 新增 ISCP v0.2 托管模式：`iscp-bridge enroll-ticket` 子命令把 Cloud 签发的 pairing
  ticket v3 兑换为 `mode: "managed"` 注册 bundle；新增托管 session 层，由 Bridge 持有
  Trust Grant 并主动向只作应答方的手机发起会话；并按 Relay descriptor 声明的能力，主动
  完成 Trust Grant 自动续期与 Relay 凭据恢复。旧版外部签发的双 grant 注册契约保持不变。
- 新增面向手机首页的只读投影 `agent.activity.list.v1` 与 `agent.snapshot.get.v1`
  （能力 `agent.snapshot` v1），完全基于已有的审批、run 与通知状态聚合，不新增 store 实体。
- 新增 WebChat 原生边录边转写：Qwen3-ASR 持续返回 revisioned partial，同一 session 返回
  authoritative final；增加 browser-local 静音结束模式（默认关闭），并在录音中途发生任意
  realtime failure 后自动使用一份完整 WAV 执行 batch recovery。
- 新增网站可流式提供的安装器与 GB10 DGX Spark 部署入口：安全 clone/update checkout，
  在 `curl | bash` 中保留交互式 secret 输入，准备本地配置、下载并预热常驻模型组，启动
  Gateway/Sandbox/WebChat，并验证 ready 状态。
- 新增 Streamable HTTP MCP 发现与 ToolHub 注册，独立连接 Happy Team 任务端点和个人
  bridge；同时新增持久化 Happy supervised-plan 审批收件箱，支持 live plan 重试、编辑和
  remote-first reconciliation。
- 文档 OCR：可选启用的 OvisOCR2 适配器（`internal/documentocr`、`sparkclaw-ocr`
  compose 服务与 `SPARKCLAW_OCR_*` 配置），有界恢复扫描版 PDF 页面、增强图片证据，
  未配置时自动降级为关闭。
- LocalMind scoped workspace MCP 集成：身份锁定的发现、有界目录选择、命名空间化的
  `localmind.*` 动态工具与脱敏限长的结果投影；通过环境变量解析的 URL/token 显式启用。
- 受管入站 MCP/ISCP 访问：单次使用的哈希绑定访问票据、持久化对端绑定与幂等会话操作，
  经加密 ISCP bridge 与可选启用的 LAN `/mcp` 端点暴露；WebChat 提供 owner 侧传输开关
  与访问记录删除。
- 被动 ISCP 协作通知：按 owner 的持久化收件箱与 WebChat 全局通知中心。
- 微信通知绑定的 QR 登录改在受管可见 Chromium 配置内打开，不再调用宿主默认浏览器。
- 为历史 X11 浏览器表面 Host 新增隔离诊断套件：使用一次性 Electron 锚点和合成子窗口，
  在 runner 自建的 Xvfb 上验证精确锚点身份、焦点保持、裁剪及 Host／锚点崩溃后的安全
  detach；不连接在线 Browser Bridge 或生产 Chromium Profile。该路线仍退出产品实施。
- 新增完成纯软件资格验证的 Electron 桌面候选版本，锁定 Electron `44.4.3`：个人／任务页
  使用 sandboxed `WebContentsView`，具备精确任务／generation 归属、owner-local 单次
  Adapter 凭据、托管 Provider／导出脚本、范围化下载与权限、可选 WebChat“我的浏览 / 任务观察”、
  打包 Gateway HTTP/SSE／配对／语音连接和如实故障恢复。ARM64 AppImage／DEB 及校验和已生成，
  两种制品均独立解包启动通过；真实 Provider 登录、目标 GPU／DPI／IME／音视频、品牌图标、
  干净主机运行与生产切换仍是用户发布门槛。
- 当前态 architecture、deployment 和 development documentation。
- `zh-cn/` 下的中文项目文档镜像。
- DGX Spark model-serving guidance 和 benchmark evidence。
- 开源项目文件：license、contribution guide、security policy、support guide、code of conduct 和 GitHub templates。

### Removed

- 架构重构（2026-12-09/10）：所有设备传输都走链路层，因此删除旧 ISCP Bridge
  栈（`/api/bridge/v1/*`）、局域网直连 `POST /mcp`、本地 ISCP 配对
  （`/api/iscp-pairing/*`、`settings.mcp.pairing.*`）和配对引导
  `/api/pairing/*`；设备只经控制台配对。删除 `/api/clients` 和 WebChat 设置里
  的客户端列表。没有客户端使用的 HTTP 路由已删除，现在返回 404：
  `/api/v1/executions*`、`/api/v1/installations`、`/chat`、
  `/api/tools/{name}/invoke`、`/api/profiles*`、`/api/message-history` 和
  `/api/deliveries*`。删除文件状态后端：`state.backend` 默认 `postgres`，配置为
  `file` 时启动失败。另删除：27 个旧工作流修订、evaluator 服务、
  `tools/browser-surface-host`、`packages/tool-schema`、
  `packages/policy-engine`、无人读取的配置和旧微信聊天表。升级时运行迁移
  0028（删除 `weixin_chat_sessions`/`weixin_chat_messages`）、0030（删除
  `iscp_onboardings`）和 0031（删除 `pairing_codes`）；schema 从 27 升到 31。

- Embedding 模型通道（`sparkclaw-embedding`，端口 8003）退役。切换 Qwen4 后意图路由
  只用一次 Fast 直接决策，已经没有任何地方调用 Embedding。删除了该通道及其操作、
  `SPARKCLAW_EMBEDDING_*` 配置、Compose 服务、常驻服务状态行和 WebChat 设置里的
  “Embed”行。Gateway 和 SparkX/WebChat 客户端必须一起发布：旧客户端仍会从
  `/api/config` 读取 `model.embedding`。

### Changed

- 链路层和 Gateway 改为基于 ISCP `v0.2.0-rc.2` 构建（原为 `v0.2.0-rc.1`）。链路帧现在只有
  通过认证后才算已收到：在 rc.1 上，认证失败的帧会占用它的序号，随后到达的真帧被当作重复
  丢弃，设备和后端都得不到任何提示。会话已经接受过的帧再次到达时仍然丢弃，会话保持不变，
  调试日志现在会注明它是重复帧。内嵌链路库（`services/link/mobile/linkmobile`）的应用从
  这个提交重新构建后生效。线上格式没有变化。

- Qwen4 切换的后续适配。字符串长度限制不再传给解码器：它会去掉换行，并在第一个双引号处截断
  文本；各调用方仍会检查长度。PPTX 整份改写会保留每个形状的段落；文字沿用模板字号的页面，
  在换行变化时也能正常修改。邮件、文档图片和目标证据的
  上限随模型窗口变化。麦当劳点餐会把餐品名称与做法要求分开，等待邮件的目标直接从用户邮箱
  读取，药品有效期中的“明年”会得到正确年份。新增带开关的真实模型测试覆盖这些路径
  （[结果](docs/qwen4-model-adjustment.md)）。

- 在本地 Qwen4 上测试照片、DOCX 编辑和 PPTX 视觉检查后的修复：请求中的引号不再卡住首次路由
  调用；文档编辑可以替换所有匹配；DOCX 同一个 run 中的多处替换全部保留；PPTX 视觉检查给出了
  判定值的定义；视觉修复调整形状层级后仍作用于原目标；模型调用不再复用服务端正在关闭的连接
  （[结果](docs/qwen4-model-adjustment.md)）。

- 产品部署默认值切换到 Qwen4。Local 与 Remote 选择 `sparkclaw-product-qwen4-v1`，部署检查也
  只接受该 profile。Local 使用固定 digest 的 ARM64 镜像加载 `Qwen/Qwen4-35B-A3B-FP8`。宿主机
  serve 脚本从 profile 读取默认 checkpoint。`dual-light` 保留自己的 Qwen3.6 checkpoint、镜像与
  容量 profile；此前导出的产品值会覆盖它们。Qwen4 的 Local 常驻资源尚未实测。
- 架构重构（2026-12-09/10）中运维和客户端可见的行为变化：所有入口（HTTP、
  链路、Telegram、微信）的审批都经同一个决定服务，检查一致；没有关联会话的
  聊天不能决定审批。运行是否受阻由类型化标志决定，不再看“无法完成”之类的
  回答文本。审批后恢复的运行如果再次被取消或停在登录，保留该状态。运维开关
  和麦当劳授权读取工具注册表，因此“工作区文件”开关现在也覆盖 `pdf.*`、
  `text.*`、`document.*`、`images.*` 和动态 MCP 工具。HTTP 会话删除和重命名
  与链路层一致（有运行中的消息时不能删除；拒绝空标题）。HTTP 设置路由返回
  设置服务的校验码。台账保留期：消息接收和投递记录 30 天，渠道收件更新
  7 天，药箱操作回执和评测运行 90 天（迁移 0029 为回执加 `created_at`）。
  LocalMind 契约之外的工具改为禁用，不再拒绝整个 profile。`GET /readyz`
  不再创建目录：启动时创建，缺失时就绪检查返回 503。Bearer 认证每分钟最多
  写一次客户端的最后在线时间。

- 依赖在当前主版本内同步上游：Go 1.27.4（Go 1.25 已退出上游支持），并更新
  `golang.org/x/*` 与 pgx 5.13；Node.js 26.13.1；Playwright Library/Core 1.65.1、
  Playwright MCP 0.0.85、Playwright CLI 0.1.23，下载/完成补丁已重新定位；固定的
  宿主 Chromium 159.0.8154.6（ARM64 使用 Playwright build 1255，x86_64 使用
  Chrome for Testing）；Electron 44.11.3；PPTX 视觉质检使用 Gotenberg 8.40.0、
  LibreOffice 26.8.2.2 与 pypdfium2 5.15.2；基础镜像升级为 Alpine 3.24、nginx
  1.31 以及 Debian 13 的 Node/distroless 镜像。Gateway 只接受新的 Desktop
  controller 版本，因此 Gateway 与 Desktop 必须成对发布。有破坏性变更的大版本
  （Electron 45、TypeScript 7、Vitest 5、lucide-react 1、jsdom 31、
  @electron/asar 4、Gotenberg 9、msoffcrypto-tool 6）以及 vLLM 镜像内的 ASR
  运行时依赖暂缓升级。

- WebChat 和 SparkX 桌面客户端对齐更新后的 Spark X 设计：共享界面整体收紧密度，
  新增带文字的“新建对话”入口、仅保存在本机的对话归档，简化消息头部并采用更轻的欢迎页。
  桌面端绘制自己的标题栏，内嵌 macOS 窗口控件并提供后退/前进页面历史。
- SparkX 桌面标题栏按侧边栏分栏划分并显示当前对话标题；侧边栏行参照 Codex，标题渐隐、悬停时单次滚动，
  并提供悬停操作和右键菜单；对话历史在滚动边缘渐隐；日程页新增示例请求；邮件界面内缩；
  窗口默认按 1250x800 打开，不再是 1440x900。内置浏览器在对话旁以 440px 打开，拖拽宽度只保留到重启，
  加宽后仍可拖回，标签页显示在标题栏中。侧边栏可拖到为对话留出空间的任意宽度，越过最窄宽度继续拖动即隐藏；浏览器边缘越过最窄宽度即关闭，越过最宽宽度即加宽覆盖对话；浏览器覆盖对话时，提醒按钮左侧保留一个对话标签用于来回切换。新对话的输入框保持在底部。
- 下载后的 SparkX 桌面端改为使用一份后端签发的 `sparkclaw-connect-v1...`
  连接凭据解锁，不再分别填写公开后端 JSON 与设备 Token。Linux 首次／恢复领取命令和
  已登录桌面端的设备设置都会生成该 bundle；主进程仍在发送 bearer 前校验 CA、主机名和
  固定的叶证书指纹。
- 确立 Electron 自带 Chromium 为唯一桌面浏览器架构，使用原生个人／任务视图，
  通过 Electron 适配层保留现有 Controller、Playwright MCP/CLI、任务归属及固定脚本
  控制模式。双语设计明确脚本能力迁移、新 Session 登录、后台常驻和如实故障恢复；
  外部窗口挂载、专用 X Server、串流及其他引擎路线退役；CI 中的 X11 套件仅作诊断。
  纯软件实施阶段现已全部完成，但尚未部署或切换浏览器运行时。
- SparkClaw Chromium 现在使用 Chromium 支持的
  `--silent-debugger-extension-api` 参数启动，Browser Bridge 临时控制不再在页面上方显示
  Chrome 调试状态栏。控制范围仍严格绑定任务标签页：用户关闭该标签页即撤销对应附着，
  最后一个任务标签关闭后连接随即结束，不关闭 Chromium，也不触碰 Owner 标签页。
- Browser Bridge 后台邮件任务现在统一复用一个非聚焦的专用任务窗口，Task Tab 绝不进入
  Owner 正在使用的窗口。首个 Task Tab 以非激活方式创建，专用窗口 ID 持久化在扩展 Session
  Storage 中，使 Manifest V3 Worker 重启后继续复用该窗口而不会再开一个；显式聚焦 Handoff
  语义保持不变。
- QQ 邮箱采集现在允许受管 Reader 就绪期间发生一次瞬时的初始文档替换。只有尚未发出
  Provider 查询的本地轮次重置会在重新核验来源与已登录路由后重试，使健康页面能够进入
  30 分钟复用池，同时不会重放 Provider 请求。缓存客户端未再次发出 `/list/maillist`
  请求时，恢复后的已登录 `/home/index` 路由也可提供其同源 Session 绑定；有界且仅含阶段名的
  诊断能够区分列表契约失败，不记录账户、邮件数据、URL 或 Provider 响应。
- 凭据密钥迁移改为 fail-closed：部署与启动预检发现已有 SparkClaw PostgreSQL volume、
  但当前安装目录缺少 `data/memory/gateway-credentials.key` 时会拒绝启动，并校验恢复后
  密钥文件的格式与权限；Gateway 在 readiness 前用当前密钥验证全部已存凭据，`/readyz`
  同时投影 Vault 状态。通知绑定的未来过期时间不再把 mutation 与审计时间戳推进到未来。
- 定时任务创建恢复为点击页面原有创建按钮后打开聚焦要求弹窗；弹窗直接提交
  `/api/schedules`，Gateway 无需通用意图路由即可选择 `schedule.manage#create`，并在隐藏的
  schedule context 中执行，因此不会新增或切换工作台对话。创建成功关闭弹窗，需澄清时保留
  输入；Guard、Workflow 执行、审计、结果原位展示和任务列表刷新保持不变，typed edit/delete
  行为不变。
- 入站 external-AI MCP 对话现在按请求使用相互隔离的隐藏临时 session，且不会出现在
  WebChat 中。operation 成功、失败、取消或撤销进入终态后，会删除该请求的 session-scoped
  记录，同时保留 durable 幂等 operation result 与脱敏 lifecycle audit。

- JingSi Runtime v1 在真实 consumer allow/deny 与重启回证后，始终执行 accepted 决策 0034
  的 effect 词汇表。先独立提交默认开启，再删除兼容配置与环境变量；旧设置会导致配置加载报错。
  legacy 准入退役后不能执行工具，旧部署须先排空在途任务再升级；grant 与终态对账保持不变。
  文档预检在格式嗅探或登记读取文件前先验证授权，修复了 execution 最终拒绝却已读取文件的缺口。
- JingSi Runtime v1 运行边界：新增 `jingsi_runtime_v1.retention_days`
  （`SPARKCLAW_JINGSI_RUNTIME_V1_RETENTION_DAYS`，默认 30，`0` 表示永久保留，加载时校验），
  每小时清理超过保留期的终态 execution 记录与 negative fence，非终态工作永不清理；已接受但
  尚未运行的 execution 超过 4 × `max_concurrent` 后，Submit 返回可重试的 `runtime_unavailable`
  Problem（`retry_after_ms=5000`、无副作用），挂起的 goroutine 因而有界；在 Gateway 绑定
  提供方生命周期之前所有操作返回 `runtime_unavailable`，不会有 execution 在不可取消的
  context 下运行；提供方通过 `slog` 记录 bearer 拒绝（仅计数）、幂等冲突、持久化失败、
  队列拒绝与终态结果，日志不含 goal、Memory Context、摘要或 bearer。
- JingSi Runtime v1 授权投影：scope 前缀、adapter 身份与 approval policy 枚举统一放在一个叶子包
  （`internal/jingsiscope`），由工具暴露与 run 预算共用同一个 fail-closed 解析器；无法解析的投影
  会关闭该 run（无工具、无工具调用）。`data_scope` 与 `network_scope` 现在在工具暴露边界强制执行：
  把工具声明的每个 effect 映射到 JingSi 必须授予的 token（`external.*` 对应 `network_scope`，
  `workspace.*`/`local.read`/`local.write` 对应 `data_scope`）；无 effect 或 effect 未映射的工具对
  所有 JingSi execution 隐藏，映射表记录在 `docs/jingsi-runtime-v1.md`。`budget.max_output_bytes`
  不再投影进 run（只由提供方限制结果摘要）。execution 现在把交付的附件报告为不透明的版本化
  `artifact_refs`，并在终态事件前为每个引用发出一条 `artifact.available` 事件。
- 第六轮评审的裁决落地：打开邮件提供方登录浏览器前必须先启用该提供方（登录不再改动启用开关，
  WebChat 登录按钮跟随开关）；上一进程遗留为 `executing` 的 run 在 Gateway 启动时标记为
  `failed` 并记录 audit `run.interrupted_by_restart`，不再永久显示执行中，LocalMind 任务设计
  不再声称轮询可跨重启恢复；非 loopback 的 `gateway.bind` 在既无 pairing 又无 API token 时打印
  启动警告；移除失效的 `model.fast.mtp`/`model.deep.mtp` 字段、从未产生的
  `ModelCall.fallback`/`error_note` 字段（Postgres 迁移 `0011` 删除该列）及其 WebChat 类型；
  JingSi Runtime 的 request key 文档化为绑定到已认证 caller（契约禁止跨 space 复用），结果摘要
  在契约 131072 字节响应上限内钳制为 64 KiB；ASR 文档化为不在模型容量契约范围内。CI 在
  `INFINICENTER_TOKEN` secret 授予中枢只读权限时运行中央 JingSi 契约门禁。
- Store 与 Gateway 遥测：`GET /metrics` 的消息、运行、模型调用、工具调用与
  情节摘要总数现在来自有界的 Store 聚合读取（`CountVisibleMessages`、
  `CountVisibleRuns`、`ModelCallStats`、`CountToolCalls`、
  `CountEpisodeSummaries`，memory、file 与 PostgreSQL 三个后端均已实现），
  不再在每次抓取时列出全部记录。导出的指标名称与数值保持不变。
- Approval 携带 `arguments_immutable`，由新的 `ToolDefinition.ArgumentsImmutable`
  标志（`email.send` 置位）投影而来；执行器指纹校验、`POST /api/approvals/{id}/modify`
  的 `409`，以及 WebChat 的编辑入口都读取该标志而不再匹配工具名。Postgres 迁移
  `0010` 新增该列；升级前已持久化的 Approval 报告为 `false`，服务端仍拒绝修改。
- 邮件自动化：Gateway 的提供方注册表由 Controller 注册表生成（`provider_scripts.json`，
  用 `npm run sync:provider-contract --prefix tools/browser-controller` 重新生成）；
  Go 侧从未使用且已漂移的登录 URL 与允许 Origin 副本已删除。提供方脚本失败通过共享的
  `app.ToolErrorEmail*` 代码分类；QQ 邮箱的 `body_too_large` 现报告为 `email_invalid_input`
  而非 `email_provider_unavailable`。
- 集成设置：凭据检查 API 从未返回文档中的 `checking` 状态（在任何响应前即被覆盖），
  状态表已删除该行；WebChat 继续自行渲染进行中的标签。Browser control 在校验进行时
  仍上报 `checking`。
- 密封的 PPTX 候选不再在制品存储中无限堆积。审批通过的发布在完成状态落盘后立即
  删除候选字节与清单（审计事件 `document.pptx.candidate_discarded`）；每小时的
  保留协调器按有界分页清理 `pptx/sealed/` 下超过 24 小时审批 TTL 的对象（审计事件
  `document.pptx.candidate_expired`）。制品存储接口新增有界的
  `List(prefix, startAfter, limit)`：文件系统与 S3 后端已实现，未实现的后端返回
  显式错误，清理任务记录告警并跳过，而不是静默不做。
- Store：内存与 File 后端改用二分查找插入维护每个 session 的 tool call 与 episode 顺序，
  加载快照时每个 session 只排序一次，默认 File 后端的 Gateway 启动时间不再随 session 长度
  平方增长（4000 条 tool call 加 4000 条 episode 的 session 从 1.37 s 降到 7 ms）。
  recent-history 的排序契约保持不变。
- 配置：`SPARKCLAW_MODEL_MODE` 与 JSON 字段 `model.mock` 已退役；自模型容量契约落地以来，
  两者一直无效，因为所选容量 profile 的 `mock` 标志是 mock 路由的唯一来源。现在设置任一项都会
  在配置加载时报错，并提示改用 `model.capacity_profile` / `SPARKCLAW_MODEL_CAPACITY_PROFILE`。
  该变量已从 compose、env profile、部署校验器、CI、`run-eval.sh`（现根据容量 profile 推导
  `SPARKCLAW_EXPECT_REAL_MODELS`）和 `local-dev-env.sh` 中移除。
- 配置：`OPENAI_API_KEY` 成为正式配置项（`ModelConfig.APIKey`，仅限环境变量），由模型路由器
  在每次请求时附带，不再逐请求读取进程环境；非 mock lane 的 base URL 指向远程主机而密钥为空时，
  启动时记录一条警告。
- 配置：gateway 二进制不再内置构建机器上的 `configs/model.profiles.json` 路径；
  `model.capacity_catalog` 相对配置文件解析，内置默认值相对工作目录解析，
  `SPARKCLAW_MODEL_CAPACITY_CATALOG` 为显式覆盖。
- 配置：`docker/compose.yaml` 的 `SPARKCLAW_BROWSER_EXTENSION_CONNECT_TIMEOUT_MS` 回退值改为
  文档记载的 20000 ms（原为 15000）；新增契约测试将 Go 默认值与 `configs/sparkclaw.default.json`、
  `docker/env/sparkclaw.product.env` 和 compose 回退值逐项比对，包括产品 profile 有意设置的
  200000 字节阶段证据预算。
- 部署：`docker compose` 现在要求显式提供 `SPARKCLAW_MODEL_CAPACITY_PROFILE`
  （此前默认 `mock` 会在绕过部署脚本时把所有模型调用静默路由到 mock 路由器），
  vLLM 容量入口拒绝标记为 `mock` 的 profile，compose 中 `SPARKCLAW_PAIRING_REQUIRED`
  默认为 `true`，重复的 `dgx-spark-local` 容量 profile 已删除。
- 托管浏览器窗口（微信扫码登录）在打开后会交接给所有者；Playwright bridge 在后台打开
  标签页，此前页面已创建但从未显示。
- PPTX 最终渲染视觉 QA 在每次修复后重新审查整个授权页选择（此前没有修复项的页上的
  阻断问题可能在密封前消失），把缺失的 Python 运行时报告为渲染器不可用而不是证据完整性
  失败（shadow 阶段不再中止受治理的变更），并在修复预算耗尽时记录
  `pptx_render_repair_exhausted`。
- PPTX 最终渲染视觉 QA 会校验其所声明的渲染器栈：Gotenberg、LibreOffice 与 pypdfium2
  的 pin 成为配置项（`SPARKCLAW_PPTX_VISUAL_QA_{GOTENBERG,LIBREOFFICE,PDFIUM}_VERSION`，
  默认值不变，并由测试对照 Compose 与文档运行时的 pin），密封 manifest 记录配置值，
  运行中的 Gotenberg 或 pypdfium2 版本与 pin 不一致时在所有阶段都以
  `pptx_render_stack_mismatch` 终止准备。Fast 评估遗漏必需的 fact review 时报告为
  `pptx_render_model_invalid` 而不是 `pptx_render_model_unavailable`。
- 邮件自动化：提供方脚本的超时与输出无效代码映射为 `email_script_timeout` /
  `email_script_invalid_output` 而不是 `email_provider_unavailable`；`/api/email`
  错误携带 `code` 与 `retryable`；store 失败返回有界消息；控制器调用受脚本预算约束。
  失效的 `adapters.emailAutomation.scriptDir` 设置与 `SPARKCLAW_EMAIL_SCRIPT_DIR` 已移除。
- 集成设置：失败的 operator 或 household 激活可从设置面板重试，凭据写入失败不再
  破坏内存中的凭据列表。
- JingSi Runtime v1 路由共享网关限流器，运行状态无法持久化的执行会成为显式的 `failed`
  结果，`internal/contracttest` 的中央契约门禁在缺少同级检出时跳过（或读取
  `SPARKCLAW_JINGSI_CONTRACT_MANIFEST`）而不是让每个全新克隆失败。
- LocalMind grounding 只对显式 LocalMind 工作流的运行替换最终答案，且不再在每条
  路由消息上扫描完整会话工具调用历史；格式错误的 JingSi `max_tool_calls` 预算在
  step loop 中改为失败关闭，与工具暴露层一致。
- 浏览器控制器：显式映射 `browser_lane_unavailable` 与 `browser_controller_stopping`，
  无 deadline 的控制器调用获得 5 分钟兜底，CI 现在运行 browser bridge 测试套件。
  Bridge native host 与 Controller 的 Unix socket 现在从创建起即仅所有者可访问
  （在 `0077` umask 下绑定并在就绪前设为 `0600`），不再在监听器已接受连接后才收紧。
- 浏览器运行时（第七轮）：Playwright Tab List 与 Snapshot 解析以从固定版本 MCP/CLI
  包录制的 Golden 为准（此前 Fake 的形态是臆造的）；Bridge 在 `chrome.storage.session`
  中记录自己创建的标签组，Stale Cleanup 只关闭这些组（此前名为"SparkClaw task"的
  所有者标签组会被清空），因此新增 `storage` 权限并更新制品校验和；Relay 握手失败时
  关闭其 Socket；Gateway 关停与 Session 释放不再等待进行中的控制器调用（被挡在进行中
  操作之后的释放返回 `browser_busy` 并在后台完成）；`tools.browserAutomation.provider`
  必须为 `playwright-extension`，`adapters.browserAutomation.startupTimeoutMs`
  （现为获取 Session 的等待上限，500 到 30000 毫秒）会被校验；删除了无人读取的
  `require_visible_environment` 参数、从未发出的 `tabs.select` / `page.reload`
  控制器操作以及 `browser_click` 要求；浏览器控制状态上报 `cli` / `cli_version`；
  Controller 到 Gateway 的错误码只在一张共享表中定义。
- 实验性 JingSi LAN presentation route 统一移至 `/api/jingsi/v0/` 前缀
  （`POST /api/jingsi/v0/messages/stream`、`GET /api/jingsi/v0/client-events{,/head,/stream}`，
  面向手机的 readiness 探测改为 `GET /api/jingsi/v0/readyz`）。Gateway 自身现在会在这些
  route 上拒绝非私有地址 peer 与非私有 browser origin；LAN 端口可用
  `SPARKCLAW_JINGSI_LAN_PORT` 配置（默认 `18793`）。
- Qwen3-ASR image 现在由一个 SparkClaw-owned runtime 同时处理 batch/realtime，把全部 model
  call 串行固定在一个 owner thread，并在声明 ready 前完成首次 inference warm-up。Gateway
  只通过 authenticated single-use WebSocket ticket 暴露 realtime，并与 batch transcription
  共享 admission capacity。
- 开机启动现在为每个 Docker/NVIDIA readiness probe 设置硬超时，doctor 会发现过期的
  systemd unit，并默认把 Qwen3-ASR 纳入单 Fast 原子常驻组与 Gateway runtime；
  固定 ASR KV cache budget 避免 utilization 估算得到负的可用 cache。
- 部署启动现在把产品 template 对齐到 PostgreSQL，且不迁移旧 file snapshot；
  healthy/current 模型组会被保留，degraded 模型组会原子整组恢复，同时提供显式 force-refresh
  flag；WebChat host port 由一个经过校验的配置统一拥有；readiness 内置于 vLLM 镜像并使用
  best-effort tmpfs marker；boot reconciliation 由最长四小时的 oneshot systemd unit 约束。
- 受管微信 QR 登录 Chromium 窗口现在使用独立的 per-binding lock 与固定 10 分钟 sliding
  lease。30 秒 janitor 会重试失败的过期清理；graceful shutdown 会在 browser adapter 关闭前
  释放全部 tracked window；无关 owner 不再因另一窗口的 browser round trip 而串行等待。
- Connector 启用现已在一个家庭 Gateway 内按 owner 隔离：启动时把全部 owner 的持久化 setting
  恢复到 write-through cache；每 channel 一个共享 worker 使用 owner gate；一个 owner 关闭不会
  停止另一 owner 的 runtime；已接纳 reply 会排空，未 dispatch input 会暂停；预加载失败会阻止
  Gateway listen。`/api/config` 的 `operator_enabled` 现在返回真实静态启动默认值。
- 为文档决策、文档/浏览器模型阶段和最终化统一了消费者级证据投影与谱系/覆盖 audit；
  增加规范化文档操作候选、带 approval 前临时 layout/preservation 预检的一次受限 PPTX
  语义修复、PDF claim coverage、浏览器 transition 证据、重复 action 阻断和确定性 visible
  presentation equivalence。
- 默认 `npm start` 与安装器路径现在使用 PostgreSQL-backed 产品运行态，在 Gateway
  之前启动并等待 PostgreSQL，且不再应用原有的 file-backed `minimal` 覆盖。
- 模型服务 health check 与联合启动现在允许有界的数小时冷下载，不再因原有的短 ready
  窗口而过早失败。
- 将 `document.edit` 升级到 revision 6：XLSX 现在使用类型化有界 sheet 证据、绑定证据的
  workbook/cell/row/sheet 修改、只更新前缀的 `update_row`、六种明确 operation 选择边界和
  失败关闭的 OOXML package 校验来保护每个生成副本。
- 用当前可维护文档替换旧 planning、audit 和 handoff documents。
- 将 intent routing、messaging/scheduling、browser、document、integration 和 WebChat
  文档合并为六份当前专项手册和一份文档索引；删除 29 对已完成或被替代文档。
- 将 runtime skill packages 排除出 bilingual documentation mirror，因为 skills 独立演进。

- `GET /readyz` 的常驻服务状态现在通过新的有界读取
  `RunRepository.LatestModelCallsByLane` 只读取每个 lane 最新一条 model call
  （Postgres 使用 `DISTINCT ON`，并由 schema migration `0009` 为 `model_calls`
  增加 `(lane, started_at DESC, id DESC)` 索引），不再在 WebChat 每 5 秒轮询时
  加载全部已持久化的 model call。

### Validated

- 已验证 Qwen3-ASR candidate 的冷启动 readiness 与首请求预热、batch output parity、真实
  4.439 秒 partial/final stream、按录音速度发送且未超过 5 秒 backpressure bound 的 60 秒
  stream，以及 realtime/batch capacity 的互斥与释放；desktop/mobile fake-microphone pass
  也验证了 AudioWorklet 到草稿的完整路径，健康路径未发起 batch request。
- 证据投影改动通过 Gateway build/test/vet、WebChat test/build、双语文档检查、doctor
  和 47 条隔离 mock/file golden eval。
- PostgreSQL 产品启动 Compose 选择与 readiness。
- WebChat production build。
- Gateway skill registry test。
- Docker Compose config validation。
- `scripts/doctor.sh`。
- Markdown link 和 language-switch checks。
