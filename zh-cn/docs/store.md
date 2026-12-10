# Store

> 语言：[English](../../docs/store.md) | 简体中文

Store 只有两个 backend：memory 用于测试，PostgreSQL 用于生产且是默认值。file backend
已经移除（owner 决定 D3）。

客户端通过[客户端链路层](client-link-layer-design.md)接入 Gateway：手机、手表和 Mac 应用
（SparkX）经[控制台](self-hosted-console-design.md)加入，之后只通过链路层与 Gateway 通信。
后端 Store 保存会话、消息和附件；每台设备只看到自己创建的会话。主机 WebChat 是 Gateway
主机上的本地管理界面。邮件仍以后端为权威。临时执行内容及交付回执有独立生命周期。
正常重启会保留已存储的数据。

Store package 是 SparkClaw 的 durable state 边界。它向业务 owner 暴露小型、类型化
repository，在 memory 与 PostgreSQL backend 上实现同一契约，并向 Gateway 组装层
提供单一 Runtime，统一负责 backend 构造、监管、readiness、指标、恢复探针与 shutdown。

本文描述当前实现，并取代已经完成的 Store 迁移方案与验收记录。早期工作台记录描述的是
以前的存储布局，已不再适用，仅作为历史保留在归档中：[工作台发布指南](archive/workbench-release.md)、
[实施记录](archive/workbench-convergence-implementation.md)和[统一重构方案](archive/workbench-runtime-convergence-design.md)。

## 会话上下文元数据

2026-10-30 的[会话文件与澄清扩展](designs/conversation-file-context-and-clarification-design.md)将
`Message.FilesUnavailable` 和可选 `Message.Clarification` 与主机会话一起持久化。Memory
与 PostgreSQL 保留相同字段；PostgreSQL migration `0020_conversation_context.sql`
新增 `files_unavailable`（默认 false）和 `clarification`（默认 JSON null），不替换既有消息。
旧记录仍是普通消息，不携带可执行选择。

签名记录使用 clarification schema 2，绑定身份、原始请求、上下文摘要、展示问题、
graph／catalog／calibration revision 及各选项的资源或 endpoint binding。仅保存记录不产生
执行权限：Agent 校验紧邻回复和当前条件后，由执行控制域在执行前原子认领后继请求。
认领属于最小控制状态，与主机／桌面会话的保留生命周期分离。

桌面 ClientStore schema 15 在自己的数据库中保留问题记录、上传 intent 和选择与请求的关联，
不写入主机 Store 历史；对支持的 schema 6–14 原地迁移并保留数据。执行 envelope schema 2、
clarification schema 2 与 SQLite schema 15、PostgreSQL migration 0020 是不同层次的版本。
原生端验收及发布状态见主设计，这些 schema 变化不代表已经部署。

## 职责边界

Repository interface 位于 `services/gateway/internal/store/store.go`。消费者只依赖自身使用的
repository；代码中已不存在宽泛的 `store.Store` interface。当前 repository 集合为：

- identity 与 access：`OwnerRepository`、`ClientRepository`、
  `CredentialRepository`、`SessionRepository`；
- messaging：`ConversationRepository`、`ConnectorRepository`、
  `DeliveryRecordRepository`、`ExternalChatRepository`、
  `PassiveNotificationRepository`；
- execution 与 governance：`RunRepository`、`ApprovalRepository`、
  `AuditRepository`、`MCPRepository`、`ISCPOnboardingRepository`；
- owner data：`DocumentRepository`、`MemoryRepository`、`ScheduleRepository` 和 `EmailRepository`；
- support record：`EvaluationRepository`、`ArtifactMetadataRepository`、
  `BrowserStateRepository`。

`store.Runtime` 仅用于组装。`cmd/sparkclaw` 选择一个 backend，从 Runtime 取得类型化
repository，再把最小必要 interface 注入 Agent、Gateway、ToolHub、connector、delivery、
schedule 等 owner。Runtime 不转发 repository method，也不得离开 assembly package。

## 风险与聚合策略

可靠性规格由 operation 的 effect 决定，而不是由 repository 大小决定。不要对每条记录一律
使用成本最高的协议。

