# SparkClaw 文档索引

> 语言： [English](../../docs/index.md) | 简体中文

- [三端连接层设计](client-link-layer-design.md)和[连接协议](link-contract.md) — 当前设备连接、会话同步与业务操作。
- [任务期间后台保活设计](designs/client-background-run-follow-design.md) — 设计，未实现：手机和手表在本机任务进行期间保持连接，并通知结果。
- [App-CLI 退役：邮件改走 Automation Script MCP](app-cli-retirement-automation-script-migration.md)和[邮件用户脚本处理器契约](mail-userscripts-contract.md) — 当前邮件运行时：Automation Script 扩展中的用户脚本经 MCP 调用，发信台账在 Gateway；App-CLI 已于 2026-11-27 删除。
- [工作台传输迁移](workbench-retirement-migration.md) — 退役组件与验证状态。
- [草稿](workbench-drafts.md)、[主机计划](workbench-host-scheduler.md)、[桌面计划](desktop-scheduling.md) — 持久化与到期行为。
- [工作台实施记录](archive/workbench-convergence-implementation.md)、[配套发布](archive/workbench-release.md)和 [R3 验收](reports/client-r3-implementation.md) — 历次发布及验收记录。

## 从这里开始

| 文档 | 用途 | 权威范围 |
|---|---|---|
| [README](../README.md) | 项目概览、快速启动和当前状态 | 项目入口 |
| [架构](architecture.md) | 当前实现、runtime 拓扑和工作台归属 | 实现事实来源 |
| [工作台与执行服务统一重构](archive/workbench-runtime-convergence-design.md) | 十月工作台统一重构方案与当时验收 | 桌面传输和会话归属已更新 |
| [客户端与后端架构 R3](archive/client-backend-architecture-design.md) | 原客户端归属、LAN、内嵌控制和切换设计 | 历史设计，结合当前适用说明与后续证据阅读 |
| [部署](deployment.md) | 本地、Compose、DGX Spark、状态、备份和排障 | 运维手册 |
| [开发](development.md) | 仓库结构、实现规则、验证和扩展流程 | 贡献者手册 |
| [Workflow 能力矩阵](workflow-capabilities.md) | 当前 Workflow runtime 确切可执行的能力 | 用户可见能力清单 |

## Runtime 手册

