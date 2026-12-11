# 重构后续工作计划

> 语言：简体中文 | [English](../../docs/refactor-followup-plan.md)

日期：2026-12-10。状态：计划，未开始。基于本地 `main` 的 `347a8670`。

本文列出[整体架构重构方案](architecture-refactor-plan.md)之后还剩下的工作，以及执行顺序。依据见该方案第 11 节和[重构报告](reports/architecture-refactor-report-20261210.md)。执行流程遵循[重构手册](refactor-playbook.md)。

## 1. 当前状态

- 本地 `main` 为 `347a8670`，比远端多 44 个提交。`0097d092` 之后的内容都没有推送和部署；work2 运行的是 `0deb31a0`。
- 在 `347a8670` 上，网关（96 个包）和 `services/link` 的 `go build ./...`、`go vet ./...` 与全量测试通过。
- 方案的结构类遗留项 L1 到 L5 已关闭，只剩一个文件：`internal/agent/browser_login_block.go`。
- 验证类遗留项 L6、L7、L8 仍未完成。这 44 个提交都没有在真机或 work2 上运行过。

## 2. 工作项

| 编号 | 事项 | 需要 | 完成标准 |
|---|---|---|---|
| F1 | 在当前代码上为浏览器登录交接建立基线 | 装有 SparkX 的 Mac，一个需要登录的网站 | 真机上完整跑通一次交接；有一个测试记录了交接过程的审计事件序列（4.3 节） |
| F2 | 推送并部署这 44 个提交 | 项目所有者对推送和 work2 部署的授权 | work2 和 Mac 运行 `347a8670` 或更新的构建；回滚资产有记录 |
| F3 | L7：手表和局域网路径 | 手表、手机、Mac 与 work2 在同一网络 | 电脑、手机、手表在 Relay 和局域网上各有一次有记录的收发 |
| F4 | L8：重跑 2026-12-09 的手工验证清单 | F2 部署的构建 | 清单每一项都已重跑或关闭，并记录结果 |
| F5 | L6：LocalMind 经 link 层的 MCP 接入。**项目所有者 2026-12-10 决定暂缓，不在本计划的顺序之内。** | 控制台支持 `service` 类型；LocalMind 所在机器能运行 `link-helper` | 在 work2 上分别经 Relay 和局域网完成：`tools/list`、一次普通调用、一次需要审批的调用、撤销后被拒绝 |
| F6 | 把 `browser_login_block.go` 迁入 `agent/browser` | F1；最好先完成 F2 到 F4 | 见第 4 节 |
| F7 | 决定被动通知收件箱的去留 | 项目所有者的决定 | 新增一个 `service` 类的 link 操作来写入，或者下线收件箱 |
| F8 | 请 GitHub 清除不可达对象和缓存视图 | 向 GitHub 支持提交请求 | GitHub 确认 |
| F9 | 清理搬迁留下的堆积 | — | 见第 6 节 |
| F10 | 让搬迁不在别处堆积代码的规则和棘轮 | — | 见第 5 节 |

## 3. 顺序

1. **先做 F1。** 登录交接从未在真机上跑通过：2026-12-09 清单的第 20 项没有走到交接入口。没有基线，F6 就没有对照。
2. **F2，然后 F3 和 F4。** 先验证这 44 个提交，再在上面继续做结构改动。F3 和 F4 针对 F2 部署的构建。
3. **F10 的棘轮**（G1 到 G6）：先加上，再继续搬代码。
4. **F6**，按第 4 节的四步进行。每一步一个提交，可以单独部署。
5. **部署 F6，并在真机上重复 F1 的交接。**
6. **F9**：清理已有的堆积。5.3 节的各棘轮数字低于这一轮开始时，并且 `agent` 整棵树没有变大，这一轮才算完成。
7. **F7 和 F8** 没有顺序约束。**F5 暂缓**，等项目所有者重新开启。

