# SparkClaw 文档索引

> 语言： [English](../../docs/index.md) | 简体中文

`docs/` 只放描述当前运行中系统的参考文档。较早的材料放在三个目录中：

- [已实施设计](designs/index.md) — 实现已落地的设计记录，保留当时的理由与验收。
- [归档](archive/index.md) — 已退役组件的文档：工作台传输、旧 ISCP Bridge 栈、本地 ISCP 配对、节点签发器、App-CLI 和 JingSi 局域网展示入口。
- [报告](reports/index.md) — 带日期的评测、验收、验证和交接记录，以及配套的 `evaluation/`、`evidence/` 数据。

## 从这里开始

| 文档 | 用途 | 权威范围 |
|---|---|---|
| [README](../README.md) | 项目概览、快速启动和当前状态 | 项目入口 |
| [架构](architecture.md) | 当前实现和 runtime 拓扑 | 实现事实来源 |
| [三端连接层设计](client-link-layer-design.md) | 桌面、手机和手表经局域网或 ISCP Relay 连到 Gateway；会话由后端保存 | 设备传输 |
| [连接契约](link-contract.md) | `sparkclaw.link.v1` 的帧、操作和一致性向量 | 线上契约 |
| [自建官网设计](self-hosted-console-design.md) | 域、设备绑定、访问凭据和 Grant | 设备入网 |
| [部署](deployment.md) | 本地、Compose、DGX Spark、状态、备份和排障 | 运维手册 |
| [开发](development.md) | 仓库结构、实现规则、验证和扩展流程 | 贡献者手册 |
| [Workflow 能力矩阵](workflow-capabilities.md) | 当前 Workflow runtime 确切可执行的能力 | 用户可见能力清单 |

## 运行时手册

| 文档 | 范围 |
|---|---|
| [Workflow 执行](workflow-execution.md) | Workflow 原生执行流水线、步骤循环及其协议、预算、恢复语义和扩展点 |
| [Workflow 证据所有权与复用](workflow-evidence-ownership.md) | Runtime/模型职责、单次采集多消费者复用、类型化 locator 绑定和 Profile 迁移门槛 |
| [意图路由](intent-routing.md) | 语义图、一次 Fast 直接意图决策、grounding 和单叶子分发 |
| [取证回路设计](evidence-gathering-loop-design.md) | B1 与 G0–G4 已于 2026-12-09 实现：所有信息获取节点统一为一条链路，Runtime 下限之上由模型判断充足性，run 级账本拦截重复调用，收尾说明缺口 |
| [Qwen4 模型项目调整](qwen4-model-adjustment.md) | Qwen4（thinking off）作为生产模型：实测结果、上下文预算、可重复执行的 workflow 节点和模型直接意图决策 |
| [大文档上下文](large-document-context-design.md) | 按上下文推导预算、结构优先检索、分析阶段 OCR、Office 索引和章节总结 |
| [文档 Workflow](document-workflows.md) | 结构化读取、受限编辑、enrichment、保真校验和格式覆盖 |
| [DOCX 编辑](docx-editing-optimization.md) | 当前 DOCX 样式验证、证据绑定、run 保真、coverage 与评测契约 |
| [PPTX 最终渲染视觉质量门禁](pptx-final-render-visual-qa-design.md) | Phase 1 shadow 审查变更后的渲染页；自动修复与密封发布仍受门禁控制 |
| [消息与定时任务](messaging-and-scheduling.md) | 消息进入、Endpoint/Schedule Registry、Delivery Gateway、Web 直接发送和 Timer 执行 |
| [草稿](workbench-drafts.md)、[主机计划](workbench-host-scheduler.md)、[桌面计划](desktop-scheduling.md) | 草稿持久化与计划到期行为 |
| [Store](store.md) | 类型化 repository、风险分级可靠性、backend、内嵌 PostgreSQL migration、Runtime 监管与验证 |
| [X 推文媒体](xfeed-media-design.md) | 手机 X 推荐页的图片和视频：由 Gateway 按需拉取、有上限地缓存，在应用内查看 |
| [回复 X 推文](xfeed-reply-design.md) | 在资讯里回复推文或它的评论，由宿主浏览器里 X 自己的回复框发出 |
| [NAS 文件盘（WebDAV）](nas-drive-design.md) | 通过 WebDAV 按文件名读取飞牛 NAS 上的文件，并把修改结果另存回 NAS |
| [WebChat](webchat.md) | 主机 WebChat 职责、API 权威、刷新模型和前端验证 |
| [浏览器 Runtime](browser-runtime.md) | 持久 Chromium、Browser Bridge、Owner-scoped Controller、Task-tab 所有权、登录 Handoff、部署与安全约束 |
| [受管浏览器组件](browser-components.md) | Browser Bridge 与运行邮件、AI 对话用户脚本的 Automation Script 扩展 |
| [AI 对话时间线批量导出](ai-conversation-batch-export.md) | RevivalStack 派生版本（现位于 automation-script）、原生 Bridge CLI、校验后的文件进度与覆盖限制 |
| [App-CLI 退役：邮件改走 Automation Script MCP](app-cli-retirement-automation-script-migration.md) | 当前邮件运行时：Automation Script 扩展中的用户脚本经 MCP 调用，发信台账在 Gateway |
| [邮件用户脚本处理器契约](mail-userscripts-contract.md) | MCP runner 调用的邮件用户脚本处理器契约 |
| [外部集成](integrations.md) | LocalMind task MCP、Telegram、微信、语音转写和 Infinimesh Info |
| [LocalMind Workflow](localmind-task-workflow-design.md) | 显式文字委派、read/write Approval 拆分、有界状态查询、上下文 query 和 cancel |
| [JingSi Runtime v1 提供方](jingsi-runtime-v1.md) | 认证 submit/lookup/status/cancel/events 接口、request-key 对账、scope 投影和恢复 |
| [EzMcDonalds 实现检查点](ezmcd-adapter-implementation.md) | 拆分接入的实现状态、helper 构建和发布开关 |

