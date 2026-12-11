# 架构重构报告 — 2026-12-10

语言：[English](../../../docs/reports/architecture-refactor-report-20261210.md) | 简体中文

[架构重构方案](../architecture-refactor-plan.md)已在代码中实施到 `1de1d318`，下文的后续轮次完成了 L1/L2 的最后一个文件；剩下需要真机、LocalMind 或部署的验证项。work2 运行的是更早的 `0deb31a0`；其后的提交均未推送或部署。gateway 与 `services/link` 测试、WebChat 与桌面测试、契约和构建检查均通过。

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

## 后续轮次：F1、G1–G6、F6、F9（2026-12-10）

[重构后续计划](../refactor-followup-plan.md)中的代码项，位于 `347a8670` 之后的本地 `main`（提交 `43ac6452` 至 `ef8fb238`），未推送、未部署。`go build ./...`、`go vet ./...` 以及 gateway 和 `services/link` 全量测试通过。

| 提交 | 项 | 内容 |
|---|---|---|
| `43ac6452` | F1 | 浏览器登录交接的黄金记录：审计事件、block 与 run 的写入和结果，覆盖完整交接、各种回复、目标不符、拒绝、连续性丢失，以及从全部五个转换状态重启 |
| `7292597f` | G1–G6 | 棘轮测试（`internal/ratchet`），数字记录在 `testdata/ratchets.json` |
| `de13ef78`、`b58aee39`、`c0a88390`、`ab835a83` | F6 | 分四步拆分 `browser_login_block.go`；现为 `internal/agent/login_handoff.go` |
| `27fe6cda` | F9 P2 | 删除核心中所有 `workflowprofile` 别名 |
| `89383cbf` | F9 P4 | 浏览器快照载荷读取函数从 `workflowprofile` 移到 `agent/browser` |
| `c175bcf6` | F9 P1 | 两个只有浏览器使用的辅助函数从 `workflowprofile` 移到 `agent/browser` |
| `ef8fb238` | F9 P5 | `toolhub/medicine_repository.go` 并入 hub 的领域装配 |

### 行数去向

按棘轮的口径统计非测试 Go 行数，`347a8670` → `ef8fb238`：

| 位置 | 之前 | 之后 | 变化 |
|---|---|---|---|
| `agent` 顶层 | 27,733 | 26,218 | −1,515 |
| `agent/browser` | 3,269 | 4,651 | +1,382 |
| `agent/workflowprofile` | 2,404 | 2,282 | −122 |
| 其他 `agent` 子包 | 15,169 | 15,169 | 0 |
| `agent` 整树 | 48,575 | 48,320 | −255 |
| `toolhub` 顶层 | 4,085 | 4,071 | −14 |
| `toolhub` 整树 | 21,526 | 21,512 | −14 |

核心减少 1,515 行，其中 1,382 行进入 `agent/browser`，共享层缩小，整树少了 255 行。这 255 行是删除的代码（重复的解码器、一个无用的工具包装、无用函数、123 个别名声明）扣除新增粘合代码（一个 8 方法接口、三个组合钩子）后的净值。

### 棘轮

| 棘轮 | 之前 | 之后 |
|---|---|---|
| G1 `lines.agent` | 48,575 | 48,320 |
| G1 `lines.agent/.` | 27,733 | 26,218 |
| G1 `lines.agent/browser` | 3,269 | 4,651（在 `b58aee39`、`c0a88390`、`89383cbf`、`c175bcf6` 中因迁入代码手工上调） |
| G1 `lines.agent/workflowprofile` | 2,404 | 2,282（在 `c0a88390` 中因接口声明上调到 2,435，之后下降） |
| G1 `lines.agent/documents`、`goals`、`mail`、`mcd`、`medicine`、`schedule`、`weather` | 6,825、2,571、638、3,059、1,362、252、462 | 不变 |
| G1 `lines.toolhub` | 21,526 | 21,512 |
| G1 `lines.toolhub/.` | 4,085 | 4,071 |
| G1 `lines.toolhub/browser`、`core`、`documents`、`documents/pptxvisual`、`mcd`、`medicine`、`schedule`、`weather` | 2,849、311、9,711、1,796、336、245、680、1,513 | 不变 |
| G2 `workflowprofile.single_domain_symbols` | 97 | 89 |
| G3 `core.workflowprofile_aliases` | 128 | 0 |
| G4 `interface.largest_methods` | 16（`toolhub/documents.Host`） | 16 |
| G4 `interface.over_8_methods` | 12 | 12 |
| G4 `files.over_1000_lines` | 16 | 14 |
| G5 `domain_named_files.agent` | 9 | 7 |
| G5 `domain_named_files.toolhub` | 9 | 8 |
| G6 `shared_layer.domain_imports` | 1 | 0 |

