# Changelog

> Language: English | [简体中文](zh-cn/CHANGELOG.md)

All notable project-level changes should be recorded here.

The project is pre-1.0. Breaking changes may occur, but they should be documented when they affect users, operators or contributors.

## [Unreleased]

### Changed

- The host browser is now the official Google Chrome stable package
  (159.0.8154.112) instead of Chrome for Testing. Existing profiles keep their
  sign-ins. Google Chrome ignores `--load-extension`, so the owner loads the Bridge
  and Automation Script folders once in `chrome://extensions`. See "Loading the
  extensions" in `docs/browser-runtime.md`.

### Fixed

- A JingSi task in the host browser no longer picks up a page that another conversation
  left open, which could submit what was typed there. Rejected, failed and canceled
  tasks close their pages.
- "The current page" named together with its address is one page, no longer two that the
  owner has to choose between. If the page is gone, the answer says so and asks for the
  address. An address in full-width brackets ends at the bracket.
- A random id or digest that happens to contain `2fa` is no longer taken for a
  two-factor prompt, which stopped browser tasks with a sign-in to-do on pages that
  need none.

### Added

- Picture of the page a JingSi task in the host browser ended on (`result_screenshot`,
  draft). See "Result screenshot" in `docs/jingsi-runtime-v1.md`.
- Browser placement for JingSi executions (`browser_placement`, InfiniCenter decision
  ProjectGroup-2/0061, proposed): browser tools can work in the built-in browser of the
  desktop that sent the message, never moving elsewhere; sign-ins come back as a typed
  to-do, and submitting to a website asks each time. The link contract's approval gains
  an optional `kind`. See "Browser placement" in `docs/jingsi-runtime-v1.md`.
- One round of a goal that JingSi keeps (`goal_run`) and the one-time handoff of the
  goals kept here (InfiniCenter decision 0055, proposed). See "Goal rounds" in
  `docs/jingsi-runtime-v1.md`.
- Optional copy of synchronized mail into the JingSi data zone
  (`jingsi_runtime_v1.mail_zone_file`, InfiniCenter decision 0055, proposed). See
  "Mail in the data zone" in `docs/jingsi-runtime-v1.md`.
- JingSi Runtime app-chain extension (InfiniCenter decision 0054, draft wire).
  A submit may carry a context package (recent messages, attachments, timezone)
  and declare the capabilities `delta`, `progress`, `approval` and
  `clarification`, which add streamed text, tool progress, approvals resolved
  through `POST /v1/execution-approvals:resolve`, and the terminal state
  `clarification_required`. JingSi runs no longer read or write history across
  tasks, and the retention sweep deletes their hidden sessions. Requests without
  the new fields are unchanged. JingSi runs are routed only to granted
  capabilities, answer in words what no granted capability serves (only a request
  whose point is an effect fails), report a missing grant or tool as
  `capability_not_granted` or `tool_unavailable`, read the submitted memory summary when routing,
  confirm notes without a memory tool, answer weather questions in words when no card tool is granted,
  and can use another assistant name (`jingsi_runtime_v1.assistant_name`). See
  `docs/jingsi-runtime-v1.md`.

- Architecture refactor (2026-12-09/10, [plan](docs/architecture-refactor-plan.md)):
  LocalMind and other MCP clients reach SparkClaw over the link layer. The
  console has a `service` device class, the link contract has the
  `mcp.dispatch` operation (allowed for `service` only, and `domain.call`
  methods now declare the device classes allowed to call them), and
  `link-helper mcp` / `mcp-join` / `mcp-redeem` serve a local stdio MCP
  endpoint. Telegram and WeChat share one channel-neutral dispatcher; one
  retention task prunes the ledger tables; the MCP manager validates profile
  tool contracts. The desktop main process records the errors it deliberately
  ignores in `<userData>/logs/desktop-diagnostics.log` (bounded, no request
  content).

- ISCP mail drafts can review and send only owned local files from SparkX's
  desktop workbench data, with version-bound names/sizes/hashes, encrypted file
  transfer and immutable upload
  bytes, a separate `files.read` permission and durable unknown-send fencing.
  The paired local App-CLI `.12` release is reproducible from its recorded patch.
  Production-default native background capture and permanent authorization
  deletion/restart qualification are recorded; actual mail-provider enablement
  still requires its own account/delivery evidence. ASR/TTS acceptance is deferred.

