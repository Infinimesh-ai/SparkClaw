# Store

> Language: English | [简体中文](../zh-cn/docs/store.md)

The Store has two backends: memory for tests and PostgreSQL for production,
which is also the default. The file backend has been removed (owner decision D3).

Clients reach the Gateway through the [client link layer](client-link-layer-design.md):
the phone, the watch and the Mac app (SparkX) join through the
[console](self-hosted-console-design.md) and talk to the Gateway only over the
link layer. The backend Store holds conversations, messages and attachments;
each device sees only the conversations it created. The host WebChat is the
local management UI on the Gateway host. Mail remains authoritative in the
backend. Transient execution content and delivery receipts have separate
lifetimes. Normal restarts preserve stored data.

The Store package is SparkClaw's durable-state boundary. It exposes small,
typed repositories to business owners, implements those contracts on memory
and PostgreSQL backends, and gives the Gateway assembly layer one runtime
for backend construction, supervision, readiness, metrics, recovery probes,
and shutdown.

This document describes the current implementation. It replaces the completed
Store migration plans and acceptance records. Historical workbench records,
which describe the earlier storage layout and no longer apply, are kept in the
archive: [workbench release guide](archive/workbench-release.md),
[implementation ledger](archive/workbench-convergence-implementation.md) and
[convergence plan](archive/workbench-runtime-convergence-design.md).

## Conversation Context Metadata

The 2026-10-30 [conversation-file and clarification extension](designs/conversation-file-context-and-clarification-design.md)
persists `Message.FilesUnavailable` and optional `Message.Clarification` with the
host conversation. Memory and PostgreSQL retain the same fields;
PostgreSQL migration `0020_conversation_context.sql` adds `files_unavailable`
(default false) and `clarification` (default JSON null) without replacing existing
messages. Older records remain ordinary messages with no executable selection.

Signed records use clarification schema 2 and bind identity, original request,
context digest, displayed question, graph/catalog/calibration revisions and each
option's resource or endpoint binding. A stored record alone authorizes nothing:
Agent verifies an adjacent reply and current conditions, and execution control
atomically claims a successor request before execution. Claims are minimal
control state, separate from host/desktop conversation retention.

Desktop ClientStore schema 15 retains question records, upload intents and
selection-to-request associations in its own database; it does not write host
Store history. Its supported in-place migration preserves schemas 6–14.
Execution envelope schema 2 and clarification schema 2 are separate from both
SQLite schema 15 and PostgreSQL migration 0020. The linked design records native
acceptance and release status; these schema changes do not imply deployment.

## Ownership Boundary

Repository interfaces live in `services/gateway/internal/store/store.go`.
Consumers depend on only the repositories they use; there is no broad
`store.Store` interface. The current repository set is:

- identity and access: `OwnerRepository`, `ClientRepository`,
  `CredentialRepository`, and `SessionRepository`;
- messaging: `ConversationRepository`, `ConnectorRepository`,
  `DeliveryRecordRepository`, `ExternalChatRepository`, and
  `PassiveNotificationRepository`;
- execution and governance: `RunRepository`, `ApprovalRepository`,
  `AuditRepository`, `MCPRepository`, and `ISCPOnboardingRepository`;
- owner data: `DocumentRepository`, `MemoryRepository`,
  `ScheduleRepository`, and `EmailRepository`;
- support records: `EvaluationRepository`, `ArtifactMetadataRepository`, and
  `BrowserStateRepository`.

`store.Runtime` is assembly-only. `cmd/sparkclaw` selects one backend, obtains
the typed repositories from Runtime, and injects the smallest required
interfaces into Agent, Gateway, ToolHub, connector, delivery, schedule, and
other owners. Runtime does not forward repository methods and must not escape
the assembly package.

## Risk And Aggregate Policy

Reliability follows the effect of an operation, not the size of its repository.
Do not apply the most expensive protocol to every record.

