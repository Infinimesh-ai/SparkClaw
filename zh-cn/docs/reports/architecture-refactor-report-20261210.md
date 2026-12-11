# 架构重构报告 — 2026-12-10

语言：[English](../../../docs/reports/architecture-refactor-report-20261210.md) | 简体中文

[架构重构方案](../architecture-refactor-plan.md)已在代码中实施到 `1de1d318`，只剩 L1/L2 的一个文件，以及需要真机、LocalMind 或部署的验证项。work2 运行的是更早的 `0deb31a0`；其后的提交均未推送或部署。gateway 与 `services/link` 测试、WebChat 与桌面测试、契约和构建检查均通过。

## 已完成

方案的第 0 到 5 阶段写于 2026-12-09/10（见方案第 11 节）。本轮关闭了第 11 节留下的遗留项：

- **`agent` 的领域包（L1、L2）。** 领域子包经 `workflowprofile` 接口（如 `ApprovalComposerProfile`、`ApprovedFinalAnswerProfile`、`LoginHandoffProfile`、`DocumentPolicyHost`）和 `internal/agent/hooks_*.go` 中的核心扩展点（分阶段有序的 grounded summary、意图目标、结果细化、审批文案、文档上下文、范围读取、路由准入）接入核心。只有组合文件 `internal/agent/domains*.go` import 领域子包，由三个 `domain_imports_*_test.go` 守护。文档、浏览器、天气和目标代码已移入各自子包；邮件和日程新建 `agent/mail` 和 `agent/schedule`。
- **`toolhub`（L3、L5）。** `core.Host` 不再含领域类型；麦当劳、药箱、浏览器和天气各自声明 `Host`。日程工具移到 `toolhub/schedule`；`core.Registration` 新增 `Resource`，表达执行作用域所需资源。
- **工具名（L4）。** `toolhub`/`toolspec` 之外的生产代码不再有工具名字面量，由 `toolspec/literals_test.go` 保持。
- **第 4.2 节小项。** 类型化 OCR 结果；无副作用的 `/readyz`；限频的 `TouchClient`；`app` 恢复纯类型叶子包；WebChat 与 Gateway 契约对账测试；桌面记录被忽略错误的诊断日志。
- **文档。** `CHANGELOG.md` 列出整次重构的删除项和行为变化；手册速查描述当前结构。

## 行为变化

整次重构的变化见 `CHANGELOG.md`。本轮新增：

- 运行目录缺失时 `GET /readyz` 返回 503，不再创建目录；目录由启动时创建。
- Bearer 认证每分钟最多记录一次客户端最后在线时间。
- 桌面写入 `<userData>/logs/desktop-diagnostics.log`（范围、错误名和代码、截断的消息；每个范围每 5 秒最多一行；1 MiB 轮转）。
- WebChat 类型 `ModelCall` 不再声明 Gateway 从未发送的 `fallback`。

`agent` 和 `toolhub` 的迁移意在不改变行为；有序检查保持原顺序，每个提交都通过了 agent、gateway 和 cmd 测试。

## 遗留

- **`browser_login_block.go`**（1562 行）仍 import `agent/browser`。它直接驱动运行生命周期（约 25 个 Runtime 方法），需要先有生命周期 Host 接口、让 `Result` 和流处理器进入 `workflowprofile`、并先移出浏览器结果适配器。为避免行为风险本轮没做。
- **范围外的 profile**（AI 对话、LocalMind、编码代理、会话回答、联网搜索）仍在 `agent` 顶层。
- **真机验证**（L6、L7、L8）：work2 上 LocalMind 经链路层的访问、手表和各客户端的 LAN 路径、对包含本轮改动的部署版本重跑手工清单。
- **被动通知收件箱**自 Bridge 删除后没有写入方；恢复需要为 `service` 类新增链路操作并改 LocalMind，否则下线收件箱。需要负责人决定。
- **GitHub 缓存清除**（方案第 8 节第 7 步）需要向 GitHub 支持提出申请。
- **前端类型**仍为手写；对账测试覆盖其中 27 个。