- A fully authenticated shared-local-backend path for ordinary Web and Electron
  workbenches: installation-provisioned desktop Clients, Owner-issued one-time
  Web Client credentials, one Gateway/PostgreSQL/workspace, authenticated
  invalidation SSE with bounded polling recovery, strict Owner isolation, and
  no workbench pairing listener on `18795`. A disposable PostgreSQL plus
  Docker-LAN qualification covers independent desktop/Web identities,
  bidirectional CRUD, files, sub-two-second refresh, and forged-local-source
  rejection; rebuilt ARM64 AppImage and DEB candidates independently pass
  authenticated HTTP/SSE/WebSocket package qualification. Production rollout
  and target-device microphone/HTTPS acceptance remain separate release gates.
- ISCP v0.2 managed Bridge operation: an `iscp-bridge enroll-ticket`
  subcommand that redeems a Cloud-issued pairing ticket v3 into a
  `mode: "managed"` enrollment bundle, a managed session layer in which the
  Bridge holds the Trust Grant and initiates toward the responder-only phone,
  and proactive grant auto-renewal plus Relay credential recovery gated on the
  Relay descriptor's advertised capabilities. The legacy externally-issued
  dual-grant enrollment contract is unchanged.
- Read-only phone home-screen projections `agent.activity.list.v1` and
  `agent.snapshot.get.v1` (capability `agent.snapshot` v1), aggregated from
  existing approval, run, and notification state with no new store entity.
- Native record-time WebChat speech transcription with revisioned Qwen3-ASR
  partials, an authoritative same-session final, browser-local silence stop
  modes (Off by default), and automatic complete-WAV batch recovery after any
  mid-recording realtime failure.
- A website-streamable installer and GB10 DGX Spark deployment entrypoint that
  safely clone/update the checkout, preserve an interactive secret prompt across
  `curl | bash`, prepare local configuration, download and warm the resident
  model group, start Gateway/Sandbox/WebChat, and verify readiness.
- Streamable HTTP MCP discovery and ToolHub registration for independent Happy
  Team task and personal bridge endpoints, plus a durable Happy supervised-plan
  approval inbox with live plan retry, editing, and remote-first reconciliation.
- Document OCR: an opt-in OvisOCR2 adapter (`internal/documentocr`, the
  `sparkclaw-ocr` compose service and `SPARKCLAW_OCR_*` settings) that recovers
  scanned PDF pages with bounded OCR, enriches image evidence, and degrades to
  disabled when unconfigured.
- LocalMind scoped workspace MCP integration: identity-pinned discovery,
  bounded catalog selection, namespaced `localmind.*` dynamic tools with
  redacted, size-bounded result projection; opt-in via environment-resolved
  URL/token settings.
- Managed inbound MCP/ISCP access: single-use hash-bound access tickets,
  durable peer bindings and idempotent conversation operations exposed over the
  encrypted ISCP bridge and an opt-in LAN `/mcp` endpoint, with owner-facing
  transport toggles and access-record deletion in WebChat.
- Passive ISCP collaboration notifications with a durable per-owner inbox and
  a global WebChat notification center.
- WeChat notification-binding QR login now opens inside the managed visible
  Chromium profile instead of the host default browser.
- An isolated diagnostic suite for the historical X11 browser surface host. A
  disposable Electron anchor and synthetic child now cover exact anchor
  identity, focus preservation, clipping, and host/anchor crash detach recovery
  on a process-owned Xvfb display, without the live Browser Bridge or production
  Chromium profile. The route remains retired from product implementation.
- A complete software-qualified Electron desktop candidate pinned to Electron
  `44.4.3`: sandboxed personal/task `WebContentsView` pages, exact task and
  generation ownership, owner-local single-use adapter credentials, managed
  provider/export scripts, scoped downloads and permissions, optional WebChat
  “My browsing / Task observation”, packaged Gateway HTTP/SSE/pairing/speech
  connectivity, and truthful crash recovery. ARM64 AppImage/DEB artifacts and
  checksums are produced and independently extracted/launched. Real provider
  login, target GPU/DPI/IME/audio/video, branded icon, clean-host operation, and
  production cutover remain owner release gates.
- Current-state architecture, deployment and development documentation.
- Chinese documentation mirror under `zh-cn/` for project docs.
- DGX Spark model-serving guidance and benchmark evidence.
- Open-source project files: license, contribution guide, security policy, support guide, code of conduct and GitHub templates.

### Removed