| Tier | Operations | Required evidence |
|---|---|---|
| P0 | Run/ToolCall, delivery, MCP, credential, connector, approval, and session deletion | Transactional aggregate where one local invariant spans records, stable idempotency or conditional identity, explicit unknown-outcome recovery, deterministic failure injection, real PostgreSQL coverage, and race coverage |
| P1 | Document, schedule, external chat, and passive notification | Explicit errors, caller context propagation, memory/PostgreSQL parity, and a transaction only for a cross-record invariant |
| P2 | Ordinary configuration, display metadata, and low-risk queries | Small typed repository, backend contract coverage, and no recovery protocol without a demonstrated invariant |

A repository may contain methods from more than one tier. For example, session
deletion is P0 because it closes dependent lifecycle state, while a session
lookup is an ordinary read. Before adding a transaction, identify the exact
records that must change together. Before adding idempotency or reconciliation,
identify the stable operation or candidate identity that proves the outcome.

Email management uses owner-scoped indexed records for mailboxes, source versions,
threads, conversations, viewing receipts, durable jobs, dependency/refresh intents
and command receipts. Only typed conditional commands publish model decisions;
source/browser/model execution happens outside transactions. PostgreSQL selects
the bounded required rows. See [email implementation](designs/email-management-implementation.md)
for recovery and backend qualification.

## Repository Contract

Every repository method accepts `context.Context` first and returns `error`
last. Callers propagate their request, worker, or shutdown context and inspect
the error; production code must not replace it with `context.Background()` or
discard it. A lookup never turns backend failure into absence or an empty
list.

Repository interfaces expose no pgx, SQL, filesystem, encryption, or
supervisor types. A consumer that needs several repositories declares a local
composite interface next to its own code instead of widening `store`.

The package exposes bounded error codes through `StoreError`:

| Code | Meaning |
|---|---|
| `not_found` | The required record does not exist. Optional lookups normally use `(record, found, error)` instead. |
| `conflict` | A version, condition, idempotency key, or lifecycle precondition no longer matches. |
| `invalid` | The command or persisted state violates its typed contract. |
| `canceled` / `timeout` | The caller canceled the operation or its finite Store budget expired. |
| `unavailable` | The backend rejected or could not start a safely retryable operation. |
| `durability_failed` | The mutation definitely did not become the durable Store state. |
| `unknown_outcome` | Submission may have committed; the caller must reconcile by stable identity before retrying. |
| `corrupt` | Persisted state differs from every valid expected state. |
| `internal` | A classified internal failure that does not fit a more specific public code. |

Store errors preserve their raw causes for internal diagnostics and support
`errors.Is`/`errors.As`; public projections expose only the bounded codes and
safe copy. A caller cancellation is reported as `canceled` and never relabeled
as `timeout`.

Mutations return the canonical persisted record. If a backend has produced a
candidate but cannot prove whether it committed, it returns that candidate with
`unknown_outcome`; repository-specific reconciliation compares a stable ID,
version, idempotency key, or complete normalized record before reporting
success. Definite failures return no candidate and restore the prior local
state.

Validation, normalization, cloning, conditional commands, replay comparison,
and reconciliation belong in `*_contract.go` files so all backends implement
the same semantics. Backend files own storage mechanics, not competing domain
rules.

## Backends

### Memory

`MemoryStore` is the semantic reference implementation and deterministic test
backend. It owns normalized in-memory maps behind locks and returns defensive
copies where records contain mutable data. It is intentionally non-durable, so
a durability outcome does not make its Runtime unready.

### PostgreSQL

`PostgresStore` uses a shared `pgxpool`. Cross-record P0 commands execute on one
acquired session and transaction where the local invariant requires it. The
error classifier distinguishes failures known not to have been submitted from
failures after possible submission. An uncertain session is terminated rather
than returned to the pool, and the command returns `unknown_outcome` with its
candidate when one exists.

Gateway is the sole application-schema authority. Ordered SQL files under
`internal/store/migrations` are embedded in the binary. Startup:

1. acquires the fixed PostgreSQL advisory lock;
2. creates or reads `sparkclaw_schema_migrations`;
3. verifies that recorded versions are a complete prefix with immutable
   filenames and SHA-256 checksums;
4. applies pending SQL and supported pre-ledger compatibility adoption in one
   transaction;
5. builds an expected catalog in a scratch schema and compares tables, columns,
   constraints, indexes, and predicates;
6. records ledger rows and commits, reconciling an uncertain commit once before
   a bounded retry.

Checksum drift, unknown or gapped versions, ambiguous legacy identities, and
catalog drift fail startup. PostgreSQL integration tests retain the existing
`SPARKCLAW_TEST_POSTGRES_DSN` gate and skip when it is not configured.

### Ledger retention

The Gateway's hourly retention coordinator calls
`LedgerRetentionRepository.PruneLedgers` on both backends. Each sweep removes
at most 1000 rows per table, oldest first. The window of an idempotency ledger
must exceed the longest period in which anything can still replay or reconcile
against its rows, so each window below names that period. The windows are
constants in `internal/store/ledger_retention.go`, not configuration, because
a smaller value would break deduplication.

| Table | Rows removed | Age from | Window | Longest replay or reconciliation |
|---|---|---|---|---|
| `message_receive_records` | all | `updated_at` | 30 days | Telegram redelivers an unconfirmed update for at most 24 hours; WeChat redelivers only after its stored cursor, and `external_chat_messages` dedupes again; write reconciliation runs in the same call |
| `channel_inbox_updates` | `completed`, `canceled`, `failed` | `updated_at` | 7 days | Telegram's 24-hour redelivery; `pending`, `processing` and `retry_wait` rows are live work and are kept |
| `message_delivery_records` | `sent`, `partially_sent`, `failed` | `updated_at` | 30 days | an idempotency key repeats only while one send is retried; `outcome_unknown` and in-flight rows are kept for reconciliation |
| `medicine_operation_receipts` | all | `created_at` (migration 0029) | 90 days | the desktop reconciles a pending mutation through `medicine.operations.get` on its next sync, which may follow a long time offline; the tool path reconciles in the same call. Pruning also lowers `receipt_count`, which returns capacity under the 65536-receipt cap |
| `iscp_onboardings` | all | `created_at` | 30 days | in-process reconciliation while the ticket is valid (at most 30 minutes) |
| `pairing_codes` | all | `expires_at` | 7 days | a code lives five minutes and is reconciled only until it expires |
| `eval_runs` | all | `completed_at`, else `started_at` | 90 days | history only; nothing reconciles against it |

Once a key is pruned, a request that repeats it is treated as new.

### Idempotent receipts

The operation ledgers share one primitive, `internal/idempotency`. A ledger
records a command's outcome under a key together with the identity of the
request. `idempotency.Decide` turns a lookup into one of three outcomes:
`Execute` when no receipt exists, `Replay` when the receipt records the same
request, and `Conflict` when the key was used for a different request.
`idempotency.Reconcile` resolves a write whose outcome is unknown: it reads
the key back and accepts the stored receipt only if it is the one being
written; otherwise the original error stands. Each ledger keeps its own
table, key, error values and receipt type.

## Configuration

Store settings fail during `config.Load`, not at the first persistence
operation. `state.backend` must be exactly `memory` or `postgres`; the default
is `postgres` with the DSN
`postgres://sparkclaw:sparkclaw@localhost:5432/sparkclaw?sslmode=disable`.
PostgreSQL requires a non-empty DSN. The removed value `file` fails startup with
a hint to use `postgres`, and `encrypt_at_rest`, `encryption_key` and
`encryption_key_file` are rejected for every backend. `state.path` no longer
selects Store storage; it only anchors the Gateway's on-disk working
directories next to it, such as `<path>.execution` and mail sync. Tests that
need non-durable state use `MemoryStore`. DSNs never appear in public
projections or logs.

