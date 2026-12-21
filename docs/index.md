# SparkClaw Documentation

> Language: English | [简体中文](../zh-cn/docs/index.md)

`docs/` holds the references that describe the system as it runs today. Older
material lives in three folders:

- [Implemented designs](designs/index.md) — design records whose implementation has landed, with their rationale and acceptance.
- [Archive](archive/index.md) — documents about retired components: the workbench transport, the legacy ISCP Bridge stack, local ISCP pairing, the node issuer, App-CLI and the JingSi LAN presentation.
- [Reports](reports/index.md) — dated evaluation, acceptance, validation and handoff records, plus their `evaluation/` and `evidence/` data.

## Start Here

| Document | Purpose | Authority |
|---|---|---|
| [README](../README.md) | Project overview, quick start, and current status | Product entry point |
| [Architecture](architecture.md) | Current implementation and runtime topology | Implementation source of truth |
| [Client link layer design](client-link-layer-design.md) | How the desktop, phone and watch reach the Gateway over LAN or ISCP Relay; backend-owned conversations | Device transport |
| [Link contract](link-contract.md) | The `sparkclaw.link.v1` frames, operations and conformance vectors | Wire contract |
| [Self-hosted console design](self-hosted-console-design.md) | Domains, device binding, access credentials and Grants | Device enrollment |
| [Deployment](deployment.md) | Local, Compose, DGX Spark, state, backup, and troubleshooting | Operator guide |
| [Development](development.md) | Repository map, implementation rules, validation, and extension workflow | Contributor guide |
| [Workflow capability matrix](workflow-capabilities.md) | Exactly what the current Workflow runtime can execute | User-visible capability inventory |

## Runtime Guides

| Document | Scope |
|---|---|
| [Workflow execution](workflow-execution.md) | Workflow-native execution pipeline, the step loop and its protocol, budgets, resume semantics, and extension points |
| [Workflow evidence ownership and reuse](workflow-evidence-ownership.md) | Runtime/model ownership, single-acquisition multi-consumer reuse, typed locator binding, and profile migration gates |
| [Intent routing](intent-routing.md) | Semantic graph, one direct Fast intent decision, grounding, and one-leaf dispatch |
| [Evidence gathering loop design](evidence-gathering-loop-design.md) | B1 and G0–G4 implemented 2026-12-09: one chain for every information-gathering node, model-judged sufficiency above a Runtime floor, a run-level ledger against repeated calls, and finalization that states the gaps |
| [Qwen4 model project adjustment](qwen4-model-adjustment.md) | Qwen4 (thinking off) as the production model: measured results, context budgets, repeatable workflow nodes and the direct model intent decision |
| [Large document context](large-document-context-design.md) | Context-derived budgets, structure-first retrieval, analysis-phase OCR, Office indexing and chapter summaries |
| [Document workflows](document-workflows.md) | Structured reads, bounded edits, enrichment, preservation, and format coverage |
| [DOCX editing](docx-editing-optimization.md) | Current DOCX style verification, evidence binding, run preservation, coverage, and eval contracts |
| [PPTX final-render visual quality gate](pptx-final-render-visual-qa-design.md) | Phase 1 shadow review of changed rendered pages; automatic repair and sealed publication remain gated |
| [Messaging and scheduling](messaging-and-scheduling.md) | Message ingress, Endpoint/Schedule registries, Delivery Gateway, Web direct sends, and Timer execution |
| [Drafts](workbench-drafts.md), [host schedules](workbench-host-scheduler.md), [desktop schedules](desktop-scheduling.md) | Draft persistence and schedule due-time behavior |
| [Store](store.md) | Typed repositories, risk-tiered reliability, backends, embedded PostgreSQL migrations, Runtime supervision, and verification |
| [X feed media](xfeed-media-design.md) | Pictures and videos of the phones' X 推荐 page fetched by Gateway on demand, cached with a size limit, and viewed in the app |
| [Replying to X posts](xfeed-reply-design.md) | Replying from 资讯 to a post or one of its replies, posted by X's own reply box in the host browser |
| [NAS file drive (WebDAV)](nas-drive-design.md) | Reading owner files on the fnOS NAS by name over WebDAV, and saving edit results back as new files |
| [WebChat](webchat.md) | Host WebChat responsibilities, API ownership, refresh model, and frontend verification |
| [Browser runtime](browser-runtime.md) | Persistent Chromium, Browser Bridge, owner-scoped Controller, task-tab ownership, login handoff, deployment, and security |
| [Managed browser components](browser-components.md) | Browser Bridge and the Automation Script extension that runs the mail and AI conversation userscripts |
| [AI conversation timeline batch export](ai-conversation-batch-export.md) | RevivalStack fork (now in automation-script), native Bridge CLI, verified file checkpoints and coverage limits |
| [Retiring App-CLI: mail over Automation Script MCP](app-cli-retirement-automation-script-migration.md) | Current mail runtime: userscripts in the Automation Script extension called through MCP, send ledger in Gateway |
| [Mail userscripts handler contract](mail-userscripts-contract.md) | The handler contract of the mail userscripts run by the MCP runner |
| [External integrations](integrations.md) | LocalMind task MCP, Telegram, Weixin, speech transcription, and Infinimesh Info |
| [LocalMind Workflows](localmind-task-workflow-design.md) | Explicit text delegation with read/write approval separation, bounded status queries, contextual query, and cancel |
| [JingSi Runtime v1 provider](jingsi-runtime-v1.md) | Authenticated submit/lookup/status/cancel/events surface, request-key reconciliation, scope projection, and recovery |
| [EzMcDonalds implementation checkpoint](ezmcd-adapter-implementation.md) | Split-integration implementation state, helper build and rollout flags |