- Architecture refactor (2026-12-09/10): every device transport goes through
  the link layer, so the old ISCP Bridge stack (`/api/bridge/v1/*`), the
  LAN-direct `POST /mcp`, local ISCP pairing (`/api/iscp-pairing/*`,
  `settings.mcp.pairing.*`) and the pairing bootstrap `/api/pairing/*` are
  deleted; devices pair through the console only. `/api/clients` and the
  client list in WebChat Settings are deleted. HTTP routes no client used are
  deleted and now return 404: `/api/v1/executions*`, `/api/v1/installations`,
  `/chat`, `/api/tools/{name}/invoke`, `/api/profiles*`,
  `/api/message-history` and `/api/deliveries*`. The file state backend is
  removed: `state.backend` defaults to `postgres`, and a configuration naming
  `file` fails at startup. Also removed: the 27 old workflow revisions, the
  evaluator service, `tools/browser-surface-host`, `packages/tool-schema`,
  `packages/policy-engine`, configuration nobody read, and the old WeChat chat
  tables. Migrations 0028 (drop `weixin_chat_sessions`/`weixin_chat_messages`),
  0030 (drop `iscp_onboardings`) and 0031 (drop `pairing_codes`) run on
  upgrade; the schema goes from 27 to 31.

- The Embedding model lane (`sparkclaw-embedding`, port 8003) is retired.
  Intent routing has used one direct Fast decision since the Qwen4 switch, so
  nothing calls Embedding any more. The lane, its operations, the
  `SPARKCLAW_EMBEDDING_*` settings, the Compose services, the resident-service
  row and the WebChat Settings "Embed" row are removed. The Gateway and the
  SparkX/WebChat client must be released together: an older client still reads
  `model.embedding` from `/api/config`.

### Changed

- The link layer and the Gateway build against ISCP `v0.2.0-rc.2` (was
  `v0.2.0-rc.1`). A link frame now counts as received only after it
  authenticated: with rc.1 a frame that failed authentication used up its
  sequence number, and the genuine frame that followed was dropped as a
  duplicate with nothing reported to the device or the backend. A second copy
  of a frame the session already accepted is still dropped and the session is
  kept, and the debug log now names it as a duplicate. Apps that embed the
  link library (`services/link/mobile/linkmobile`) pick this up when they are
  rebuilt from this commit. Nothing changes on the wire.

- Follow-up to the Qwen4 switch. String length bounds no longer reach the
  decoder, where they removed line breaks and cut text at the first double
  quote; callers still check lengths. Whole-deck PPTX rewrites keep each
  shape's paragraphs, and slides whose text inherits its font size can be
  edited again when the line wrapping changes. Email, document-image and goal evidence limits follow the
  model window. McDonald's orders keep the food's name apart from its changes,
  goals that wait for an email read it from the owner's mail, and "next year"
  in a medicine's expiry date gets the right year. New gated real-model tests
  cover these paths ([results](docs/qwen4-model-adjustment.md)).

- Fixes from running photos, DOCX edits and PPTX visual review on a local Qwen4:
  quotes in a request no longer stall its first routing call, document edits can
  replace every occurrence, a DOCX run keeps all its replacements, PPTX visual
  review has defined verdicts, a visual repair that reorders shapes keeps its
  targets, and model calls no longer reuse a connection the server is closing
  ([results](docs/qwen4-model-adjustment.md)).

- Product deployment defaults moved to Qwen4. Local and Remote select
  `sparkclaw-product-qwen4-v1`, and the deployment check accepts only that
  profile. Local loads `Qwen/Qwen4-35B-A3B-FP8` on a digest-pinned ARM64
  image. Host serve scripts take the default checkpoint from the profile.
  `dual-light` keeps its Qwen3.6 checkpoint, image and capacity profile, which
  exported product values used to override. Local residency on Qwen4 has not
  been measured.
- Architecture refactor (2026-12-09/10), behavior visible to operators and
  clients: approvals from every entry point (HTTP, link, Telegram, WeChat)
  go through one decision service with the same checks; a chat that has no
  linked conversation decides no approvals. A run is recorded as blocked from
  a typed flag, no longer from answer text such as "无法完成". A run resumed
  after approval that is cancelled or blocked on login again keeps that
  state. Operator switches and McDonald's grants read the tool registry, so
  the workspace-files switch now also covers `pdf.*`, `text.*`, `document.*`,
  `images.*` and dynamic MCP tools. HTTP conversation delete and rename match
  the link layer (a running message blocks delete; empty titles are
  refused). The HTTP settings routes return the settings service's validation
  codes. Ledger retention windows: message receive and delivery records 30
  days, channel inbox updates 7 days, medicine operation receipts and
  evaluation runs 90 days (migration 0029 adds the receipt `created_at`).
  LocalMind tools outside its contract are disabled instead of rejecting the
  profile. `GET /readyz` no longer creates directories: startup creates them
  and readiness reports 503 when one is missing. Bearer authentication writes
  a client's last-seen time at most once a minute.

