# Email Management Implementation And Validation

> Language: English | [简体中文](../../zh-cn/docs/designs/email-management-implementation.md)

2026-09-09 analysis/UI increment is implemented in the worktree, not deployed. See [current scope and limitations](email-management-analysis-v2.md#8-implementation-and-validation-2026-09-09). Notification routing, manual sender rules, body-only models, localized presentations and drafts/new compose are wired; native replies/CC and complete Sent matter linking remain outstanding.

## On-demand receiving health (2026-10-21)

Each provider row's **Check connection** retains the existing login probe and
adds `sync_health` to its successful HTTP/ISCP response. Desktop and WebChat show
the result only in the existing action feedback; provider state, menus, layout
and background page loading remain unchanged. Login, browser cleanup and busy
errors retain priority. The header button still refreshes saved provider state.

The health query reads the active owner's mailbox and its discovery schedule.
`poll_through` advances on completed collection, including an empty mailbox;
message arrival, a successful login probe and repeated failed attempts do not
count as progress. Stalling means no progress for the maximum of 15 minutes,
three scheduled polling intervals, and one interval plus the actual discovery
timeout plus the scheduler tick. Current defaults give 15 minutes for ordinary
polling and 16 minutes for qualified five-minute quiet polling. Disabled intake,
paused jobs, unqualified providers and overflow confirmation have distinct
results instead of a stalled alarm.

The internal additive `intake_enabled_at` mailbox field grants initial/resume
time only when a binding is enabled; it preserves the historical timeline and
business data. Older records use the current binding's original discovery-job
creation time, or mailbox activation when no job exists. Checks never backfill
timestamps, renew deadlines, advance watermarks or start receiving work.

## Active Mail Reading Contract (2026-09-18)

### Structured content and user-clicked actions (2026-09-18)

The Remote product now generates persisted `structured-mail-v3` content during the existing MIME pass and
serves it only through the owner-authenticated `render-preview` endpoint. WebChat renders known semantic nodes
with React rather than sender HTML or an iframe. Remote images, styles, forms and active content are removed;
verified bounded CID PNG/JPEG/WebP may remain. Valid absolute HTTP(S) authentication, confirmation and
reference links become explicit actions with their actual hostname, but no request occurs until the user
clicks. Plain-only messages use the same escaped structured surface. `BodyText` remains internal evidence for
search and model analysis.

Regular MIME attachments are decoded from the verified original into owner-scoped local files during the same
parse pass. Their bytes never enter `BodyText`, model evidence, summaries or the structured-content artifact;
only download metadata is projected to WebChat. WebChat does not sniff or preview attachment content and serves
it only after an explicit click as an authenticated `application/octet-stream` download whose size and SHA-256
are rechecked. Bounded CID resources referenced by the message body remain part of structured body rendering,
not attachment previews. The current extraction bounds are 20 attachments, 25 MiB each and 100 MiB total;
exceeded or incomplete extraction remains an explicit source gap while the verified original stays retained.

The operator migration completed all eight retained current mails with zero failures, and the deployed rerun
reused all eight artifacts. Manual source cleanup retains a valid projection; whole-conversation deletion
removes its records and files. Gateway image
`de17b2ba8b085aa4b22c760535ec4167ee3f20f072669b7c242f97ae280f69c4` is healthy and WebChat image
`ead37ba2ae0de2a7d12a1270b266bd5fa167c4bb5badef0c8f602cd4dbe52fc1` returns HTTP 200. See the
[safe structured email content design and deployment evidence](email-safe-html-preview-design.md).

The managed Reader in the dedicated browser is the sole mail-reading source. List discovery, pagination, stable message identity and original bytes must be observed or replayed from authenticated provider network requests. DOM inspection, menu export and page-click navigation are not accepted as mail-source evidence; an upstream request change is handled by updating the affected provider adapter from a fresh dedicated-browser observation and rerunning qualification. A provider-owned UI action may initiate a separately authorized mutable effect only when the Reader binds it to the exact observed target and independently confirms the result from a fresh provider response.

There is one discovery lane, `recent_inbound`, and every discovery/page request carries `interval_start` and `interval_end`. Normal synchronization enumerates `[last_completed_fetch_time, fixed_current_time)`, with the deployment boundary as the first lower bound. Read/unread state is recorded as remote evidence only and never selects or excludes a message. Capturing and persisting an original is independent from mark-read: mark-read failure does not undo a successful capture or change the sync boundary. QQ mark-read is live-qualified and enabled by default for automatic QQ intake: after Store commits a complete source, the Reader invokes the exact observed message row and replays the qualified `/list/maillist` page until that same message reports `unread=0`; only then does Store record `read`. Missing targets, changed response shapes and timeouts remain `unknown`. Gmail and Outlook mark-read remain fail-closed pending equivalent live evidence. There is no `unread` lane or `inbox_unread` coverage.

The dedicated Browser Bridge native socket and Controller are healthy. A live speed run qualified QQ's network-only list and original capture twice; Outlook currently exposes no observed `ItemRows`/Inbox `ConversationRows` Worker templates, and Gmail exposes no current `/sync/u/<account>/i/bv` list request. Those two providers remain unqualified until their current network requests are observed and their adapters are updated. The failed discovery timings are not mail-fetch timings.

QQ redesign and empty-round validation, 2026-09-09: QQ's four frozen failed
targets now produce four complete native EML captures, with all manifest/file
hashes verified and four published read receipts. The current reader removes the
selected list row; identity now comes from agreeing active mail records attached
to the visible subject and body components, including detail/individual/read
state checks. The provider's opaque internal messageId is not treated as an RFC
header; authoritative headers come from the native EML. Current proof does not
claim QQ aggregate-conversation or complete historical-folder qualification.

A bounded page with no eligible targets now returns normal empty without export,
read effects or an empty-result retry. Partial discovery coverage and its cursor
remain explicit; missing evidence or unsupported rows cannot masquerade as empty.
Required interval checks remain, so read state never excludes a newly received
message. All219Controller tests, affected Go race,
provider contract and Go build pass. QQ is enabled for this trial; Gmail/Outlook
were already OFF when this redesign began and remain OFF.
Remote Gateway `b928286b715d` and WebChat `485c61c58f04` are healthy; Controller
is refreshed and Bridge remains1.0.22. The next live round returned zero targets,
zero captures and zero failures across the required scopes. All four prior
manifest hashes/mtimes stayed unchanged, CLI tasks returned to zero and the next
scan was queued for the normal20-minute completion-based idle interval.

Earlier live trial found Gmail's actual empty-result sentence and fixed manual
sync advancing a queued idle job plus PostgreSQL locale ordering at due deadlines
(migration0013). Its initial QQ capture failure is superseded by the four successful
captures above. Full historical coverage, export throughput, attachments in this
live batch and model-quality acceptance are not implied by these checks.

2026-09-08 worktree implementation. The owner authorized continuous work across
all five stages. This report distinguishes executable code, engineering evidence,
real-provider qualification and deployment. Following implementation, the owner
requested a remote rebuild of the current `main` worktree. On 2026-09-08 the full
remote product was rebuilt and the host Controller restarted: Gateway image
`65aaa141eab7`, WebChat `485c61c58f04`. Readiness confirms external models and
PostgreSQL; WebChat and the remote Fast model inventory return HTTP 200. The email
migration is present. Outlook receiving was enabled by the owner, temporarily paused
for the polling correction, then restored with its original progress.
These deployment checks do not satisfy the semantic or provider acceptance gates.

On 2026-09-09 the owner requested concurrent receiving across the three providers.
The remote product was rebuilt with Gateway `a7e8d41e6e8b` and the host Controller
restarted; WebChat remains `485c61c58f04`. Full Go checks, affected race tests,
isolated PostgreSQL Store tests, Controller 191, Bridge 41 and WebChat 100 tests pass.
A bounded live probe observed three simultaneous CLI daemons: Gmail and Outlook
passed; QQ returned `email_login_required`. This proves concurrent task execution,
not QQ readiness or complete three-provider mail ingestion. Intake switches were
not changed by the qualification; Outlook remains enabled.

## Implemented Flow

Automatic receiving now collects a bounded mailbox page in one browser task:
enumerate the network list for a fixed interval, persist its inventory, fetch each
proved original through the managed network adapter, and save MIME parts after
durable local source verification. Remote mark-read is a separate operation.
Return to the same list between mails. A page contains at most 50 proved messages;
virtual lists and incomplete conversations remain explicitly partial coverage.

The default idle interval is 20 minutes after the entire round completes. Page
scripts have a 30-minute budget; the single lane has a 95-minute outer budget
with three-minute leases renewed every minute. Transport failures retry after at
least 20 minutes (at most five attempts). Individual export failures retain the
unacknowledged page for the next normal round while other mailboxes proceed. A partial
attachment extraction with a saved original is a terminal browser result, keeping
its gap markers for local processing rather than endlessly downloading again.

QQ, Gmail and Outlook run concurrently; each mailbox processes pages and their
members serially. Automatic receiving starts only page jobs, superseding old
capture/mark-read/thread-sync queue entries on first page admission without
fabricating success or read state. Explicit single-mail workflows retain their
existing APIs. Encountered proved non-draft thread members are collected in the
current page; unresolved members/folders/pagination remain unqualified gaps.

Before opening a mail the local page checkpoint is durable. Gateway later verifies
and publishes individual sources before acknowledging that page. Missing acks
replay verified receipts; failed members are retained even after becoming read.
Checkpoints survive pause/re-enable for the same mailbox. Immutable source IDs
are shared across page retries and observations, avoiding repeated downloads. Actual account
and credential fences remain in every browser call. Model and parser jobs still
consume individual committed sources and preserve per-mail viewing receipts.

Only the returned checkpoint's original interval can advance progress. The lower
bound is the last completed fetch boundary (or deployment time on first sync),
and the upper bound is fixed before discovery. Unknown coverage, partial pages or
network errors cannot advance the completed boundary. No full-provider pagination
or real-mail speed qualification is claimed by the offline tests. Current switch
state and live limitations are recorded above. Observed inventories larger than
50 targets retain their remaining members across acknowledged sub-batches,
independent of remote read state.

Normalized representations and model input/output are immutable owner-scoped
artifacts. Candidate selection registers dependencies before model invocation;
input fingerprints, generations, assignment epochs and live leases reject stale
results. Model input is bounded to 48 KB with disclosed truncation. Mock model
responses cannot masquerade as semantic success. Model calls record the existing
Fast operation telemetry; there is no new model lane or cross-project contract.
Reply lookup and dependency registration share a newest-first 32-reference window;
the model receives an explicit gap while the complete source headers retain their
original order. Subject/content and counterparty retrieval exclude receiving-account
address noise before the final recent-conversation fallback.

Source summaries snapshot the durable WebChat `zh`/`en` preference when the job
executes and persist that language on the source-analysis artifact. Those raw
artifacts remain immutable. The conversation UI does not display them: it ensures
a separate per-mail presentation keyed by the current UI language for every loaded
message, including already-synchronized mail, and replaces it when the language
changes. Classification first applies
a strict verification marker plus nearby digit-bearing token rule. A match is
stored as a constrained `pattern` notification and bypasses classification,
summary and event-assignment model calls; ambiguous numeric mail still uses the
semantic path.

Assignments preserve established conversation IDs and membership. Later evidence
creates or clears versioned suspected-duplicate/pending-correction concerns;
durable reverse dependencies refresh summaries without moving members. Current
work coalesces; exhausted work can be explicitly retried. Failure remains visible
while originals stay accessible.

WebChat has a responsive native email dialog with source filters, backend search,
independent pages, pending mail, concern links, synchronization status and intake
settings. Only cards actually entering the viewport submit per-mail viewing IDs.
The owner-authenticated file endpoint accepts a mail ID and part ID, resolves a
committed manifest and verifies bytes. The older document-file endpoint blocks
email paths and aliases. Attachment content is downloaded instead of executing
HTML in the WebChat origin.

## Validation Evidence

- Full Gateway build, vet and tests pass; affected runtime/repository/HTTP packages
  also pass race checks. Controller passes all 183 tests; shell syntax and the
  70-document bilingual CI check pass.
- Memory, default File and isolated PostgreSQL exercise the same repository
  contract, including account switches, expired leases, concurrent claims,
  fixed membership, per-mail viewing, immediate summary staleness and fan-out.
- File fault injection covers rollback before persistence, unknown directory-fsync
  outcomes and exact command reconciliation, plus refresh recovery after restart.
- A synthetic File service test runs the actual planner/workers from discovery
  through source publication, parsing, summary and conversation. It checks that
  explicit remote mark-read follows durable capture and rejects foreign-owner,
  arbitrary-path and tampered-original downloads.
- A simulated-clock 30-minute model outage preserves sources, exhausts retries
  visibly and recovers after explicit retry. This is not a wall-clock soak result.
- A File restart regression discovers an already-read arrival after a partial
  historical interval's fixed upper bound while retaining that old cursor/boundary.
  Production runner contracts reject the retired unread lane and require a valid
  interval for every recent inbound scan.
- HTTP tests cover authentication, strict inputs, source/body search, independent
  pagination, historical viewing gaps, pending replay, concern links, unchanged
  membership, partial-source download and legacy path-alias rejection.
- WebChat: 32 test files / 100 tests, 576 bilingual keys, production build, and
  desktop 1280×720/mobile 390×844 fixture rendering. Real IntersectionObserver
  receipts acknowledge visible cards and omit the unloaded historical card.
- QQ recent discovery uses observed provider receipt time (`totime`) and bounded
  ordinary-folder rotation with a binding-scoped cursor. Inserted advertising rows
  prevent a strict-order completion claim; coverage remains partial. A real 24-hour
  batch returned five messages/five thread anchors; the next batch entered an
  ordinary folder and retained continuation. Limits are 100 folders, 2,000 metadata
  rows and 128 native scroll steps; a 175-message/four-batch regression passes.
- Gmail recent discovery uses the observed receipt field and the ordinary-mail
  scope, independent of unread labels. Historical interval probes with zero
  candidates do not qualify pagination, ordering or already-read coverage.
- Real Outlook pinned inventory distinguishes six global items and drafts;
  selected local and global non-draft members can be captured individually. The
  local reply's 14,656-byte original matches an independent native export exactly.
  Another global member outside Inbox yielded 5,534 bytes, but its sender differs
  from the current account: this qualifies an inbound member, not Sent export.
  These samples do not qualify all folders or recent-discovery throughput.

Capacity was measured on the Linux aarch64 development host with 10,000 synthetic
mails (9,000 captured), 900 conversations and 1,000 queued jobs; the File snapshot
was 35.6 MB. Each query category used 100 requests. These are Store measurements,
not browser/model throughput or a full HTTP/popup latency qualification.

| Backend | List/detail p95 | Conversation search p95 | Restart | Recovered claim | New admission |
|---|---:|---:|---:|---:|---:|
| File | 51.80 ms | 12.91 ms | 551 ms | 548 ms | 489 ms |
| PostgreSQL | 13.63 ms | 15.90 ms | 208 ms | 4 ms | 2 ms |

The measured query subset meets the one-second target. Overflow tests preserve
the prior boundary and all previously admitted records; the fixture seed itself
is excluded from throughput timing.

All source fixtures and test database schemas are isolated. No real email was
sent, no mailbox-wide historical import was performed, and no mock result is
counted as semantic qualification. The temporary Controller, credential bridge and
launcher were removed after the bounded live trials.

## Reproduce Engineering Checks

Run document-tool setup first, then the ordinary Gateway/WebChat gates in
[Development](../development.md). Focused commands from `services/gateway`:

```bash
go test ./internal/emailmanagement ./internal/emailautomation ./internal/gateway
go test -race ./internal/emailmanagement ./internal/emailautomation ./internal/store ./internal/gateway
SPARKCLAW_TEST_POSTGRES_DSN='<isolated-test-dsn>' go test ./internal/store
SPARKCLAW_TEST_EMAIL_CAPACITY=1 SPARKCLAW_TEST_POSTGRES_DSN='<isolated-test-dsn>' go test ./internal/store -run TestEmailManagementCapacityQualification -v
SPARKCLAW_TEST_EMAIL_MODEL_CONFIG='<reviewed-real-model-config>' go test ./internal/emailmanagement -run TestEmailManagementRealModelSmoke -v
```

The real-model smoke sends only synthetic correspondence, validates the production
JSON contract and records output for inspection. It skips unless explicitly
configured and is insufficient for the reviewed semantic corpus gate.

## Release Gates Still Requiring Evidence

The [stage-five thresholds](email-management-stage-5-acceptance.md) remain the
acceptance authority. Engineering pass results do not satisfy the three-run
100+20 reviewed assignment corpus, 100 individual/20 conversation summary review,
each provider's 10 new/5 already-read idle-discovery trials, or a 30-minute real
outage/overflow/UI latency soak. Complete recent-folder pagination and receipt-time
coverage must be qualified per provider; partial observations stay explicit and
retain the earlier boundary. Local Fast endpoints on ports 8000/8001 were not
available during the initial implementation session. The subsequent owner-requested
remote deployment reaches the Fast model inventory, but no real model quality pass
is claimed.
All three providers currently report partial recent coverage. QQ complete reply
enumeration, Gmail multi-reply export and actual Sent-member export still need
provider-specific live evidence. The current capture/commit flow does not require
mark-read; that operation is qualified independently per provider.

Account enablement requires the shared workspace/source paths and reviewed
provider/model configuration. Existing private capture files are
not silently bulk-imported by enabling the service.

## Analysis and Processing Increment (2026-09-09)

The [analysis-v2 design](email-management-analysis-v2.md#8-implementation-and-validation-2026-09-09)
records the current, undeployed worktree increment: purpose-based notification/interaction routing,
exact sender overrides, body-only evidence, language projections, verification expiry, fixed historical
memberships, durable drafts and sending/source reconciliation. Native editor observations remain
separate from actual Send qualification; no real Send was executed in this increment.

The 120-case real Fast classification baseline failed and is retained. General prompt corrections
passed the same frozen corpus on recheck; this is in-sample synthetic evidence, not production accuracy
or a replacement for the earlier assignment/summary/receiving gates. The model alias is not a pinned
checkpoint. See [metadata](../reports/evaluation/email-analysis-v2/qualification-metadata.json) and design section 8
for exact coverage and limits. Receiving timeliness remains explicitly deferred by the owner.

Current engineering checks include the full Go suite, build/vet, scoped race, real PostgreSQL Store,
118 frontend tests, 232 Controller tests and provider contract parity. The updated File capacity subset (10,000 mails / 900 matters / 1,000 jobs)
measured list/detail p95 94.82 ms and conversation-search p95 214.74 ms. This does not qualify end-to-end
UI or browser throughput. These implementation and test results do not deploy the increment or change
receiving switches.

## Analysis Increment Remote Deployment (2026-09-09)

The owner subsequently requested a remote rebuild. `npm run start:remote` deployed Gateway
`153bf1fc7a35` and WebChat `1a417cb3894a`, preserving data volumes. All five application services,
external/PostgreSQL readiness, WebChat HTTP 200 and refreshed host Controller smoke pass.
See [deployment evidence](email-management-analysis-v2.md#10-remote-deployment-2026-09-09).
Earlier undeployed statements describe the implementation checkpoint; native qualification limits
remain unchanged by deployment. No receiving settings were changed and no explicit mail was sent.

## Conversation Summary and Reply Experience (2026-09-17)

The selected interaction now opens as a chronological conversation: the visible message cards keep
sender, direction, time and a concise per-message summary, while per-message subject/address grids,
full source bodies and analysis controls are removed from the primary reading path. The conversation-level
AI Overview is absent. Original bodies, source downloads and management evidence remain available under
each message's secondary details. The integrated reply composer stays at the bottom of the detail pane
without covering the scrollable history.

Opening a conversation ensures a durable `mail` presentation for only the loaded message IDs in the
current SparkClaw language. This applies equally to historical mail already in PostgreSQL. Switching
`zh`/`en` changes the presentation identity, clears the prior-language text immediately and ignores late
results from the old language. Event-level `conversation` presentations remain suspended, so restoring
localized message summaries does not restore the removed Overview block or change source analysis,
classification, membership, viewing receipts or original mail data.

The owner first writes a reply intent. `POST /api/email/replies/polish` treats only that intent as an
instruction, treats up to 12 conversation messages as untrusted context, returns plain text only, and
persists the result as a native `reply` draft already bound to the selected inbound mail. The polished
body remains editable. After reviewing or changing it, one “Send reply” action uses the existing
versioned draft/send path directly; there is no second confirmation layer. Recipient, subject and reply
target are still derived and revalidated from the original mail rather than supplied by the model.

Validation covers the constrained model schema, editable reply binding, direct edited-body send, localized
historical-message summaries with original bodies in secondary details, desktop/mobile rendering, the
WebChat suite, production WebChat build, the
full Gateway Go suite, scoped race, build and vet. HTML-only mail parsed after this change excludes
non-rendered `head`, `style`, `script`, `noscript` and `template` content. The conversation renderer also
hides legacy CSS preambles already present in stored plain-text representations, so existing synchronized
mail gets the corrected presentation without being recaptured or rewritten.

The owner then authorized Remote deployment. The final Gateway image is
`sha256:e806d7768a2bc8560a56a6abf24a396d7693f0e73cbb546ee3ef3c61c659d4b2` and the final WebChat image is
`sha256:204e31d6fc27a13fb5dede96f4446869dd64339048436e08f2e180261b825b79`; external models and PostgreSQL
are ready, WebChat returns HTTP 200 and the container Controller smoke passes. The existing PostgreSQL
inventory remained 10 mails and 8 conversations. Live validation opened an old verification mail: its
current-language summary contained neither the credential nor the legacy CSS artifact, while the complete
source remained available under the collapsed details. Presentation input/output now redact explicit
verification tokens even when historical classification lacks a structured code, and bounded legacy CSS
preambles are excluded from model input without rewriting source evidence. A fresh browser tab reported no
console warnings or errors. QQ receiving remained enabled while Gmail and Outlook remained disabled.
Deployment sent no mail, performed no manual synchronization, deleted no data and changed no cross-project
contract; the already-enabled QQ periodic intake continued on its normal cadence.

### Conversation completeness, primary summaries and deletion

The current conversation surface no longer treats a provider thread identifier as proof that earlier mail
is missing. A standalone message therefore has no history banner. One conversation-level banner appears
only when an explicit reply source is unavailable or a proved multi-message provider thread reports pending,
partial or failed coverage; message cards do not repeat that notice.

The localized per-message summary is the primary reading surface. Its current prompt retains the source's
main request or facts and important dates, amounts and identifiers. When a one-time verification code is the
main content, the exact code remains in the summary; it is no longer replaced by a generic placeholder.
Legacy CSS preambles are still excluded from model input. The prompt-version change causes already-synced
mail to receive the corrected projection lazily in the selected SparkClaw language.

The message-level “clean up original” action is no longer shown in a conversation. `DELETE
/api/email/conversations/{conversation}` uses the displayed conversation version and an idempotency key,
rejects stale edits and drafts whose send outcome is active or unknown, tombstones and unlinks every member
original, then deletes the conversation, all member mail, drafts and frozen send snapshots, parsed bodies,
summaries, localized presentations, analysis artifacts, jobs and related records. The WebChat exposes this as
an inline destructive confirmation for the whole conversation and clears the selected detail after success.
Mailbox/date/all source-cleanup controls remain storage-management operations and do not replace conversation
deletion.

The owner authorized this increment for Remote deployment. `npm run deploy:remote` built and started Gateway
`sha256:0db7d582b5b2c63aba82b7160e3ad5eafac16ed5ab57910d63436d21aadaa7be` and WebChat
`sha256:9dc76b1df47f9f24f4b2e3e5b784f5aec7116ee2f834405e5c79a2d7cddc4e4d`. Gateway reports external-model
mode with PostgreSQL ready, WebChat returns HTTP 200, and the application services pass their health checks.
The production inventory remains 10 mails and 8 conversations. Full Gateway tests/build/vet, scoped race,
WebChat 154 tests and production build, the 721-key language check and 83-document mirror/link check passed.
Deployment did not send mail, trigger a manual synchronization or call the new deletion endpoint.

### Conversation address roles

The metadata immediately below the conversation title now identifies address roles explicitly. A
“Receiving email” row lists the loaded messages' `receiving_address` values and a separate “Sender email”
row lists their `from` values. The rows are vertically stacked instead of sharing one participant line;
multiple distinct addresses within either role are also rendered one per line. Address comparison is
case-insensitive for de-duplication while the first observed spelling is retained for display.

The owner authorized Remote deployment. Gateway remains
`sha256:0db7d582b5b2c63aba82b7160e3ad5eafac16ed5ab57910d63436d21aadaa7be`; WebChat is
`sha256:d8d11ddb69cc7d957e9290c46d4a5bcca013510a052fa8272592d7cb691b0960`. WebChat 154 tests, the
723-key language check, production build and diff check passed. Live inspection of a historical
verification-code conversation confirmed the two vertical rows and their stored addresses. WebChat
returned HTTP 200 and Remote external/PostgreSQL readiness passed. The inventory was 8 mails and 8
conversations after the owner's two earlier authorized conversation deletions. This deployment sent no
mail, triggered no manual synchronization, removed no additional data and changed no cross-project contract.

### Structured full-mail content

The user-visible full-mail view no longer returns sender HTML or renders it in an iframe. Gateway version
`structured-mail-v2` parses the MIME HTML into a closed semantic tree, removes scripts, styles, forms, URLs,
tracking pixels and unavailable remote images, and keeps supported text structure, lists, quotations, code,
tables and verified inline CID images. WebChat maps only those known nodes to React elements. Single-column
layout tables are flattened into ordinary reading sections, while real multi-column data tables remain
horizontally scrollable. The disclosure sits directly below the summary so the summary stays primary.

Remote migration rebuilt all 8 stored mails and a second pass reused all 8 artifacts. The deployed Gateway is
`sha256:08056e1767eed103b049b2bbe85b6c0e8b4256a3d745751d0c6dbdfbf0dbad15`; WebChat is
`sha256:56ce211ebe7d5eaf525331d8c5d4c3b43186be1faba2dacddcc0348a7e248268`. Live inspection of a historical
HTML mail confirmed a flat readable presentation with no iframe, raw sender styling or broken-image
placeholder. The migration and validation did not send or delete mail, trigger manual synchronization, or
change mailbox intake settings.

### User-clicked mail actions

`structured-mail-v3` restores useful authentication, confirmation, invitation and reference links without
restoring sender HTML or automatic remote loads. Gateway retains only absolute HTTP(S) destinations bounded
to 8 KiB, rejects URL credentials and control characters, preserves readable text when a destination is
rejected, and can reuse a remote image's bounded alt text as the label while still omitting the image. Plain
text HTTP(S) URLs are extracted into the same action node. WebChat revalidates every destination, displays the
actual hostname beside the sender label, and opens it only after an explicit click in a new tab with
`noopener noreferrer nofollow` and `referrerpolicy=no-referrer`.

Remote migration rebuilt all 8 retained mails and the deployed rerun reused all 8 with no failure. The eight
artifacts contain 1,086 nodes, including 52 validated HTTP(S) actions across 26 visible hostnames and zero
invalid URL. Live inspection of a historical invitation confirmed the coordinated action styling and security
attributes without clicking the authentication destination. Deployed images are Gateway
`sha256:de17b2ba8b085aa4b22c760535ec4167ee3f20f072669b7c242f97ae280f69c4` and WebChat
`sha256:ead37ba2ae0de2a7d12a1270b266bd5fa167c4bb5badef0c8f602cd4dbe52fc1`. No mail was sent,
deleted or manually synchronized and no receiving setting changed.