## Runtime And Supervision

`store.NewRuntime` constructs exactly one backend and repository set. Startup
is successful only after the backend probe passes. The runtime owns:

- default read, write, and transaction budgets of 10, 30, and 60 seconds,
  with a 180-second budget for startup and schema operations;
- one finite-operation registry mapping every method to repository, mode, and
  timeout class;
- active-operation admission, bounded outcome counters, and total duration;
- readiness state and periodic recovery probes;
- close admission, drain, and backend cleanup.

The states are `starting`, `ready`, `unready`, `closing`, and `closed`. A corrupt
outcome immediately makes Runtime unready. On a durable backend,
`durability_failed` or `unknown_outcome` also makes it unready. Three consecutive
`timeout` or `unavailable` outcomes for the same operation make it unready.
Only a successful recovery probe restores readiness and clears failure
streaks; unrelated successful operations do not clear degradation.

Probes exist only for the two backends. Memory probes verify initialized maps.
PostgreSQL probes ping the pool and verify the complete migration ledger. Probe diagnostics
remain internal; public readiness exposes only the bounded runtime state and
reason code.

`/readyz` fails closed when Store is unready. `/metrics` exports only bounded
backend, repository, operation, mode, and outcome labels through
`sparkclaw_store_*` metrics. It never exports paths, DSNs, owners, record IDs,
or raw errors. Store telemetry never writes through the Store being
supervised.

At shutdown Runtime stops recovery, rejects new operations, waits for admitted
operations within the close context, and then closes the backend. Close is
idempotent and bounded. Callers must not retain a repository past Runtime
shutdown.

## Source Layout

Store code is organized by repository and backend:

```text
store.go                         repository interfaces and compile-time parity
operation_table.txt              finite operation registry, one row per operation
operation.go                     constants and specs generated from the table
                                 by `go generate ./internal/store`
operation_runtime.go             error codes, operation timeouts and context
runtime.go / supervisor.go       assembly and lifecycle supervision;
                                 store.Repositories is one static interface
                                 implemented by MemoryStore and PostgresStore
probe.go                         memory and PostgreSQL probes
<repository>_contract.go         shared semantics and command types
<repository>_memory.go           Memory implementation
<repository>_postgres.go         PostgreSQL implementation
<repository>_*_test.go           contract, durability, failure, and guard tests
memory_clone.go                  Memory clone helpers
postgres.go                      PostgreSQL construction and shared primitives
postgres_migrations.go           embedded schema ledger and catalog validation
```

Large cohesive registries may exceed the normal file-size guideline when
splitting would duplicate one authority. `operation.go`, `mcp_access.go`, and
`mcp_access_postgres.go` are the current documented exceptions; unrelated
repository behavior must not be added to them.

## Changing Store

For a new method or record:

1. assign the operation a risk tier and state the aggregate invariant;
2. add or extend the smallest repository interface and shared contract;
3. register one operation ID, mode, timeout class, and repository owner;
4. implement Memory and PostgreSQL in the same change;
5. migrate callers to the narrow interface and propagated context;
6. add parity tests, then add only the failure injection, reconciliation,
   PostgreSQL, and race evidence required by the tier;
7. retain source guards that reject broad Store dependencies, missing backend
   methods, ignored errors, and unbounded contexts.

Do not introduce an optional type assertion that silently removes a capability,
a second broad Store facade, per-caller backend branching, or a recovery
protocol without a stable proof identity.

## Verification

The proportional local gate is:

```bash
cd services/gateway
go test ./internal/store
go test -race ./internal/store
go build ./...
go vet ./...
go test ./...
```

When PostgreSQL is available, keep the existing opt-in contract:

```bash
SPARKCLAW_TEST_POSTGRES_DSN='postgres://...' go test ./internal/store
```

Changes that affect callers also run their focused package tests. The final
repository gate includes the full Go race suite, WebChat tests and production
build, ASR fake-model protocol tests, and bilingual documentation mirror/link
checks.