- Dependencies follow upstream within their current major versions: Go 1.27.4
  (Go 1.25 left upstream support) with refreshed `golang.org/x/*` and pgx 5.13;
  Node.js 26.13.1; Playwright Library/Core 1.65.1, Playwright MCP 0.0.85 and
  Playwright CLI 0.1.23 with the download/completion patches re-anchored; the
  fixed host Chromium 159.0.8154.6 (Playwright build 1255 on ARM64, Chrome for
  Testing on x86_64); Electron 44.11.3; Gotenberg 8.40.0 with LibreOffice
  26.8.2.2 and pypdfium2 5.15.2 for PPTX visual QA; and Alpine 3.24, nginx
  1.31, Debian 13 Node/distroless base images. The Gateway accepts only the new
  Desktop controller versions, so Gateway and Desktop must be released together.
  Breaking major upgrades (Electron 45, TypeScript 7, Vitest 5, lucide-react 1,
  jsdom 31, @electron/asar 4, Gotenberg 9, msoffcrypto-tool 6) and the ASR
  runtime packages inside the vLLM image are deferred.

- WebChat and the SparkX desktop client follow the updated Spark X design: a
  compact density pass across shared surfaces, a labelled New conversation entry,
  device-local conversation archiving, simplified message headers and a quieter
  welcome. The desktop draws its own title bar with inset macOS window controls
  and Back/Forward page history.
- The SparkX desktop title bar is divided by the sidebar column and shows the
  open conversation's title; sidebar rows follow Codex with fading titles that
  scroll once on hover, hover actions and a right-click menu; history fades at its scroll edges; the
  schedule page adds example requests; mail surfaces sit inset; and the window
  opens at 1250x800 instead of 1440x900. The built-in browser opens at 440px
  beside the conversation, keeps a dragged width only until restart, can be
  dragged back from widened mode, and shows its tabs in the title bar. The
  sidebar can be dragged to any width that leaves the conversation room, and
  hides when dragged on past its narrowest width; the browser edge likewise
  closes the browser past its narrowest width and widens it over the
  conversation past its widest; while the browser covers the conversation, a
  conversation tab left of the notification button switches between the two. A new
  conversation keeps its composer at the bottom.
- Downloaded SparkX desktops now unlock with one backend-issued
  `sparkclaw-connect-v1...` connection credential instead of a separate public
  backend JSON and device token. Linux first/recovery issuance and signed-in
  desktop device settings produce the bundle; main still validates CA,
  hostname, and pinned leaf fingerprint before transmitting the bearer.
- Accepted Electron's bundled Chromium as the sole desktop browser architecture,
  with native personal/task views and an Electron adapter preserving the existing
  Controller, Playwright MCP/CLI, task ownership, and fixed-script control model.
  The bilingual design now specifies script capability migration, new Session
  enrollment, background residency, and truthful crash recovery. External-window
  embedding, dedicated X servers, streaming, and alternative engines are retired
  design routes; the X11 suite in CI is diagnostic only. All software-only
  implementation stages are complete, but no deployed browser-runtime cutover
  has occurred.
- SparkClaw Chromium now starts with the Chromium-supported
  `--silent-debugger-extension-api` switch, so temporary Browser Bridge control
  no longer adds Chrome's debugger infobar above the page. Control remains
  scoped to the task-owned tab: closing that tab revokes its attachment and
  closes the connection when no task tabs remain, without closing Chromium or
  touching owner tabs.
- Browser Bridge background mail tasks now share one dedicated, unfocused task
  window and never place Task Tabs in an owner's active window. The first Task
  Tab is created inactive, while the dedicated window identity is persisted in
  extension session storage so Manifest V3 worker restarts reuse it instead of
  opening another window. Explicit focused handoff remains unchanged.