| 级别 | Operation | 必需证据 |
|---|---|---|
| P0 | Run/ToolCall、delivery、MCP、credential、connector、approval 与 session 删除 | 当一个本地 invariant 跨记录时使用 transaction，稳定 idempotency 或 condition identity，显式 unknown-outcome recovery，确定性 failure injection，真实 PostgreSQL 与 race 覆盖 |
| P1 | Document、schedule、external chat 与 passive notification | 显式 error、caller context 传播、memory／PostgreSQL 一致性；只在跨记录 invariant 上使用 transaction |
| P2 | 普通配置、展示 metadata 与低风险 query | 小型 typed repository、backend contract coverage；没有已证明 invariant 时不设计 recovery protocol |

一个 repository 可以同时包含不同级别的方法。例如 session 删除会闭合依赖 lifecycle state，
因此属于 P0；session lookup 则是普通 read。新增 transaction 前必须指出需要共同变化的准确
record；新增 idempotency 或 reconciliation 前必须指出可证明结果的稳定 operation/candidate
identity。

邮件管理按 owner 保存有索引的邮箱、来源版本、线程、对话、查看回执、持久任务、依赖／刷新意图
及命令回执。模型决策仅通过 typed 条件命令发布，浏览器、来源文件和模型执行均在事务外。
PostgreSQL 只读取命令所需的有界记录。
恢复与后端验证见[邮件实施报告](designs/email-management-implementation.md)。

## Repository 契约

每个 repository method 都以 `context.Context` 为首个参数，以 `error` 为最后返回值。Caller
传播 request、worker 或 shutdown context 并处理 error；production code 不得替换为
`context.Background()`，也不得丢弃 error。Lookup 绝不把 backend 失败伪装成不存在或空列表。

Repository interface 不暴露 pgx、SQL、filesystem、encryption 或 supervisor 类型。需要多个
repository 的消费者在自身代码旁声明本地 composite interface，而不是加宽 `store`。

package 通过 `StoreError` 暴露有限 error code：

| Code | 含义 |
|---|---|
| `not_found` | 必需 record 不存在；可选 lookup 通常使用 `(record, found, error)`。 |
| `conflict` | version、condition、idempotency key 或 lifecycle precondition 已不匹配。 |
| `invalid` | command 或持久状态违反类型化契约。 |
| `canceled` / `timeout` | caller 取消 operation，或有限 Store budget 到期。 |
| `unavailable` | backend 拒绝 operation，或无法启动一个可安全 retry 的 operation。 |
| `durability_failed` | mutation 可以确定没有成为 durable Store state。 |
| `unknown_outcome` | submission 可能已经 commit；caller 必须按稳定 identity reconciliation 后才能 retry。 |
| `corrupt` | 持久状态与所有有效预期状态均不一致。 |
| `internal` | 无法归入更具体 public code 的已分类内部失败。 |

Store error 为内部诊断保留原始 cause，支持 `errors.Is`/`errors.As`；public projection 只暴露
有限 code 与安全文案。Caller 取消报告为 `canceled`，绝不改标为 `timeout`。

Mutation 返回 canonical persisted record。如果 backend 已产生 candidate，但不能证明是否 commit，
则随 `unknown_outcome` 返回该 candidate；repository-specific reconciliation 通过稳定 ID、version、
idempotency key 或完整 normalized record 比较后才报告成功。Definite failure 不返回 candidate，
并恢复先前本地状态。

validation、normalization、clone、conditional command、replay comparison 与 reconciliation
位于 `*_contract.go`，确保所有 backend 实现同一语义。Backend 文件负责存储机制，不得重新定义
竞争性的 domain rule。

## Backend

### Memory

`MemoryStore` 是语义参考实现与确定性测试 backend。它在锁保护下持有 normalized in-memory map，
对包含可变数据的 record 返回 defensive copy。它有意不提供 durability，因此 durability outcome
不会让 memory Runtime 进入 unready。

### PostgreSQL

`PostgresStore` 使用共享 `pgxpool`。当本地 invariant 需要时，跨记录 P0 command 在同一个
acquired session 与 transaction 内执行。Error classifier 会区分确认尚未 submission 的失败和
可能已 submission 的失败。不确定的 session 会被终止而不是放回 pool；存在 candidate 时，command
会随 `unknown_outcome` 返回 candidate。

Gateway 是 application schema 的唯一 authority。`internal/store/migrations` 下的有序 SQL
内嵌进 binary。Startup 会：