| 文档 | 范围 |
|---|---|
| [Workflow 执行](workflow-execution.md) | Workflow 原生执行流水线、步骤循环及其协议、预算、恢复语义和扩展点 |
| [Workflow 证据所有权与复用](workflow-evidence-ownership.md) | 正在迁移的 Runtime/模型职责、单次采集多消费者复用、类型化 locator 绑定和 Profile 迁移门槛 |
| [意图路由](intent-routing.md) | 语义图、一次 Fast 直接意图决策、grounding 和单叶子分发 |
| [会话文件上下文与澄清设计](designs/conversation-file-context-and-clarification-design.md) | 已补全文件上下文边界、业务／交付拆分、签名澄清与一次消费、迁移及验收设计；源码接入仍未完成 |
| [有界上下文历史读取与 Invocation 快照设计](designs/context-history-query-design.md) | 已接受的一次性有界 Store 读取、固定 8/6/4/3 选择，以及不使用 cursor 或持久化 anchor 的单份进程内 invocation snapshot |
| [Tree 同 Session 上下文一致性设计](designs/tree-session-context-parity-design.md) | 已接受的共享选中历史源与整体 prompt admission，以及已实施的 strict Tree 评分 JSON 结构加固 |
| [Qwen4 模型项目调整](qwen4-model-adjustment.md) | P0a–P2 已实施，P3 部分实施，Embedding lane 已于 2026-12-08 退役：Qwen4（thinking off）实测结果，以及据此做的上下文预算放宽、可重复执行的 workflow 节点、以模型直接决策取代 Tree + Embedding 融合的意图识别，以及 Qwen3.6 时期适配的清理 |
| [取证回路设计](evidence-gathering-loop-design.md) | B1 与 G0–G4 已在本地提交（2026-12-09），同日部署到 work2，尚未推送：所有信息获取节点统一为一条链路——Runtime 下限之上由模型判断充足性、只读能力的多步获取、拦截重复调用的 run 级账本，以及说明缺口的收尾；另含点击与表单填写两个浏览器 Workflow 的合并方案 |
| [模型输入输出容量契约](designs/model-capacity-contract-design.md) | 已接受的物理窗口与输出能力等级契约、超长问题拒绝、最终 admission、完成状态处理和 fail-fast profile 权威 |
| [消息与定时任务](messaging-and-scheduling.md) | 消息进入、Endpoint/Schedule Registry、Delivery Gateway、Web 直接发送和 Timer 执行 |
| [浏览器 Runtime](browser-runtime.md) | 当前持久 Chromium、SparkClaw Browser Bridge、Owner-scoped Controller、Task-tab 所有权、登录 Handoff、部署与安全约束 |
| [桌面客户端与内置浏览器设计](designs/desktop-client-embedded-browser-design.md) | 既有 Electron／原生视图实现及 Controller / Playwright 适配基线；客户端本地存储与 LAN 宿主控制已实现，当前归属见架构指南 |
| [内置浏览器执行期间只读与结束后交还设计](designs/desktop-browser-interaction-control-design.md) | 源码已实现：执行期间保持任务页只读，任务结束并清理后开放用户操作；已记录回归证据，已安装客户端的发布验收待完成 |
| [桌面端本地文件浏览设计](designs/desktop-local-file-browser-design.md) | 设计与首版实现：登录内 Files 入口、整机本地文件树、隔离预览标签、离线渲染器与客户端边界；记录源码/候选包证据及剩余发布验收 |
| [药箱界面参考 open-medkit 的适配设计](designs/medicine-box-open-medkit-adaptation-design.md) | 定稿：统计、搜索、效期筛选、默认卡片、详情快速加减数量；字段为名称／有效期／数量／位置／用途／备注，含本机 v1→v2 迁移；照片和文字录入共用同一核对步骤；两个阶段已实现，尚未发布 |
| [药箱查询与编辑路由设计](designs/medicine-query-routing-design.md) | 设计稿第四版的本地源码实现：药箱数据改为 Gateway 存储、按邮箱方式同步到客户端；一级路由 `medicine` 下设药箱内容查询（记录与按症状建议）、支持批量新增／修改的药箱信息编辑（字段明确直接写，缺失或不明确时审批表单补全）、药品信息查询（Info 或直接调用模型，判断失败走 Info）；分三个阶段配对发布；已记录源码测试与浏览器交互验证，尚未部署或安装 |
| [Electron 桌面浏览器实施交接](reports/desktop-electron-implementation-handoff.md) | 四阶段实施记录、代码入口、资格证据和剩余用户验收门槛 |
| [桌面发布与切换方案](reports/desktop-release-plan.md) | 候选哈希、安装／更新／卸载策略、目标主机验收、原子切换与整版回滚 |
| [Web 与桌面客户端共享本机后端设计](archive/local-shared-backend-design.md) | 已实现基线：共享 Gateway／PostgreSQL 与客户端刷新；R3 替代非邮箱共享存储及桌面仅回环限制 |
| [macOS 桌面端设计 R3](archive/macos-lan-desktop-design.md) | 重评 R2.1／R2.2：本地非邮箱数据、后端邮箱同步、LAN 身份及统一的客户端仅内嵌浏览器控制；历史设计，已有部分原生证据与剩余实机门禁 |
| [Mac 源码同步与连接指南](archive/macos-connection-guide.md) | 配套 Mac 源码／构建命令，按提交记录连接与实机验收 |
| [导出 AI 平台对话：登录与 workspace 保存](designs/ai-conversation-export-design.md) | 与浏览器／文档同级的四平台分支；监听油猴下载、原始 JSON 入 workspace 与文件回执 |
| [AI 对话时间线批量导出](ai-conversation-batch-export.md) | RevivalStack 批量控件、原生 Bridge CLI、校验后的文件进度、集合检索与覆盖限制 |
| [Playwright 扩展浏览器迁移设计](designs/playwright-extension-browser-design.md) | 已完成的 Browser Bridge MCP 与确定性 CLI Lane 迁移设计和验收记录 |
| [浏览器邮箱 Workflow 设计](designs/browser-email-workflow-design.md) | 单封未读邮件来源采集、发送邮件、确定性 Admission、发送审批与 Unknown-outcome 不变量 |
| [App-CLI 应用控制扩展设计](archive/app-cli-email-extraction-design.md) | R3 公共生命周期、执行器、监听与邮件抽离已实现；保留 SparkClaw 浏览器宿主，生产验收待完成 |
| [邮件管理整体与阶段设计](designs/email-management-design.md) | 实施契约：跨收件邮箱事项、有界接收、固定归属、逐封查看与五阶段验收 |
| [邮件管理实施](designs/email-management-implementation.md) | Runtime／接口／界面改动、真实服务商覆盖、工程证据和未完成发布门槛 |
| [安全邮件原始排版预览设计](designs/email-safe-html-preview-design.md) | 待实施：持久化、版本化、沙箱隔离且零远程加载的富排版替代方案，覆盖无用户一次性切换、旧预览删除、删除语义与延迟门槛 |
| [邮件全链路优化](designs/email-pipeline-optimization-design.md) | 待实施：QQ／Gmail／Outlook 网络获取、油猴受管导入、可靠增量同步、摘要与正文按需阅读 |
| [邮件时间线增量同步](designs/email-timeline-incremental-sync-design.md) | QQ／Gmail／Outlook 实机验收门禁、双水位、直接本地批次恢复日志、仅一次随轮补齐、有界溢出缺口、不进入调度的终态告警与立即刷新 |
| [邮件跨轮读取复用](designs/email-cross-round-reuse.md) | 有界自有页面／连接复用、逐轮身份检查、收件准入证明续期与冷／热性能证据 |
| [邮件通知唤醒同步](designs/email-notification-wakeup-design.md) | 已采纳、待实现：服务商提示唤醒既有采集，保留 60 秒定期检查，独立观察生命周期、合并与恢复 |
| [网络原生邮件架构 v4](designs/email-network-native-architecture.md) | 提案：仅用浏览器会话重组——确切推送目标、学习原生请求模板并以响应证明、常驻 App-CLI 控制面、收窄锁与更快的展示平面传输 |
| [QQ 邮箱直连原生发送](designs/email-qq-direct-native-send.md) | 代码维护的 `qq_sendmail_v1` 模板、页内账号核对、私有内容传递、按响应判定结果与 `provider_rejected` 证明；QQ 是 Gmail、Outlook 的锚点 |
| [文档 Workflow](document-workflows.md) | 结构化读取、受限编辑、enrichment、保真校验和格式覆盖 |
| [大文档上下文](large-document-context-design.md) | 已在源码实现按上下文推导预算、结构优先检索、分析阶段 OCR、Office 索引和章节总结；不代表已部署 |
| [统一文档结构与评估证据](designs/document-structure-and-evaluation-design.md) | 本地已实现：所有支持大小均先获取结构，明确任务覆盖，内部证据显式启用、按需离线导出；待 owner 验收，程序不内置评审 |
| [文档结构树与分层展开](designs/document-structure-tree-design.md) | 设计提案，尚未实现：每个源版本一棵 canonical 结构树，只用原生结构、物理分组兜底、不推断标题，广度优先的有界目录、章节首句与按需容器展开 |
| [外部集成](integrations.md) | LocalMind task MCP、Telegram、微信、语音转写和 Infinimesh Info |
| [EzMcDonalds 分端接入](designs/ezmcd-split-integration-design.md) | R2 设计：Mac 获取凭据并以麦当劳钱包下单付款，work2 加密保存选餐会话、处理购物车与报价；报价刷新和准备撤销契约 |
| [EzMcDonalds 实现检查点](ezmcd-adapter-implementation.md) | 真实切换取餐 G2 已通过；加密会话基础和专项验证完成，G1 v5 与完整产品接入待完成，购买关闭 |
| [麦当劳点餐 Workflow 重构](designs/mcd-ordering-workflow-refactor-design.md) | R4：单一点餐功能与九节点确定性 Workflow，审批弹窗提问、默认值、最优惠方案、请求预算规划，结束确认并返回取餐码；源码已实现，未部署，未经真实下单验收 |
| [LocalMind Workflow](localmind-task-workflow-design.md) | 已实现显式文字委派、read/write Approval 拆分、有界状态查询完成、上下文 query 和 cancel |
| [WebChat 语音输入闭环设计](designs/webchat-voice-input-design.md) | Phase 1 稳定采集闭环，以及 Phase 2 native record-time ASR、partial/final reconciliation、silence stop 与 batch fallback 设计；LLM 润色推迟到 Phase 3 |
| [WebChat 语音 Phase 2 设计](designs/webchat-voice-phase2-design.md) | 规范性的 native record-time Qwen ASR transport、revisioned partial/final output、silence auto-stop、完整 WAV fallback 与 acceptance gate |
| [JingSi Runtime v1 提供方](jingsi-runtime-v1.md) | 专用认证 submit/lookup/status/cancel/events 接口、持久化 request-key 对账、scope 投影、恢复和运维配置 |
| [JingSi 局域网 Web 客户端互联](jingsi-lan-connection-design.md) | SparkClaw 侧已实现：专用 allowlisted LAN port 上一个服务端绑定 WebChat session、文本发送和过滤后的实时/补拉消息投影；JingSi client 改造与实体验证仍待完成 |
| [ISCP Bridge](archive/iscp-bridge.md) | 当前共享 Bridge；LocalMind 使用属于旧链路，JingSi 使用保留到 direct-LAN client 与实体验证完成 |
| [SparkX 与 SparkClaw 本地 ISCP 联调](archive/desktop-iscp-connection-design.md) | 已退役工作台端点的历史文本传输、续签和 Docker 实验记录 |
| [ISCP 能力扩展设计](archive/desktop-iscp-capability-expansion-design.md) | 已退役的工作台操作表、能力扩展与原界面验收 |
| [客户端内嵌 Browser Controller 经 ISCP 设计](designs/desktop-embedded-browser-controller-iscp-design.md) | 内嵌 Controller 设计及其在已退役工作台传输上的验收 |
| [ISCP 业务回执自动保留](archive/iscp-receipt-retention.md) | 已退役工作台业务回执日志的历史七天保留策略 |
| [公共 Relay 与服务端签发设计](archive/public-iscp-relay-node-issuer-design.md) | 已退役的节点签发服务与控制转发器设计 |
| [公共 ISCP 执行记录](archive/public-iscp-node-deployment.md) | 已退役签发服务与控制转发器的部署及回滚记录 |
| [统一第三方 ISCP MCP 接入](designs/unified-third-party-access-design.md) | 已实现本地 Route MCP runtime 与分离的 ISCP pairing、SparkClaw MCP access ticket；生产 provisioning、外部 gateway 验证和 LocalMind 旧链路删除仍待完成；不含 JingSi |
| [通用外部 MCP 安全防护](designs/generic-mcp-safeguards-design.md) | 通用 catalog 过滤/分类，以及与固定 LocalMind task adapter 共享的有界脱敏结果和 approval 持久化防护 |
| [按 Owner 的 Connector 启用](designs/connector-owner-runtime-design.md) | Issue #13 已接受设计：owner 隔离 setting、共享 channel worker、缓存一致性、排空语义与重启协调 |
| [WebChat](webchat.md) | owner 工作台职责、API 权威、刷新模型和前端验证 |
| [设置与集成配置](designs/settings-integration-configuration-design.md) | 已实现的设置目录，以及 Info 和出站 LocalMind MCP 的家庭级加密多凭据配置 |