- QQ Mail collection now tolerates a transient initial-document replacement
  while its managed Reader becomes ready. Only the local, pre-query round reset
  is retried after origin and signed-in-route validation, so a healthy page can
  enter the 30-minute reuse pool without replaying provider requests. A restored
  signed-in `/home/index` route may also supply its same-origin session binding
  when the cached client does not issue another `/list/maillist` request; bounded
  stage-only diagnostics distinguish list contract failures without logging
  accounts, message data, URLs or provider responses.
- Credential-key migration now fails closed. Deployment and start preflight
  reject an existing SparkClaw PostgreSQL volume when the installation-local
  `data/memory/gateway-credentials.key` is missing, validate restored key file
  format and permissions, and Gateway verifies every persisted credential
  against the loaded key before readiness. `/readyz` now projects the Vault
  state. Notification-binding expiry no longer advances mutation and audit
  timestamps into the future.
- Scheduled-task creation now opens a focused requirement dialog from the
  original schedule-page create button and posts directly to `/api/schedules`.
  Gateway selects `schedule.manage#create` without generic intent routing and
  runs it in a hidden schedule context, so creation neither adds nor switches a
  workbench conversation. Guards, Workflow execution, audit, in-place results,
  and schedule refresh remain intact. The dialog closes after success and
  retains clarification input; typed edit/delete behavior is unchanged.
- Inbound external-AI MCP conversations are now isolated in hidden per-request
  sessions and omitted from WebChat. Terminal success, failure, cancellation,
  and revocation delete the request's session-scoped records while retaining
  the durable idempotent operation result and redacted lifecycle audit.

- JingSi Runtime v1 now always enforces the accepted decision 0034 effect
  vocabulary after real consumer allow/deny and restart proof. The default was
  enabled in a separate revision before removing the compatibility setting and
  environment variable; retired settings now fail configuration loading. Legacy
  admission cannot execute tools after retirement; drain old executions before
  upgrading. Grants and terminal reconciliation remain unchanged. Document
  preflight now checks authorization before format sniffing or registration can
  read a file, closing a read observed even when the final execution was denied.
- JingSi Runtime v1 operational bounds: the state directory is swept hourly
  under a new `jingsi_runtime_v1.retention_days` knob
  (`SPARKCLAW_JINGSI_RUNTIME_V1_RETENTION_DAYS`, default 30, `0` keeps every
  record, validated at load) that deletes terminal execution records and
  negative fences older than the window while never touching nonterminal
  work; Submit answers the retryable `runtime_unavailable` Problem
  (`retry_after_ms=5000`, no side effects) once more than 4 × `max_concurrent`
  executions are accepted but not running, so parked goroutines are bounded;
  every action answers `runtime_unavailable` until the Gateway has bound the
  provider lifecycle, so no execution runs under an uncancellable context;
  and the provider now logs bearer rejections (count only), idempotency
  conflicts, persist failures, queue rejections and terminal outcomes through
  `slog` without the goal, Memory Context, summary or bearer.
- JingSi Runtime v1 grant projection: the scope prefixes, adapter identity and
  approval-policy enum live in one leaf package (`internal/jingsiscope`) with a
  single fail-closed parser shared by tool exposure and the run budget; a
  projection that does not parse closes the run (no tools, no tool calls).
  `data_scope` and `network_scope` are now enforced at the tool-exposure
  boundary by mapping each effect a tool declares to the token JingSi must have
  granted (`external.*` to `network_scope`, `workspace.*`/`local.read`/
  `local.write` to `data_scope`); tools with no or unmapped effects are hidden
  from every JingSi execution, and the table is documented in
  `docs/jingsi-runtime-v1.md`. `budget.max_output_bytes` is no longer projected
  into the run (the provider alone bounds the result summary). Executions now
  report the attachments they delivered as opaque versioned `artifact_refs`
  with one `artifact.available` event per reference before the terminal event.
- Decisions closed from the sixth review: opening an email provider's login
  browser now requires the provider to be enabled first (login no longer flips
  the enable switch, and the WebChat login button follows the toggle); runs a
  previous Gateway process left in `executing` are marked `failed` at startup
  with audit `run.interrupted_by_restart` instead of reporting executing
  forever, and the LocalMind task design no longer claims polling resumes
  across restarts; a non-loopback `gateway.bind` without pairing or an API
  token logs a startup warning; the inert `model.fast.mtp`/`model.deep.mtp`
  fields, the never-produced `ModelCall.fallback`/`error_note` fields (Postgres
  migration `0011` drops the column) and their WebChat types were removed; the
  JingSi Runtime request key is documented as bound to the authenticated caller
  (the contract forbids cross-space reuse) and result summaries as capped at
  64 KiB inside the contract's 131072-byte response bound; ASR is documented as
  outside the model capacity contract. CI runs the central JingSi contract gate
  when an `INFINICENTER_TOKEN` secret grants read access to the hub.