1. 获取固定 PostgreSQL advisory lock；
2. 创建或读取 `sparkclaw_schema_migrations`；
3. 验证已记录 version 是完整 prefix，filename 与 SHA-256 checksum 不可变；
4. 在一个 transaction 中应用 pending SQL 与受支持的 pre-ledger compatibility adoption；
5. 在 scratch schema 构造 expected catalog，并比较 table、column、constraint、index 与 predicate；
6. 写入 ledger row 并 commit；commit 不确定时先 reconciliation 一次，再进行一次有限 retry。

checksum 漂移、未知或缺口 version、歧义 legacy identity 与 catalog drift 都会令 startup 失败。
PostgreSQL integration test 保留原有 `SPARKCLAW_TEST_POSTGRES_DSN` gate；未配置时继续 skip。

### Ledger 保留期

Gateway 的每小时保留协调器在两个 backend 上调用 `LedgerRetentionRepository.PruneLedgers`。
每次清理每张表最多删除 1000 行，从最旧的开始。幂等 ledger 的保留期必须长于仍可能对其记录
重放或 reconciliation 的最长时间，因此下表为每个窗口写明了这段时间。窗口是
`internal/store/ledger_retention.go` 中的常量而不是配置项，因为取值过小会破坏去重。

| 表 | 删除的行 | 计时起点 | 窗口 | 最长重放或 reconciliation |
|---|---|---|---|---|
| `message_receive_records` | 全部 | `updated_at` | 30 天 | Telegram 对未确认的 update 最多重投 24 小时；微信只重投已存游标之后的消息，`external_chat_messages` 还会再去重一次；写入的 reconciliation 在同一次调用内完成 |
| `channel_inbox_updates` | `completed`、`canceled`、`failed` | `updated_at` | 7 天 | Telegram 的 24 小时重投；`pending`、`processing` 与 `retry_wait` 是进行中的工作，保留 |
| `message_delivery_records` | `sent`、`partially_sent`、`failed` | `updated_at` | 30 天 | 幂等键只在同一次发送重试期间重复；`outcome_unknown` 与进行中的行留给 reconciliation |
| `medicine_operation_receipts` | 全部 | `created_at`（migration 0029） | 90 天 | 桌面端在下次同步时通过 `medicine.operations.get` 对挂起的修改做 reconciliation，之前可能长时间离线；工具路径在同一次调用内完成。清理同时减少 `receipt_count`，归还 65536 条回执上限内的容量 |
| `iscp_onboardings` | 全部 | `created_at` | 30 天 | 在进程内、票据有效期内（最多 30 分钟）完成 reconciliation |
| `pairing_codes` | 全部 | `expires_at` | 7 天 | 配对码有效 5 分钟，只在过期前做 reconciliation |
| `eval_runs` | 全部 | `completed_at`，否则 `started_at` | 90 天 | 仅为历史，没有 reconciliation |

某个键被清理后，重复该键的请求按新请求处理。

### 幂等回执

各操作 ledger 共用一个原语 `internal/idempotency`。Ledger 把命令的结果连同请求的身份记在一个键下。
`idempotency.Decide` 把一次查找归为三种结果之一：没有回执时为 `Execute`，回执记录的是同一请求时为
`Replay`，键已用于另一请求时为 `Conflict`。`idempotency.Reconcile` 处理结果未知的写入：回读该键，
只有存储的回执正是这次要写的回执时才接受，否则保留原错误。每个 ledger 保留自己的表、键、错误值与
回执类型。

## 配置

Store 设置在 `config.Load` 阶段失败，而不是等到第一次持久化操作。`state.backend` 必须恰为
`memory` 或 `postgres`；默认值为 `postgres`，默认 DSN 为
`postgres://sparkclaw:sparkclaw@localhost:5432/sparkclaw?sslmode=disable`。PostgreSQL 要求
非空 DSN。已移除的取值 `file` 会令 startup 失败，并提示改用 `postgres`；`encrypt_at_rest`、
`encryption_key` 与 `encryption_key_file` 对所有 backend 都会被拒绝。`state.path` 不再选择
Store 存储，只作为 Gateway 在其旁边创建的磁盘工作目录（如 `<path>.execution` 与邮件同步）的
定位基准。需要 non-durable state 的测试使用 `MemoryStore`。DSN 绝不出现在 public projection
或日志中。