计划第 5.3 节给出的 G2、G3、G4 是 103、58、13。棘轮测试在 `347a8670` 上实测为 97、128（98 个 `var`/`const` 别名和 30 个 `type` 别名）和 16；上表使用实测值。

### F6：登录交接

- 第 1 步把通用代码移给核心中的归属方并删除一个别名。第 2 步把登录相关知识（挑战判定、回复意图、页面选择、可见证据、给负责人的消息）和浏览器结果适配器移到 `agent/browser`；适配器经核心的 `registerOutcomeRefinement` 注册。第 3 步让 `workflowprofile.LoginHandoffProfile` 有 8 个方法（`LoginChallenge`、`LoginReply`、`LoginPagePlan`、`LoginPage`、`LoginTarget`、`LoginVisibleEvidence`、`LoginMessage`、`LoginHandoffReset`）；核心保留暂停与恢复的生命周期（block 版本、转换租约、run 认领、审计顺序），每个决定都问 Profile。第 4 步把文件改名为 `login_handoff.go`，把 320 行的恢复函数拆成四个；集成运行在整个恢复期间保持绑定，Workbench 续接守卫保留其 context。
- 验收（只算 F6 的提交）：整树从 48,575 到 48,550；顶层从 27,733 到 26,443（−1,290）；`agent/browser` 增加 1,234 行，对应离开顶层的 1,290 行；`workflowprofile` 增加 31 行，即接口声明；接口 8 个方法；两个登录交接文件中最长的函数 109 行；没有新增别名；`domain_imports_browser_test.go` 中的例外已删除；审计序列记录自 `43ac6452` 起未变。

### F9：堆积

- **P1。** `BrowserLoginResumeURLUsable` 和 `BrowserSessionGenerationString` 移到 `agent/browser`；P4 的快照读取函数也离开了计数。剩下的 89 个中，74 个由核心使用，下面逐个列出一个调用它的核心文件。其余 15 个保留，理由如下：
  - `BrowserSafeResultURL`、`BrowserSafeHandoffURL`、`BrowserSafePersistenceURL`、`NormalizeBrowserEvidenceURL`：同一个浏览器 URL 规范化函数的不同模式，核心调用其中的 `NormalizeBrowserURL`；移走这些包装函数需要导出规范化函数，不会消除任何依赖。
  - `IsBrowserInteractionR4`：是核心调用的 `BrowserFormActionWorkflow` 的实现。
  - `DocumentProvenanceCurrentResource`、`DocumentProvenanceDocumentRecord`、`DocumentProvenanceRecentTool`、`DocumentProvenanceRecentMessage`、`DocumentRangeResourceKind`、`DocumentSearchResourceKind`：所属词表的其他成员（`DocumentProvenanceExplicitCurrent`、`DocumentOutlineResourceKind`）由核心使用；同一词表不拆到不同包。
  - `DocumentRouteGrounding`、`DocumentSemanticNormalization`、`OrderedDocumentDecisionRule`：是核心调用的 `DocumentFormatPolicy` 的字段和返回类型。
  - `NewRegisteredDocumentFormatPolicyRegistry`：读取注册表的未导出字段；迁移需要新增访问方法，只会增加粘合代码，不会消除依赖。