- Store and Gateway telemetry: `GET /metrics` now derives its message, run,
  model call, tool call and episode summary totals from bounded Store
  aggregate reads (`CountVisibleMessages`, `CountVisibleRuns`,
  `ModelCallStats`, `CountToolCalls`, `CountEpisodeSummaries`, implemented on
  the memory, file and PostgreSQL backends) instead of listing every record
  on each scrape. Exported metric names and values are unchanged.
- Approvals carry `arguments_immutable`, projected from the new
  `ToolDefinition.ArgumentsImmutable` flag (set for `email.send`); the
  executor fingerprint check, the `409` from `POST /api/approvals/{id}/modify`,
  and the WebChat edit affordance all read the flag instead of matching the
  tool name. Postgres migration `0010` adds the column; approvals persisted
  before the upgrade report the flag as `false` while the server still rejects
  modification.
- Email automation: the Gateway provider registry is generated from the
  Controller registry (`provider_scripts.json`, regenerated with
  `npm run sync:provider-contract --prefix tools/browser-controller`); the Go
  copies of login URLs and allowed origins, which had drifted and were never
  used, are gone. Provider script failures are classified through the shared
  `app.ToolErrorEmail*` codes; QQ Mail's `body_too_large` now reports
  `email_invalid_input` instead of `email_provider_unavailable`.
- Integration settings: the credential-check API never returned the documented
  `checking` state (it was overwritten before any response), so the state table
  drops it; WebChat keeps rendering its own in-flight label. Browser control
  still reports `checking` while a validation is running.
- Sealed PPTX candidates no longer accumulate in the artifact store. The
  candidate bytes and manifest are discarded right after an approved
  publication's completed status is durable (audited as
  `document.pptx.candidate_discarded`), and the hourly retention coordinator
  sweeps `pptx/sealed/` objects older than the 24h approval TTL in bounded
  pages (audited as `document.pptx.candidate_expired`). The artifact store
  interface gained a bounded `List(prefix, startAfter, limit)`; the
  filesystem and S3 backends implement it and unimplemented backends return
  an explicit error, so the sweep logs and skips rather than silently
  doing nothing.
- Store: the in-memory and File backends keep their per-session tool-call and
  episode ordering by binary-search insertion and rebuild it with one sort per
  session on load, so Gateway startup on the default File backend no longer
  slows down quadratically with session length (1.37 s to 7 ms per session at
  4000 tool calls and 4000 episodes). The recent-history ordering contract is
  unchanged.
- Configuration: `SPARKCLAW_MODEL_MODE` and the JSON `model.mock` field are
  retired; both had been inert since the capacity contract landed because the
  selected capacity profile's `mock` flag is the only source of mock routing.
  Setting either now fails config load with a message pointing at
  `model.capacity_profile` / `SPARKCLAW_MODEL_CAPACITY_PROFILE`. The variable
  was removed from compose, the env profiles, the deployment validator, CI,
  `run-eval.sh` (which now derives `SPARKCLAW_EXPECT_REAL_MODELS` from the
  capacity profile), and `local-dev-env.sh`.
- Configuration: `OPENAI_API_KEY` is a real config knob (`ModelConfig.APIKey`,
  environment only) attached by the model router on every request instead of
  being read from the process environment per request; a non-mock lane whose
  base URL points at a remote host while the key is empty is logged as a
  startup warning.
- Configuration: the gateway binary no longer carries a build-machine path to
  `configs/model.profiles.json`; `model.capacity_catalog` resolves relative to
  the config file and the built-in default relative to the working directory,
  with `SPARKCLAW_MODEL_CAPACITY_CATALOG` as the explicit override.
- Configuration: `docker/compose.yaml` falls back to the documented 20000 ms
  `SPARKCLAW_BROWSER_EXTENSION_CONNECT_TIMEOUT_MS` (was 15000); a contract test
  now pins the Go defaults against `configs/sparkclaw.default.json`,
  `docker/env/sparkclaw.product.env`, and the compose fallbacks, including the
  product profile's deliberate 200000-byte stage evidence budget.
