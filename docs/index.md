# SparkClaw Documentation

> Language: English | [简体中文](../zh-cn/docs/index.md)

- [Client link layer design](client-link-layer-design.md) and [link contract](link-contract.md) — current device connections, conversation sync and business operations.
- [Following a run in the background](designs/client-background-run-follow-design.md) — design, not implemented: the phone and the watch keep the connection while their own run is in progress and notify on its outcome.
- [Retiring App-CLI: mail over Automation Script MCP](app-cli-retirement-automation-script-migration.md) and [mail userscripts handler contract](mail-userscripts-contract.md) — current mail runtime: userscripts in the Automation Script extension called through MCP, send ledger in Gateway; App-CLI removed 2026-11-27.
- [Workbench transport migration](workbench-retirement-migration.md) — retired components and verification status.
- [Drafts](workbench-drafts.md), [host schedules](workbench-host-scheduler.md), [desktop schedules](desktop-scheduling.md) — persistence and due-time behavior.
- [Workbench implementation](archive/workbench-convergence-implementation.md), [matched release](archive/workbench-release.md) and [R3 acceptance](reports/client-r3-implementation.md) — earlier deployment and qualification records.

## Start Here

| Document | Purpose | Authority |
|---|---|---|
| [README](../README.md) | Project overview, quick start, and current status | Product entry point |
| [Architecture](architecture.md) | Current implementation, runtime topology and workbench ownership | Implementation source of truth |
| [Workbench and execution service convergence](archive/workbench-runtime-convergence-design.md) | October workbench convergence design and original acceptance | Historical desktop transport and conversation ownership |
| [Client and backend architecture R3](archive/client-backend-architecture-design.md) | Original client ownership, LAN, embedded control and cutover design | Historical design; read its current applicability note and subsequent evidence |
| [Deployment](deployment.md) | Local, Compose, DGX Spark, state, backup, and troubleshooting | Operator guide |
| [Development](development.md) | Repository map, implementation rules, validation, and extension workflow | Contributor guide |
| [Workflow capability matrix](workflow-capabilities.md) | Exactly what the current Workflow runtime can execute | User-visible capability inventory |

## Runtime Guides