## 运维与治理

| 文档 | 范围 |
|---|---|
| [模型加载](model-loading.md) | 单机和多机模型加载策略及验证状态 |
| [Issue #15 部署启动可靠性](designs/issue-15-deployment-reliability-design.md) | 已实现的 state backend、模型 reconciliation、可配置 WebChat port、自包含 readiness 与有限 systemd 启动契约 |
| [Issue #16 工具策略审批](designs/issue-16-external-media-approval-design.md) | 已实现的 ToolDefinition/Policy 边界，治理 external-MCP-AI workspace access，且不把 local model 当作 external principal |
| [Issue #18 文档操作契约](designs/issue-18-document-operation-contract-design.md) | 已实现的 canonical format-operation catalog、统一 source-hash contract 与 runtime-only provenance 边界 |
| [Issue #20 巨型文件拆分](designs/issue-20-god-file-split-design.md) | 已实现的行为不变 panel、CSS、i18n、ToolHub 测试与内嵌 PPTX package 拆分 |
| [模型基线](../benchmarks/model_baseline.md) | 模型端点实测证据和运行边界 |
| [聊天模型对比（2026-08-25）](../benchmarks/model_comparison_2026-08-25.md) | 四个本地聊天模型的生产形状 Fast/Deep 质量、延迟、常驻与 promotion 证据 |
| [工程基线](engineering-baseline.md) | 不可违反的实现规则 |
| [重构手册](refactor-playbook.md) | 周期性架构检查流程 |
| [整体架构重构方案](architecture-refactor-plan.md) | 拟议的全项目方案，来自 2026-12-09 审查：错误、冗余、传输只走 link 层、存储只留 Postgres、实施阶段 |
| [Store](store.md) | 类型化 repository、风险分级可靠性、三 backend、内嵌 PostgreSQL migration、Runtime 监管、source layout 与验证；已完成的 S0-S5 迁移的长期规则并入本文，阶段计划保留在 Git 历史中 |
| [ASR runtime CI](designs/asr-runtime-ci-design.md) | 独立轻量 fake-model ASR 依赖、协议测试、cleanup 和 CI 契约 |
| [上下文组装方案](designs/context-assembly-plan.md) | 拟议的阶段 0–1 prompt 组装与工具结果拼装优化 |
| [金融行情数据设计](finance-market-data-design.md) | 浏览器登录态复用、天天基金／东方财富／同花顺采集、OHLCV／净值统一格式、确定性指标与验收计划；待实施 |
| [Info 上游聚合结果消费](designs/info-aggregate-result-consumption-design.md) | 已实现的 Info `answer_context` 类型化、无二次聚合消费方案，覆盖 citation、limitation 与 Info 最终浏览器顺序契约 |
| [PPTX 最终渲染视觉质量门禁](pptx-final-render-visual-qa-design.md) | 已实施 Phase 1 shadow：固定 LibreOffice/pypdfium2/配置 Fast 审查变更页；自动修复与密封发布仍受门禁控制 |
| [DOCX 编辑](docx-editing-optimization.md) | 当前 DOCX 样式验证、证据绑定、run 保真、coverage、目标感知 decision 投影与评测契约 |
| [观测压缩重构](designs/observation-compression-redesign.md) | 已实施的统一工具结果信封、运行时证据供给与无损压缩 |
| [暂缓能力](deferred-email-calendar-knowledge.md) | 已退役的通用邮箱原型、暂缓的邮箱扩展、日历和 workspace knowledge，以及重新引入门槛 |

仓库协作流程见[贡献指南](../CONTRIBUTING.md)、[安全策略](../SECURITY.md)、
[支持说明](../SUPPORT.md)和[变更记录](../CHANGELOG.md)。

## 文档规则

- `architecture.md` 负责跨组件边界。专项手册可以解释实现，但不能重新定义这些边界。
- `workflow-capabilities.md` 只列出已注册且可执行的 Workflow Profile。仅注册
  ToolHub tool 不等于用户能力已经可用。
- `deployment.md` 负责命令和环境配置。专项手册通过链接引用，不重复整套部署步骤。
- 当前行为用现在时描述。计划完成或被替代后，先把长期有效决策合并进当前手册，再删除计划文档。
- 每份英文 Markdown 都在 `zh-cn/` 下有简体中文镜像，且双方互链。
- 代码、schema、生成的 API 类型和测试仍是可执行事实来源。公共契约变化时必须同步修改文档。

- [App-CLI 实现与验收](archive/app-cli-implementation-validation.md)