## Runtime 与监管

`store.NewRuntime` 只构造一个 backend 与一组 repository。Backend probe 通过后 startup 才成功。
Runtime 负责：

- 默认 10、30、60 秒的 read、write、transaction budget，startup 与 schema 操作使用 180 秒
  budget；
- 将每个 method 映射到 repository、mode、timeout class 的单一 finite-operation registry；
- active-operation admission、有限 outcome counter 与总 duration；
- readiness state 与周期 recovery probe；
- close admission、drain 与 backend cleanup。

状态为 `starting`、`ready`、`unready`、`closing`、`closed`。`corrupt` outcome 会立即使 Runtime
unready。对 durable backend，`durability_failed` 或 `unknown_outcome` 也会使其 unready。同一
operation 连续三次 `timeout` 或 `unavailable` 后进入 unready。只有 recovery probe 成功才会
恢复 readiness 并清除 failure streak；无关 operation 的成功不会清除降级状态。

Probe 只存在于这两个 backend。Memory probe 检查 map 已初始化。PostgreSQL probe 会 ping pool 并验证完整 migration
ledger。Probe diagnostic 留在内部；public readiness 只暴露有限 runtime state 与 reason code。

Store unready 时 `/readyz` fail closed。`/metrics` 通过 `sparkclaw_store_*` metric 只导出有限的
backend、repository、operation、mode、outcome label，绝不导出 path、DSN、owner、record ID
或 raw error。Store telemetry 绝不写入被监管的 Store 自身。

Shutdown 时 Runtime 停止 recovery、拒绝新 operation、在 close context 内等待已获准 operation，
最后关闭 backend。Close 幂等且有界。Caller 不得在 Runtime shutdown 后继续持有 repository。

## Source 布局

Store code 按 repository 与 backend 组织：

```text
store.go                         repository interface 与 compile-time parity
operation_table.txt              finite operation registry，每个 operation 一行
operation.go                     由 `go generate ./internal/store` 从该表
                                 生成的常量与 spec
operation_runtime.go             error code、operation timeout 与 context
runtime.go / supervisor.go       assembly 与 lifecycle supervision；
                                 store.Repositories 是由 MemoryStore 与
                                 PostgresStore 实现的单一静态 interface
probe.go                         memory 与 PostgreSQL probe
<repository>_contract.go         shared semantics 与 command type
<repository>_memory.go           Memory implementation
<repository>_postgres.go         PostgreSQL implementation
<repository>_*_test.go           contract、durability、failure 与 guard test
memory_clone.go                  Memory clone helper
postgres.go                      PostgreSQL construction 与 shared primitive
postgres_migrations.go           embedded schema ledger 与 catalog validation
```

当拆分会破坏单一 authority 时，大型但内聚的 registry 可以超过普通文件大小准则。当前明确例外为
`operation.go`、`mcp_access.go` 与 `mcp_access_postgres.go`；不得向其中加入无关 repository
behavior。

## 修改 Store

新增 method 或 record 时：

1. 分配 operation 风险级别并说明 aggregate invariant；
2. 新增或扩展最小 repository interface 与 shared contract；
3. 注册唯一 operation ID、mode、timeout class 与 repository owner；
4. 在同一次 change 中实现 Memory 与 PostgreSQL；
5. caller 迁移到 narrow interface 与 propagated context；
6. 先补 parity test，再只补该风险级别要求的 failure injection、reconciliation、PostgreSQL 与
   race evidence；
7. 保留 source guard，拒绝 broad Store dependency、backend method 缺失、ignored error 与
   unbounded context。

不得通过 optional type assertion 静默移除 capability，不得恢复第二个 broad Store facade，
不得让 caller 按 backend 分支，也不得在缺少稳定 proof identity 时设计 recovery protocol。

## 验证

按比例执行的本地 gate 为：

```bash
cd services/gateway
go test ./internal/store
go test -race ./internal/store
go build ./...
go vet ./...
go test ./...
```

PostgreSQL 可用时保留现有 opt-in contract：

```bash
SPARKCLAW_TEST_POSTGRES_DSN='postgres://...' go test ./internal/store
```

影响 caller 的 change 还要运行对应 focused package test。最终 repository gate 包含完整 Go race
suite、WebChat test 与 production build、ASR fake-model protocol test，以及双语文档 mirror/link
检查。