- Deployment: `docker compose` now requires an explicit
  `SPARKCLAW_MODEL_CAPACITY_PROFILE` (the previous `mock` default silently
  routed every model call to the mock router when the deploy scripts were
  bypassed), the vLLM capacity entrypoint refuses profiles flagged `mock`,
  `SPARKCLAW_PAIRING_REQUIRED` defaults to `true` in compose, and the
  duplicate `dgx-spark-local` capacity profile was removed.
- Managed browser windows (WeChat QR login) are handed to the owner after
  opening; the Playwright bridge opens tabs in the background, so the page was
  previously created but never shown.
- PPTX final-render visual QA re-reviews the whole authorized slide selection
  after every repair attempt (a blocking issue on a slide without a repair
  could previously disappear before sealing), reports a missing Python runtime
  as renderer unavailability instead of an evidence-integrity failure (so the
  shadow phase no longer aborts governed mutations), and records
  `pptx_render_repair_exhausted` when the repair budget ends.
- PPTX final-render visual QA verifies the renderer stack it attests to: the
  Gotenberg, LibreOffice, and pypdfium2 pins are configuration
  (`SPARKCLAW_PPTX_VISUAL_QA_{GOTENBERG,LIBREOFFICE,PDFIUM}_VERSION`, defaults
  unchanged and checked against the Compose and document-runtime pins by test),
  the sealed manifest records the configured values, and a running Gotenberg
  or pypdfium2 whose version differs from the pin fails preparation with
  `pptx_render_stack_mismatch` in every phase. A Fast assessment that omits a
  required fact review is reported as `pptx_render_model_invalid` instead of
  `pptx_render_model_unavailable`.
- Email automation: provider script timeouts and invalid-output codes map to
  `email_script_timeout` / `email_script_invalid_output` instead of
  `email_provider_unavailable`; `/api/email` errors carry `code` and
  `retryable`; store failures return a bounded message; controller calls are
  bounded by the script budget. The inert `adapters.emailAutomation.scriptDir`
  setting and `SPARKCLAW_EMAIL_SCRIPT_DIR` were removed.
- Integration settings: a failed operator or household activation can be
  retried from the settings panel, and a failed credential write no longer
  leaves the in-memory credential list corrupted.
- JingSi Runtime v1 routes share the gateway rate limiter, an execution whose
  running state cannot be persisted becomes an explicit `failed` outcome, and
  the central-contract gate in `internal/contracttest` skips (or reads
  `SPARKCLAW_JINGSI_CONTRACT_MANIFEST`) instead of failing every fresh clone.
- LocalMind grounding replaces the final answer only for runs of the explicit
  LocalMind workflows and no longer scans the complete session tool-call
  history on every routed message; a malformed JingSi `max_tool_calls` budget
  now fails closed in the step loop as it already did in tool exposure.
- Browser controller: `browser_lane_unavailable` and
  `browser_controller_stopping` are mapped explicitly, deadline-less
  controller calls get a five-minute backstop, and CI now runs the browser
  bridge test suite. The Bridge native host and the Controller Unix sockets
  are now created owner-only (bound under a `0077` umask and set to `0600`
  before readiness) instead of being tightened after the listener was already
  accepting connections.
  bridge test suite.
- Browser runtime, seventh pass: Playwright tab-list and snapshot parsing is
  pinned to a golden recorded from the pinned MCP/CLI packages (the fakes had
  invented shapes); the Bridge tracks the tab groups it created in
  `chrome.storage.session` and stale cleanup closes only those (an owner group
  titled "SparkClaw task" was previously emptied), which adds the `storage`
  permission and new artifact checksums; a failed relay handshake now closes
  its socket; Gateway shutdown and session release no longer wait behind an
  in-flight controller call (a release deferred behind one returns
  `browser_busy` and completes in the background); `tools.browserAutomation.provider`
  must be `playwright-extension` and `adapters.browserAutomation.startupTimeoutMs`
  (now the session-acquire wait, 500 to 30000 ms) is validated; the unread
  `require_visible_environment` argument, the never-emitted `tabs.select` /
  `page.reload` controller operations, and the `browser_click` requirement were
  removed; the browser control status reports `cli` / `cli_version`; the
  Controller-to-Gateway error codes live in one shared table.