需要项目所有者参与的步骤：F2 的推送和部署、F7 的决定、F8 的请求。

## 4. 迁移 `browser_login_block.go`（F6）

### 4.1 文件里有什么

文件共 1562 行，分四部分：

| 部分 | 约行数 | 内容 | 风险 |
|---|---|---|---|
| 放错文件的核心代码 | 20 | `blockPersistedWorkflowResume`（被另外三个核心文件调用）、`clonePlanArgs`、`firstURL` | 低 |
| 纯函数 | 530 | 字段归一化、登录观察文本、面向用户的提示语、回复意图、标签页目标、交接后的重置 | 低 |
| 记录交接 | 140 | `recordBrowserLoginBlockFromToolCall`，阶段循环里有两处调用 | 中 |
| 恢复状态机 | 870 | `resumeBrowserLoginBlock`（单个函数 430 行）和 15 个 Runtime 方法 | 高 |

状态机直接使用这些 Runtime 内部能力：`finishRun`、`saveRun`、`runToolPlan`、`resultForExistingRun`、`resumeMatchedWorkflow`、`blockWorkflowSetup`、`workflowResultForRun`、`bindIntegrationRun`、`completeRetiredLegacyRun`、审计写入、运行时实例 ID 和 Workbench 续跑守卫。它对 `agent/browser` 只有 14 个符号的引用。

### 4.2 设计：按职责拆分，不搬运堆积

本计划的前一稿是把整个状态机搬进 `agent/browser`，放在一个约十个方法的新接口 `HandoffHost` 后面。按第 5 节的规则，这个做法被否决：870 行驱动运行生命周期的代码会落在浏览器包里，再通过一个宽接口反过来调用核心。代码换了地址，依赖一条没少。

这个文件混了两种职责，各归其主：

| 职责 | 归属 | 内容 |
|---|---|---|
| 为等待用户而暂停和恢复一次运行 | 核心 | 认领转移、租约、带版本号更新阻塞记录、结束运行、继续 Workflow、Workbench 守卫 |
| 浏览器登录是什么样子 | `agent/browser` | 从工具结果识别登录、面向用户的提示语、理解用户的回复、判断页面是否对得上目标、重置到哪个阶段、哪些转移保留 |

核心保留生命周期，通过已有的 `LoginHandoffProfile` 向 Profile 询问决定。不新增 Host 接口。

| 步骤 | 改动 | 类型 | 验收 |
|---|---|---|---|
| 1 | 把放错文件的核心代码移走：`blockPersistedWorkflowResume` 移到 `workflow_dispatcher.go`；`clonePlanArgs`、`firstURL` 和两个 `toolResult…FromSummary` 辅助函数移到各自所属的核心文件 | 包内搬迁 | 构建和 `agent` 测试通过 |
| 2 | 把浏览器知识搬到 `agent/browser`：纯函数（约 530 行）、`browser_auth_assessment.go`、`browser_format.go` 和 `adaptBrowserSnapshotOutcome`，连同单元测试。它们需要的辅助函数，只有在今天已有第二个领域使用时才进 `workflowprofile`；否则随它们一起搬，或者留在核心并作为参数传入 | 跨包搬迁 | 同上；`workflowprofile` 不新增只有一个领域使用的符号 |
| 3 | `LoginHandoffProfile` 返回核心需要的决定：根据工具调用记录交接、提示语、回复意图、某个版本能否恢复、重置阶段和保留的转移、页面是否对得上目标。核心用这些调用取代对 `agent/browser` 那 14 个符号的引用 | 接口改动 | 接口不超过 8 个方法；4.3 节的审计序列不变 |
| 4 | 文件改为 `login_handoff.go`：不引用 `agent/browser`，不出现浏览器工具名。把 430 行的 `resumeBrowserLoginBlock` 按交接状态拆成每个状态一个函数。删除 `domain_imports_browser_test.go` 里的例外 | 包内拆分 | 没有超过 120 行的函数；守卫在没有例外的情况下通过；审计序列不变 |