## 运维与治理

| 文档 | 范围 |
|---|---|
| [模型加载](model-loading.md) | 单机和多机模型加载策略及验证状态 |
| [模型基线](../benchmarks/model_baseline.md) | 实测模型 endpoint 证据和运行限制 |
| [聊天模型对比（2026-08-25）](../benchmarks/model_comparison_2026-08-25.md) | 四个本地聊天模型的 Fast/Deep 质量、延迟、驻留和晋级证据 |
| [工程基线](engineering-baseline.md) | 不可违反的实现规则 |
| [重构手册](refactor-playbook.md) | 周期性架构检查流程 |
| [整体架构重构方案](architecture-refactor-plan.md) | 来自 2026-12-09 审查的全项目方案：错误、冗余、传输只走 link 层、存储只留 Postgres、实施阶段 |
| [重构后续工作计划](refactor-followup-plan.md) | 重构方案之后剩下的工作和执行顺序：验证、部署，以及迁移 `browser_login_block.go` |
| [暂缓能力](deferred-email-calendar-knowledge.md) | 已退役的通用邮箱原型、暂缓的邮箱扩展、日历和 workspace knowledge，以及重新引入门槛 |
| [金融行情数据设计](finance-market-data-design.md) | 方案，未实现：复用浏览器登录态采集行情、统一格式和计算指标 |

## 过渡记录

以下记录描述已退役或正在退役的组件。源码仍按路径引用它们，所以暂留在
`docs/`；代码不再引用后移入[归档](archive/index.md)。

| 文档 | 范围 |
|---|---|
| [Workbench 退役迁移](workbench-retirement-migration.md) | 旧工作台传输层的移除（M0–M5）及其验证 |

仓库协作流程见[贡献指南](../CONTRIBUTING.md)、[安全策略](../SECURITY.md)、
[支持说明](../SUPPORT.md)和[变更记录](../CHANGELOG.md)。

## 文档规则

- `architecture.md` 负责跨组件边界。专项手册可以解释实现，但不能重新定义这些边界。
- `workflow-capabilities.md` 只列出已注册且可执行的 Workflow Profile。仅注册
  ToolHub tool 不等于用户能力已经可用。
- `deployment.md` 负责命令和环境配置。专项手册通过链接引用，不重复整套部署步骤。
- 当前行为用现在时描述。计划完成或被替代后，先把长期有效决策合并进当前手册，再删除计划文档。
- `docs/` 只保留当前参考文档。实现已落地的设计移到 `designs/`，已退役组件的材料移到 `archive/`，带日期的报告移到 `reports/`。
- 每份英文 Markdown 都在 `zh-cn/` 下有简体中文镜像，且双方互链。
- 代码、schema、生成的 API 类型和测试仍是可执行事实来源。公共契约变化时必须同步修改文档。