| Document | Scope |
|---|---|
| [Workflow execution](workflow-execution.md) | Workflow-native execution pipeline, the step loop and its protocol, budgets, resume semantics, and extension points |
| [JingSi Runtime v1 provider](jingsi-runtime-v1.md) | Dedicated authenticated submit/lookup/status/cancel/events surface, durable request-key reconciliation, scope projection, recovery, and operator configuration |
| [Workflow evidence ownership and reuse](workflow-evidence-ownership.md) | Active Runtime/model ownership migration, single-acquisition multi-consumer reuse, typed locator binding, and profile migration gates |
| [Intent routing](intent-routing.md) | Semantic graph, one direct Fast intent decision, grounding, and one-leaf dispatch |
| [Conversation file context and clarification design](designs/conversation-file-context-and-clarification-design.md) | Completed design for bounded file context, business/delivery splitting, signed single-use clarification, migrations and acceptance; source integration remains incomplete |
| [Bounded context history retrieval and invocation snapshot design](designs/context-history-query-design.md) | Accepted one-shot bounded Store reads, fixed 8/6/4/3 selection, and one reusable in-process invocation snapshot without cursors or persisted anchors |
| [Tree same-session context consistency design](designs/tree-session-context-parity-design.md) | Accepted shared selected-history source and whole-prompt admission, plus implemented strict Tree scoring JSON structure hardening |
| [Qwen4 model project adjustment](qwen4-model-adjustment.md) | P0a–P2 implemented, P3 partly implemented, Embedding lane retired 2026-12-08: measured Qwen4 (thinking off) results and the resulting context-budget relaxation, repeatable workflow nodes, direct model intent decision replacing Tree + Embedding fusion, and removal of Qwen3.6-era adaptations |
| [Evidence gathering loop design](evidence-gathering-loop-design.md) | B1 and G0–G4 committed locally (2026-12-09) and deployed to work2 the same day, not pushed: one chain for every information-gathering node — model-judged sufficiency above a Runtime floor, multi-step read-only gathering, a run-level ledger that blocks repeated calls, and finalization that states the gaps; also the merge of the click and form-filling browser Workflows |
| [Model input and output capacity contract](designs/model-capacity-contract-design.md) | Accepted physical-window and output-capability-class contract, oversized-question rejection, final admission, completion handling, and fail-fast profile authority |
| [Messaging and scheduling](messaging-and-scheduling.md) | Message ingress, Endpoint/Schedule registries, Delivery Gateway, Web direct sends, and Timer execution |
| [Browser runtime](browser-runtime.md) | Current persistent Chromium, SparkClaw Browser Bridge, owner-scoped Controller, task-tab ownership, login handoff, deployment, and security |
| [Desktop client and embedded browser design](designs/desktop-client-embedded-browser-design.md) | Existing Electron/native-view implementation and Controller / Playwright adapter baseline; client-local storage and LAN host control are implemented; current ownership is in the architecture guide |
| [Embedded browser read-only execution and handback after completion](designs/desktop-browser-interaction-control-design.md) | Source implementation: keep task pages read-only during execution, enable user interaction after task termination and cleanup; regression evidence recorded, installed-client release qualification pending |
| [Desktop local file browser design](designs/desktop-local-file-browser-design.md) | Design and initial implementation: signed-in Files entry, computer-wide local tree, isolated preview tabs, offline renderers and client-only boundaries; source/candidate evidence and remaining release gates |
| [Medicine box UI adapted from open-medkit](designs/medicine-box-open-medkit-adaptation-design.md) | Settled design: stats, search, expiry filters, default cards, detail with quick quantity adjustment; fields name/expiry/quantity/location/usage/notes with a v1→v2 local migration; photo and text entry sharing one confirmed review; both phases implemented, not released |
| [Medicine box query and edit routing](designs/medicine-query-routing-design.md) | Local source implementation of design draft 4: box data moves to Gateway storage with mail-style client sync; top-level route `medicine` with box query (records and symptom advice), batch box create/update with direct writes for clear fields and an approval form for missing or ambiguous fields, and medicine information (Info or direct model, Info on decision failure); three paired-release phases; source tests and browser interaction checks recorded; not deployed or installed |
| [Electron desktop browser implementation handoff](reports/desktop-electron-implementation-handoff.md) | Implemented phase record, code entry points, qualification evidence, and remaining owner acceptance gates |
| [Desktop release and cutover plan](reports/desktop-release-plan.md) | Candidate hashes, install/update/uninstall policy, target-host acceptance, atomic cutover, and whole-release rollback |
| [Web and desktop shared local backend design](archive/local-shared-backend-design.md) | Implemented baseline: shared Gateway/PostgreSQL and client refresh; R3 replaces shared non-mail storage and loopback-only desktop placement |
| [macOS desktop design R3](archive/macos-lan-desktop-design.md) | Reassesses R2.1/R2.2: local non-mail data, backend mail sync, LAN identity and unified embedded-only browser control; historical design; scoped native evidence and remaining hardware gates |
| [Mac source synchronization and connection guide](archive/macos-connection-guide.md) | Matched Mac source/build commands; commit-specific connection and hardware qualification |
| [Export AI platform conversations: login and workspace persistence](designs/ai-conversation-export-design.md) | Four AI-provider branches alongside browser/document; listen for userscript downloads, preserve original JSON in session workspace and return receipts |
| [AI conversation timeline batch export](ai-conversation-batch-export.md) | RevivalStack batch controls, native Bridge CLI, verified file checkpoints, discovered collections and coverage limits |
| [Playwright Extension browser migration design](designs/playwright-extension-browser-design.md) | Completed migration design and acceptance record for the Browser Bridge MCP and deterministic CLI lanes |
| [Browser email Workflow design](designs/browser-email-workflow-design.md) | Single unread-message source capture, sending, deterministic admission, send approval, and unknown-outcome invariants |
| [App-CLI application control extension design](archive/app-cli-email-extraction-design.md) | Implemented R3 public lifecycle, executor, observation and mail extraction; SparkClaw retains the browser host; production qualification pending |
| [Email management system and stages](designs/email-management-design.md) | Implementation contracts: cross-account topics, bounded intake, fixed membership, per-mail viewing and five acceptance stages |
| [Email management implementation](designs/email-management-implementation.md) | Runtime/API/UI changes, real-provider coverage, engineering evidence and outstanding release gates |
| [Safe rich email preview design](designs/email-safe-html-preview-design.md) | Proposed persisted, versioned and sandboxed rich-layout replacement with zero remote loads, one-time no-user cutover, legacy-preview removal, deletion semantics and latency gates |
| [Email pipeline optimization](designs/email-pipeline-optimization-design.md) | Proposed QQ/Gmail/Outlook network readers, managed Tampermonkey import, durable incremental sync, summaries and on-demand bodies |
| [Email timeline incremental sync](designs/email-timeline-incremental-sync-design.md) | Acceptance-gated true incrementality for QQ/Gmail/Outlook, dual watermarks, direct-local batch journal, one carry-forward retry, bounded overflow gaps, scheduler-free terminal warnings, and immediate Refresh |
| [Mail cross-round reuse](designs/email-cross-round-reuse.md) | Bounded owned-page/connection reuse, per-round identity checks, intake-proof freshness and cold/warm performance evidence |
| [Email notification wakeups](designs/email-notification-wakeup-design.md) | Accepted design, pending implementation: provider hints wake existing collection, 60-second periodic verification, independent observer lifetime, coalescing and recovery |
| [Network-native mail architecture v4](designs/email-network-native-architecture.md) | Proposed browser-session-only reorganization: exact push targets, learned native request templates with response proof, resident App-CLI control plane, narrowed locks and faster presentation-plane transport |
| [QQ Mail direct native send](designs/email-qq-direct-native-send.md) | Maintained `qq_sendmail_v1` template, in-page account check, private content transfer, response-decided result and `provider_rejected` proof; QQ is the anchor for Gmail and Outlook |
| [Document workflows](document-workflows.md) | Structured reads, bounded edits, enrichment, preservation, and format coverage |
| [Large document context](large-document-context-design.md) | Source-implemented context-derived budgets, structure-first retrieval, analysis-phase OCR, Office indexing and chapter summaries; deployment not established |
| [Unified document structure and evaluation evidence](designs/document-structure-and-evaluation-design.md) | Local implementation: structure-first reads at every supported size, explicit task coverage, opt-in internal evidence and on-demand offline export; owner acceptance pending, no in-program reviewer |
| [Document structure tree and layered expansion](designs/document-structure-tree-design.md) | Proposed, not implemented: one canonical structure tree per source, native-only division with physical-group fallback and no heading inference, breadth-first bounded outline with leads and on-demand container expansion |
| [External integrations](integrations.md) | LocalMind task MCP, Telegram, Weixin, speech transcription, and Infinimesh Info |
| [EzMcDonalds split integration](designs/ezmcd-split-integration-design.md) | R2 design: Mac credentials and wallet-only purchases; work2 selection with encrypted sessions, carts and quotes; quote refresh and preparation abort contracts |
| [EzMcDonalds implementation checkpoint](ezmcd-adapter-implementation.md) | Real selected-pickup G2 passed; encrypted session foundations and scoped checks; G1 v5 and product integration pending, purchasing disabled |
| [McDonald's ordering Workflow refactor](designs/mcd-ordering-workflow-refactor-design.md) | R4: one ordering capability and a nine-node deterministic Workflow with approval-form questions, defaults, best-discount selection, request-budget planning and end-of-order status check returning the pickup code; implemented in source, not deployed or qualified with a real order |
| [LocalMind Workflows](localmind-task-workflow-design.md) | Implemented explicit text delegation with read/write approval separation, bounded status-query completion, contextual query, and cancel |
| [WebChat voice input design](designs/webchat-voice-input-design.md) | Phase 1 stable capture loop and Phase 2 native record-time ASR, partial/final reconciliation, silence stop, and batch fallback design; LLM polish deferred to Phase 3 |
| [WebChat voice Phase 2 design](designs/webchat-voice-phase2-design.md) | Normative native record-time Qwen ASR transport, revisioned partial/final output, silence auto-stop, complete-WAV fallback, and acceptance gates |
| [JingSi LAN Web client connection](jingsi-lan-connection-design.md) | SparkClaw side implemented for one server-bound WebChat session, text send, and filtered realtime/catch-up message projection on a dedicated allowlisted LAN port; JingSi client work and physical validation remain pending |
| [ISCP Bridge](archive/iscp-bridge.md) | Current shared Bridge; LocalMind use is legacy, while JingSi use remains until its direct-LAN client and physical validation are complete |
| [Local SparkX–SparkClaw ISCP integration](archive/desktop-iscp-connection-design.md) | Historical text transport, renewal and Docker lab for the retired workbench endpoint |
| [ISCP capability expansion](archive/desktop-iscp-capability-expansion-design.md) | Retired workbench operation table, capability rollout and original UI acceptance |
| [Client-embedded Browser Controller over ISCP](designs/desktop-embedded-browser-controller-iscp-design.md) | Embedded Controller design and acceptance on the retired workbench transport |
| [ISCP business receipt retention](archive/iscp-receipt-retention.md) | Historical seven-day policy for the retired workbench domain journal |
| [Public Relay and node issuer design](archive/public-iscp-relay-node-issuer-design.md) | Historical node issuer and control-forwarder design |
| [Public ISCP execution record](archive/public-iscp-node-deployment.md) | Deployment and rollback evidence for the retired issuer and control forwarder |
| [Unified third-party ISCP MCP access](designs/unified-third-party-access-design.md) | Implemented local Route MCP runtime with separate ISCP pairing and SparkClaw MCP access tickets; production provisioning, external gateway validation, and LocalMind legacy removal remain pending; JingSi excluded |
| [Generic external MCP safeguards](designs/generic-mcp-safeguards-design.md) | Generic catalog filtering/classification plus bounded redacted results and approval persistence shared with the fixed LocalMind task adapter |
| [Per-owner connector activation](designs/connector-owner-runtime-design.md) | Accepted issue #13 design for owner-isolated settings, shared channel workers, cache coherence, drain semantics, and restart reconciliation |
| [WebChat](webchat.md) | Owner workbench responsibilities, API ownership, refresh model, and frontend verification |
| [Settings and integration configuration](designs/settings-integration-configuration-design.md) | Implemented settings directory and encrypted household multi-credential configuration for Info and outbound LocalMind MCP |

## Operations And Governance

| Document | Scope |
|---|---|
| [Model loading](model-loading.md) | Single-machine and multi-machine model-loading strategy and validation status |
| [Issue #15 deployment startup reliability](designs/issue-15-deployment-reliability-design.md) | Implemented state-backend, model reconciliation, configurable WebChat port, self-contained readiness, and finite systemd startup contract |
| [Issue #16 tool-policy approval](designs/issue-16-external-media-approval-design.md) | Implemented ToolDefinition/Policy boundary for external-MCP-AI workspace access without treating the local model as an external principal |
| [Issue #18 document operation contract](designs/issue-18-document-operation-contract-design.md) | Implemented canonical format-operation catalog, source-hash contract, and runtime-only provenance boundary |
| [Issue #20 god-file splits](designs/issue-20-god-file-split-design.md) | Implemented behavior-preserving panel, CSS, i18n, ToolHub test, and embedded PPTX package split |
| [Model baseline](../benchmarks/model_baseline.md) | Measured model endpoint evidence and operating limits |
| [Chat model comparison (2026-08-25)](../benchmarks/model_comparison_2026-08-25.md) | Production-shaped Fast/Deep quality, latency, residency, and promotion evidence for four local chat models |
| [Engineering baseline](engineering-baseline.md) | Non-negotiable implementation rules |
| [Refactoring playbook](refactor-playbook.md) | Periodic architecture review procedure |
| [Architecture refactoring plan](architecture-refactor-plan.md) | Proposed whole-project plan from the 2026-12-09 review: errors, redundancy, link-only transport, Postgres-only store, and phases |
| [Store](store.md) | Typed repositories, risk-tiered reliability, three backends, embedded PostgreSQL migrations, Runtime supervision, source layout, and verification; the shipped S0-S5 migration's durable rules live here and the stage plans live in Git history |
| [ASR runtime CI](designs/asr-runtime-ci-design.md) | Independent lightweight fake-model ASR dependency, protocol-test, cleanup, and CI contract |
| [Context assembly plan](designs/context-assembly-plan.md) | Proposed Phase 0–1 optimization of prompt assembly and tool-result composition |
| [Financial market data design](finance-market-data-design.md) | Proposed browser-session reuse, Tiantian/Eastmoney/Tonghuashun collection, OHLCV/NAV normalization, deterministic indicators, and qualification plan; not implemented |
| [Info aggregated result consumption](designs/info-aggregate-result-consumption-design.md) | Implemented typed, non-reaggregating consumption of Info `answer_context`, including citation, limitation, and Info-final browser-order contracts |
| [PPTX final-render visual quality gate](pptx-final-render-visual-qa-design.md) | Phase 1 shadow implementation of pinned LibreOffice/pypdfium2/configured-Fast changed-page review; automatic repair and sealed publication remain gated |
| [DOCX editing](docx-editing-optimization.md) | Current DOCX style verification, evidence binding, run preservation, coverage, target-aware decision projection, and eval contracts |
| [Observation compression redesign](designs/observation-compression-redesign.md) | Implemented uniform tool-result envelope, runtime evidence provisioning, and lossless compaction |
| [Deferred capabilities](deferred-email-calendar-knowledge.md) | Retired generic email prototypes, deferred email expansion, calendar, and workspace knowledge, plus reintroduction gates |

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
- Every English Markdown document has a Simplified Chinese mirror under
  `zh-cn/`, and both versions link to each other.
- Code, schemas, generated API types, and tests remain the executable authority.
  Documentation changes with the same patch whenever a public contract changes.

- [App-CLI implementation and acceptance](archive/app-cli-implementation-validation.md)