F6 的整体验收，按非测试 Go 代码行数对照 `347a8670` 衡量：

- `agent` 整棵树不增长。
- `agent` 顶层至少减少 600 行。
- `agent/browser` 的增长不超过第 2 步搬入的量。
- `workflowprofile` 的增长不超过第 3 步的接口声明。
- 不新增 Host 接口，不新增 `var x = workflowprofile.X` 形式的别名。

### 4.3 验证

- **审计序列测试（属于 F1）。** 第 3 步之前，增加一个测试：用内存存储经 Runtime 跑完一次交接，包括检测到登录、可见交接、用户回复、隐藏验证、Workflow 继续并完成。测试记录每个审计事件的类型和字段，以及每次更新后登录阻塞记录的状态。第 3、4 步之后这份记录必须完全一致。
- **恢复场景。** 状态机要能从 `reopening_visible`、`validating_visible`、`transferring`、`validating_hidden`、`resuming_workflow` 各状态下的重启中恢复。现有测试是否覆盖了这五种状态还没有核对；第 3 步之前核对，补上缺的。
- **每个提交：** `go build ./...`、`go vet ./...` 和 `agent` 测试。**第 4 步之后：** 网关全量测试。
- **部署后的真机验证：** 重复 F1 的交接，再各做一次取消和一次“页面不对”的回复。

### 4.4 风险

- **崩溃恢复。** 状态机依赖带版本号的更新（20 处 `UpdateBrowserLoginBlock` 调用）、两分钟的转移租约和按运行时实例 ID 的认领。第 3、4 步不能改变存储写入的顺序。
- **上下文作用范围。** `bindIntegrationRun` 由一个覆盖整个恢复过程的 `defer` 释放；Workbench 守卫会替换上下文。第 4 步拆分函数时必须保持这两个范围。

## 5. 搬迁不等于解耦（F10）

项目所有者的要求（2026-12-10）：重构不能把之前改过的东西换一个地方继续堆。依赖换了地址，它还在。

### 5.1 上一轮实际发生了什么

按非测试 Go 代码行数，从第一轮（`0097d092`）到现在（`347a8670`）：

| 位置 | 之前 | 现在 | 变化 |
|---|---|---|---|
| `agent` 顶层 | 3.15 万 | 2.77 万 | −3.8 千 |
| `agent/documents` | 4.6 千 | 6.8 千 | +2.2 千 |
| `agent/workflowprofile` | 1.1 千 | 2.4 千 | +1.3 千 |
| `agent/browser` | 2.3 千 | 3.3 千 | +1.0 千 |
| `agent` 整棵树 | 4.66 万 | 4.86 万 | +2.0 千 |

核心少了 3.8 千行，整棵树多了 2.0 千行。差额是胶水：接口、扩展点和别名。

形成了三处堆积：

- **`workflowprofile` 大部分是单个领域的代码。** `agent` 树引用了它的 187 个符号，其中 36 个被两个或更多领域使用，103 个只被一个领域使用（文档 49、浏览器 35、药箱 8），48 个只被核心使用。共享层本该是那 36 个。
- **核心里留着 58 个别名**，形式是 `var x = workflowprofile.X`。代码搬走了，旧名字留下了，调用方其实没有改。
- **15 个 `hooks_*.go` 文件**（675 行）是核心的扩展点。有些是通用的；有些带着领域名（`hooks_document_context.go`、`hooks_document_evidence.go`），只为一个领域服务。

如果是“核心调用、单个领域实现”的契约，只被一个领域使用是正当的。这个数字是需要复核的信号，不是结论；复核在第 6 节。

### 5.2 搬迁规则