- 由核心使用（领域：符号，一个调用它的核心文件）：
  - browser（21）：`BlockedAnswerTaskIncomplete`（grounding_files.go）、`BrowserActiveStage`（workflow_evidence_projection.go）、`BrowserFormActionWorkflow`（workflow_model_projection.go）、`BrowserStageAssessGoalPrefix`（workflow_evidence_projection.go）、`Capacity`（workflow_capacity.go）、`CleanUserFinalAnswer`（final_answer_stream.go）、`CloneFacts`（intent_grounding.go）、`CurrentBrowserSnapshot`（workflow_model_projection.go）、`CurrentBrowserSnapshotRefs`（workflow_model_projection.go）、`FirstPresent`（grounding_files.go）、`MaxStageCap`（workflow_gather.go）、`NormalizeBrowserURL`（intent_grounding.go）、`RouteRuntime`（hooks_route_resolution.go）、`RoutingFailureReason`（agent.go）、`ShouldPreferModelFinal`（grounding_files.go）、`ToolPlan`（workflow_runtime.go）、`UniqueNonEmpty`（grounding_files.go）、`WebsiteURLNeedsInput`（clarification_messages.go）、`WebsiteURLQuestionFact`（conversation_workflow.go）、`WebsiteURLSourceFact`（agent.go）、`WebsiteURLUnavailable`（clarification_messages.go）
  - documents（37）：`AnySliceFromAny`（tool_result_adapter.go）、`BoundedUTF8Prefix`（tool_result_adapter.go）、`CanonicalDocumentKey`（format_policy_dispatch.go）、`CompletedToolCallTime`（localmind_task_grounding.go）、`CoveragePartial`（workflow_evidence.go）、`DocumentContextReference`（clarification_choices.go）、`DocumentContextRequest`（hooks_document_context.go）、`DocumentContextResolution`（clarification_choices.go）、`DocumentFormatPolicy`（workflow_evidence.go）、`DocumentFormatPolicyRegistry`（domains_documents.go）、`DocumentModelLane`（workflow_runtime.go）、`DocumentOperationPolicy`（format_policy_dispatch.go）、`DocumentOutlineResourceKind`（workflow_outcome.go）、`DocumentPolicyHost`（stage_runtime_document_policy.go）、`DocumentProvenanceExplicitCurrent`（mcp_workspace_approval.go）、`DocumentReadCoverage`（format_policy_dispatch.go）、`DocumentRecordHost`（hooks_document_context.go）、`EvidenceProjectionConsumer`（workflow_decision.go）、`EvidenceProjectionInput`（hooks_scoped_read.go）、`EvidenceSliceMode`（tool_result_adapter.go）、`FileReadComplete`（tool_result_adapter.go）、`FinalEvidenceHost`（hooks_scoped_read.go）、`FinalEvidenceInputs`（hooks_scoped_read.go）、`FinalEvidenceProjection`（hooks_scoped_read.go）、`FirstNonNil`（tool_result_adapter.go）、`FormatProvisionedEvidenceSection`（workflow_evidence.go）、`GroundedTargetFactKey`（intent_grounding.go）、`MatchesAnyRequirement`（intent_grounding.go）、`NormalizedDecisionCandidate`（workflow_decision.go）、`PackWholeEvidenceLines`（tool_result_adapter.go）、`PendingApprovalAnswer`（grounding_shell.go）、`QuoteInline`（grounding_shell.go）、`RoutingRuleResolution`（intent_direct_decision.go）、`StringListValue`（tool_result_adapter.go）、`ToolDefinitionRequiredArgs`（workflow_model_projection.go）、`ToolEvidence`（context_snapshot.go）、`UsefulStructuredValue`（context_snapshot.go）
  - goals（4）：`ExecutionModelLane`（conversation_workflow.go）、`ReplyFinish`（reply_runtime.go）、`ReplyRuntime`（reply_runtime.go）、`SemanticRoutingContent`（agent.go）
  - mail（2）：`AdmissionHost`（admission_host.go）、`PageCursorRefKind`（workflow_iteration.go）
  - mcd（1）：`StageTools`（stage_runtime.go）
  - medicine（6）：`ClientTimezone`（workflow_step_loop.go）、`CompactToolArgsFingerprint`（approval.go）、`CurrentDateForTimezone`（intent_grounding.go）、`FailureFinalizationFailed`（clarification_messages.go）、`FailureToolOutsideActiveScope`（clarification_messages.go）、`RoutingRuleBoundary`（intent_direct_decision.go）
  - schedule（1）：`ScheduleAction`（agent.go）
  - weather（2）：`ContainsEnglishSemanticTerm`（intent_router.go）、`GroundedTarget`（domains_browser.go）