## Operations And Governance

| Document | Scope |
|---|---|
| [Model loading](model-loading.md) | Single-machine and multi-machine model-loading strategy and validation status |
| [Model baseline](../benchmarks/model_baseline.md) | Measured model endpoint evidence and operating limits |
| [Chat model comparison (2026-08-25)](../benchmarks/model_comparison_2026-08-25.md) | Fast/Deep quality, latency, residency, and promotion evidence for four local chat models |
| [Engineering baseline](engineering-baseline.md) | Non-negotiable implementation rules |
| [Refactoring playbook](refactor-playbook.md) | Periodic architecture review procedure |
| [Architecture refactoring plan](architecture-refactor-plan.md) | Whole-project plan from the 2026-12-09 review: errors, redundancy, link-only transport, Postgres-only store, and phases |
| [Refactoring follow-up plan](refactor-followup-plan.md) | What is left after the refactoring plan and the order to do it in: verification, deployment, and moving `browser_login_block.go` |
| [Deferred capabilities](deferred-email-calendar-knowledge.md) | Retired generic email prototypes, deferred email expansion, calendar, and workspace knowledge, plus reintroduction gates |
| [Financial market data design](finance-market-data-design.md) | Proposal, not implemented: browser-session market data collection, normalization and indicators |

## Transitional Records

These records describe components that are retired or being retired. They stay
in `docs/` because source code still cites them by path; they move to the
[archive](archive/index.md) once that code no longer does.

| Document | Scope |
|---|---|
| [Workbench retirement migration](workbench-retirement-migration.md) | Removal of the former workbench transport (M0–M5) and its verification |

Repository process is documented in [Contributing](../CONTRIBUTING.md),
[Security](../SECURITY.md), [Support](../SUPPORT.md), and
[Changelog](../CHANGELOG.md).

## Documentation Rules

- `architecture.md` owns cross-component boundaries. A component guide may
  explain its implementation but must not redefine those boundaries.
- `workflow-capabilities.md` lists only registered, executable Workflow
  Profiles. A registered ToolHub tool alone is not a supported user feature.
- `deployment.md` owns commands and environment setup. Component guides link to
  it instead of copying full deployment procedures.
- Current behavior is written in present tense. Plans that have completed or
  been replaced are removed after their durable decisions are merged here.
- `docs/` keeps current references only. A design whose implementation has
  landed moves to `designs/`, material about a retired component moves to
  `archive/`, and a dated report moves to `reports/`.
- Every English Markdown document has a Simplified Chinese mirror under
  `zh-cn/`, and both versions link to each other.
- Code, schemas, generated API types, and tests remain the executable authority.
  Documentation changes with the same patch whenever a public contract changes.