| 编号 | 规则 |
|---|---|
| M1 | 代码去它唯一的使用者那里。一个符号只有在今天已有两个领域使用，或者由核心调用、领域实现时，才进入共享层。“以后可能共用”不是理由。 |
| M2 | 每次搬迁要说清楚什么变简单了：去掉了一个导入、收窄了一个接口、删掉了若干行。只改了路径的搬迁不算完成。 |
| M3 | 总量不增长。胶水也算。一轮结束时，整棵树不比开始时大。 |
| M4 | 不留别名。调用方在搬代码的同一个提交里改用新名字。 |
| M5 | 宽的 Host 接口说明搬走的代码仍在驱动原来的主人。这时应当拆分职责：机制留给原主人，由它向领域询问决定。超过 8 个方法的接口要写明理由。 |
| M6 | 超过 800 行的文件不整体搬迁。先按职责拆开，各部分去各自的归属。 |
| M7 | 核心里以领域命名的文件或类型，就是下一处堆积的起点。它要么是通用的，那就改名；要么是领域代码，那就搬走。 |

### 5.3 守卫

> 已按负责人的决定于 2026-12-11 移除：棘轮测试（`internal/ratchet`，G1 到 G6）以及“上调需要批准”的规则。下文提到的依赖方向测试保留，规则 M1 到 M7 由评审检查。本节其余内容记录的是当时的机制。

依赖方向的规则已经有测试守着（`agent/domain_imports_*_test.go`、`toolhub/core/imports_test.go`、`app/leaf_test.go`、`toolspec/literals_test.go`）。它们检查导入指向哪里，看不出堆积。下面这些棘轮看得出。每一项把今天的数字记在一个入库的文件里，数字上升时测试失败：

| 步骤 | 棘轮 | 今天 |
|---|---|---|
| G1 | 非测试代码行数：`agent` 整棵树、`agent` 顶层、`workflowprofile`、`toolhub` 顶层、每个领域子包 | 4.86 万、2.77 万、2.4 千、4.1 千 |
| G2 | `workflowprofile` 中只被一个领域使用的符号数 | 103 |
| G3 | 核心里指向 `workflowprofile` 的别名数 | 58 |
| G4 | `agent` 和 `toolhub` 树中最大接口的方法数；超过 1000 行的文件数 | 13（`StageRuntime`）；16 个文件 |
| G5 | `agent` 和 `toolhub` 顶层以领域命名的文件数 | `agent` 9 个；`toolhub` 9 个 |
| G6 | `workflowprofile` 和 `toolhub/core` 不引用领域包。今天有一处违反：`workflowprofile/browser_payload.go` 引用了 `toolhub/browser` | 1 |

调高任何一个数字都需要项目所有者同意，并在提交说明里写一行。调低则放在让它降下来的那个提交里。

G1 到 G6 排在 F6 之前。它们只增加测试，不改生产代码。

### 5.4 流程

- **搬迁之前**写一句话：今天谁依赖谁，搬完之后哪一条依赖消失。没有依赖消失，就不搬。
- **一轮结束后**，报告给出这一轮的 5.1 表格，以及各棘轮前后的数字。
- **“完成”**的意思是数字降下来了，不是文件进了新目录。
- 重构手册和工程基线加入 M1 到 M7 以及这个“完成”的定义。

### 5.5 棘轮管不到的地方

- 通用接口里带着某一个领域的字段。
- 同一段逻辑在两个领域里各写了一遍。
- Go 之外的耦合：桌面端、WebChat，以及手机和手表仓库。

这些仍然靠重构手册的周期性检查。

## 6. 清理已有的堆积（F9）

每一项都先复核。这些数字是 2026-12-10 核对时的信号，不是已确认的缺陷。