- **P2。** F6 之后剩 123 个别名，已全部删除。调用方（包括测试）改用真实名字；gateway 用 `workflowprofile.ScheduleAction` 代替 `agent.ScheduleAction`。领域包里仍有各自的本地别名（例如 `agent/browser/helpers.go`），G3 不统计它们。
- **P3。** 已审查，未改代码。`DocumentPolicyHost`（8 个方法）是 `DocumentFormatPolicy.DecisionEvidence` 的参数类型，`DocumentRecordHost` 是核心 `documentContext` 扩展点的参数类型；核心在这些位置不能引用领域类型，所以两者以所服务的领域命名，留在 `workflowprofile`。`hooks_document_context.go`、`hooks_document_evidence.go` 和 `stage_runtime_document_policy.go` 是这些扩展点在核心一侧的部分，以及 Runtime 对两个 host 的实现。
- **P4。** `workflowprofile/browser_payload.go` 已删除。其读取函数在 `agent/browser/snapshot_payload.go`；核心的工具结果证据经 `domains_browser.go` 设置的钩子访问 `BrowserSnapshotPayload` 和 `BrowserInteractionSnapshotProjection`。
- **P5。** `medicine_repository.go` 装的是一个通用的 `core.Host` 辅助函数，已并入 `domains.go`。其余八个保留，理由：`mcd_purchase.go`、`reminders.go` 和 `documents_api.go` 是实现领域 `Host` 接口或 hub 公开入口的 `*ToolHub` 方法，Go 的方法必须与类型在同一个包；`managed_browser.go` 是 hub 按执行划分的窗口注册表，由 `execution_scope.go` 创建并挂在 `ToolHub` 结构上；四个 `email_*.go` 是邮件工具，经 hub 自己的注册辅助函数（`workflowRegistration`、`argsSessionContext`）而不是 `core.Tool` 注册。迁移它们需要一个带自己 `Host`（覆盖三个邮件提供方接口）的 `toolhub/mail` 领域，这是一次独立的迁移，不在本轮。
- **P6。** 未做。`agent/browser/workflow_r2.go`（1,065 行）只为删除无用代码而改动。

### 行为

本轮不打算改变行为，登录交接的审计序列记录证实了这一点。有一处差异不可见：block 的 `ResumeTool` 现在总是 `browser.snapshot`；之前当暂停的 run 或其 Workflow 已不存在时会回退为 `browser.read`。该字段只被存储和审计，恢复步骤不读它。

## 遗留

- **后续轮次的遗留。** 核心仍持有浏览器工具结果的证据级联（`browser_format.go` 以及 `tool_result_adapter.go` 中的浏览器分支），经三个组合钩子访问 `agent/browser`；可以用一个有序的证据扩展点替代。`toolhub` 的邮件工具（P5）、领域包中超过 1000 行的文件（P6）、`workflowprofile` 中由核心使用且另有一个领域使用的 74 个符号，以及领域包的本地别名仍未处理。
- **范围外的 profile**（AI 对话、LocalMind、编码代理、会话回答、联网搜索）仍在 `agent` 顶层。
- **真机验证**（L6、L7、L8）：work2 上 LocalMind 经链路层的访问、手表和各客户端的 LAN 路径、对包含本轮改动的部署版本重跑手工清单。
- **被动通知收件箱**自 Bridge 删除后没有写入方；恢复需要为 `service` 类新增链路操作并改 LocalMind，否则下线收件箱。需要负责人决定。
- **GitHub 缓存清除**（方案第 8 节第 7 步）需要向 GitHub 支持提出申请。
- **前端类型**仍为手写；对账测试覆盖其中 27 个。