- The experimental JingSi LAN presentation routes moved under one
  `/api/jingsi/v0/` prefix (`POST /api/jingsi/v0/messages/stream`,
  `GET /api/jingsi/v0/client-events{,/head,/stream}`, and the phone-facing
  readiness probe is now `GET /api/jingsi/v0/readyz`). The gateway itself now
  rejects non-private peers and non-private browser origins on these routes,
  and the LAN port is configurable via `SPARKCLAW_JINGSI_LAN_PORT`
  (default `18793`).
- The Qwen3-ASR image now runs one SparkClaw-owned batch/realtime runtime,
  serializes all model calls on one owner thread, and completes a first-inference
  warm-up before advertising readiness. Gateway exposes realtime only through
  an authenticated, single-use WebSocket ticket and shares admission capacity
  with batch transcription.
- Boot startup now bounds each Docker/NVIDIA readiness probe, detects stale
  installed systemd units in doctor, and includes Qwen3-ASR in the atomic
  single-Fast resident group and Gateway runtime by default, with a fixed ASR
  KV cache budget that avoids negative utilization-based cache estimates.
- Deployment startup now aligns the product template on PostgreSQL without
  migrating legacy file snapshots, retains healthy/current model groups while
  atomically recovering degraded groups, offers an explicit force-refresh flag,
  owns the WebChat host port through one validated setting, embeds readiness in
  the vLLM image with best-effort tmpfs markers, and bounds boot reconciliation
  with a four-hour oneshot systemd unit.
- Managed Weixin QR-login Chromium windows now use independent per-binding
  locks and a fixed 10-minute sliding lease. A 30-second janitor retries failed
  expiry cleanup, graceful shutdown releases every tracked window before the
  browser adapter closes, and unrelated owners no longer serialize behind
  another window's browser round trips.
- Connector activation is now owner-isolated inside one household Gateway:
  startup restores every owner's persisted setting into a write-through cache,
  one shared worker per channel uses owner gates, one owner's opt-out cannot
  stop another's runtime, admitted replies drain while undispatched input
  pauses, and preload failure prevents Gateway listen. `/api/config` now reports
  the real static bootstrap default in `operator_enabled`.
- Unified consumer-scoped evidence projections across document decisions,
  document/browser model stages, and finalization with lineage/coverage audit;
  added normalized document operation candidates, one bounded PPTX semantic
  repair with ephemeral layout/preservation preflight before approval, PDF
  claim coverage, browser transition evidence, repeated-action blocking, and
  deterministic visible-presentation equivalence.
- The default `npm start` and installer paths now use the PostgreSQL-backed
  product runtime, start and wait for PostgreSQL before Gateway, and no longer
  apply the former file-backed `minimal` override.
- Model-serving health checks and joint startup now allow bounded multi-hour
  cold downloads instead of failing after the previous short readiness window.
- Advanced `document.edit` to revision 6 for XLSX: typed bounded sheet evidence,
  evidence-bound workbook/cell/row/sheet edits, prefix-only `update_row`, six
  explicit operation-selection boundaries, and fail-closed OOXML package
  verification now protect every generated copy.
- Replaced old planning, audit and handoff documents with current maintainable docs.
- Consolidated intent routing, messaging/scheduling, browser, document,
  integration and WebChat documentation into six current component guides plus
  one documentation index; removed 29 completed or superseded document pairs.
- Excluded runtime skill packages from the bilingual documentation mirror because skills evolve independently.

- `GET /readyz` resident-service status now reads only the newest model call
  per lane through the new bounded `RunRepository.LatestModelCallsByLane`
  (Postgres `DISTINCT ON` plus schema migration `0009`, which adds a
  `(lane, started_at DESC, id DESC)` index on `model_calls`) instead of
  loading every persisted model call on each five-second WebChat poll.

### Validated

- Qwen3-ASR candidate cold readiness and first-request warm-up, batch output
  parity, a genuine 4.439-second partial/final stream, a record-paced 60-second
  stream below the 5-second backpressure bound, and realtime/batch capacity
  exclusion and release; desktop/mobile fake-microphone passes also verified
  the AudioWorklet-to-draft path without a healthy-path batch request.
- Gateway build/test/vet, WebChat tests/build, bilingual documentation checks,
  doctor, and 47 isolated mock/file golden evals for evidence projection changes.
- PostgreSQL product-start Compose selection and readiness.
- WebChat production build.
- Gateway skill registry test.
- Docker Compose config validation.
- `scripts/doctor.sh`.
- Markdown link and language-switch checks.