| 编号 | 工作 | 完成标准 |
|---|---|---|
| P1 | 逐个过 `workflowprofile` 里那 103 个单领域符号，先做文档和浏览器。由核心调用的契约留下，其余搬回各自的领域 | G2 的数字降到只剩契约，每个契约都列出核心里的调用方 |
| P2 | 去掉 58 个别名：调用方使用真实名字 | G3 为 0 |
| P3 | `DocumentPolicyHost`（8 个方法）、`DocumentRecordHost`、`hooks_document_*.go`、`stage_runtime_document_policy.go`：判断是通用的还是文档专属。通用的去掉领域名，其余搬走 | 共享层和核心里没有无记录理由的文档命名符号 |
| P4 | `workflowprofile/browser_payload.go` 不再引用 `toolhub/browser` | G6 为 0 |
| P5 | `toolhub` 顶层 9 个以领域命名的文件：`mcd_purchase.go`、`managed_browser.go`（511 行）、`medicine_repository.go`、`reminders.go`、`documents_api.go` 和四个 `email_*.go`。逐个查清为什么留下，然后搬走或记录理由 | `toolhub` 的 G5 数字下降，或有说明 |
| P6 | 领域包里超过 1000 行的文件（`goals/execution.go` 1702、`weather/card.go` 1169、`documents/xlsx_patch.go` 1081、`browser/workflow_r2.go` 1074）：下次改到它们时按职责拆分 | G4 逐步下降；不设期限 |

2026-12-11 进展：

- P5 邮件部分：四个 `email_*.go` 已改为 `toolhub/mail` 领域（`b77bcb28`）。hub 只保留三个后端，通过 `mail.Backends`（3 个方法）提供。`toolhub` 顶层以领域命名的文件从 8 个降到 4 个；顶层从 4071 行降到 3708 行；`toolhub` 整棵树从 21512 行降到 21492 行。P5 剩余：`documents_api.go`、`managed_browser.go`、`mcd_purchase.go`、`reminders.go`。
- P5 其余四个文件（2026-12-11 第二轮）。`toolhub` 顶层以领域命名的文件从 4 个降到 2 个；顶层从 3708 行降到 3174 行；`toolhub` 整棵树从 21546 行降到 21545 行；超过 8 个方法的接口从 12 个降到 11 个。迁入使 `toolhub/browser` 增加 481 行、`toolhub/mcd` 增加 52 行，这两项上调需要负责人批准。
  - `managed_browser.go` 改为 `toolhub/browser/managed_window.go` 里的 `browser.ManagedWindows`。它当初留下是因为函数都是 `ToolHub` 的方法；实际只用到浏览器适配器和一个配置开关，现在这个类型只接收这两样，不再依赖 hub。gateway 拿到的是 `hub.ManagedBrowserWindows()`，调用 `Open` 和 `Close`。
  - `mcd_purchase.go` 改为 `toolhub/mcd/ordering.go`：基于 `mcd.OrderingHost`（2 个方法：绑定的选择和通用的 `ToolResourceAvailable`）的函数。`agent/mcd` 的 `OrderTools` 从 10 个方法降到 6 个。
  - `reminders.go` 和 `documents_api.go` 保留，理由写在各自的文件头。它们的 `Host` 实现已移到组合文件 `domains.go`，其他领域的本来就在那里。留下的是 Runtime 在 hub 上调用的入口：提醒两个（策略上下文、取消摘要），以及密封 PPTX 和文档入口。要去掉它们，需要把 Runtime 的密封 PPTX 流程（`tool_plan_pptx.go`、审批、手动调用）移到 `agent/documents` 的 Profile 后面，并为提醒的两个问题提供按工具的通用钩子；在此之前直接调用会让 core 导入领域包。
- P6：四个文件已在各自包内按职责拆分（`26fa340e`），代码行没有改动。超过 1000 行的文件从 14 个降到 10 个。新文件的 package 和 import 头使行数 ratchet 在 `agent` 增加 66 行、在 `toolhub` 增加 54 行，已经负责人批准。

方案范围之外的 Profile（AI 对话、LocalMind、编码代理、对话回答、联网搜索）留在 `agent` 顶层。

## 7. 汇报

F6 和 F10 完成后，更新[整体架构重构方案](architecture-refactor-plan.md)第 11 节，并按重构手册的格式（已完成、行为变化、遗留建议）把结果写入报告。
