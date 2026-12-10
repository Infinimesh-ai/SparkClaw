# Desktop browser findings and retained follow-up — 2026-10-23

> Language: English | [简体中文](../../zh-cn/docs/reports/desktop-browser-follow-up-2026-10-23.md)

## Desktop follow-up — 2026-10-27, 12:41 Asia/Shanghai

The final original-desktop connection recheck passed after manual unlock. An initial
HTTP 503 disappeared after one normal retry; device refresh, the 121-item mail list
and return to the original Owner workbench succeeded. The running helper used the
original profile, and seven identity/configuration files matched the pre-upgrade
baseline. No restart, new authorization, identity switch, message read/send or deploy.
The initial 503 cause is unproved. See [card 17](../archive/email-diagnostics-and-change-control.md)
and [evidence](evidence/s5-desktop-recheck-2026-10-27.json).

This closes the locked-Mac item below. QQ body validation, Outlook extra LF and
QQ/Outlook independent Sent originals remain open; the full mail matrix is not passed.
The following 2026-10-26 counters are historical observations, not a fresh inventory.

## Current S5 checkpoint — 2026-10-26, 12:39 UTC

Deployment and scoped acceptance are complete; the full mail matrix is **not** passed.
Gateway `adaca175d` (main repair `d97cfcf1`) is healthy; Controller/Mac remain
`0f46702a`, App-CLI `.41` is unchanged. Actual loaded bytes, original configuration,
real PostgreSQL manual-call persistence and eight isolated artifact fault cases passed.
Native Linux read-only diagnosis/owner isolation/zero resend passed in card 14.
The explicit two-round cleanup removed 155 unknown tasks, 703 events, 388 bound files
and two PG unknown draft/snapshot rows. Final state is unknown 0 / send 48 /
draft-snapshot 103 / devices 10, with unrelated retained data exact. No automatic GC.

| Item | Current result / remaining boundary |
|---|---|
| QQ→Outlook | Two new API requests, zero dispatch. First lacked qualified Sent-baseline account evidence; a later normal collection proved matching account identity. Second stopped at `.41` draft body validation: 106 expected / 109 observed. Negative task/journal proof retained. Further repair requires crossing the no-`.41`-change boundary; no third attempt. |
| Recipient body preservation | Both existing originals reanalysed exactly once; old source/parse evidence preserved, new displayed bodies equal complete decoded native originals. Gmail approved content/attachment passes. |
| Outlook extra LF | Still one extra terminal LF in the native original compared with approved content. Its source stage is unproved. |
| Independent Sent originals | Gmail native Sent original/header/body/attachment verified. Its HTTP 500 exposed the generic manual FK bug, now independently fixed/deployed/verified. QQ/Outlook remain unavailable/unverified. |
| Collection unknowns | Authorized current rows deleted; final count zero. The Gmail collection failure's underlying request/stage remains unproved. Cleanup does not establish a fix. |
| Final desktop connection recheck | Earlier original UI/body/browser/quit-relaunch checks passed. The final post-maintenance check is pending because the Mac is locked; manual unlock requested. |
| Fault acceptance scope | Exact Gateway artifact passes rejection/first-ACK/restart/unknown and attribution/evidence fault cases with synthetic Controller/provider. Actual provider rejection, real `.41` ledger/Browser Host, desktop recorder and PostgreSQL lease fault injection are not claimed. |
| Historical work | 381 missing terminal rows, retained CI failures and D05/D09 remain separate. The retained first semantic-index startup timeout is not silently marked repaired. |

All temporary acceptance credentials were revoked, denied with 401 and removed.
Original actual send totals remain QQ 0 / Outlook 1 / Gmail 1. No repeated sends of
cases 2/3, automatic unknown resend, UI/public-code/scheduling change or push.
See [cards 14–16](../archive/email-diagnostics-and-change-control.md),
[goal state](../archive/application-runtime-stabilization-plan.md) and
[redacted final evidence](evidence/s5-business-acceptance-2026-10-26.json).
**All earlier sections below are historical checkpoints; their old no-mail/unknown,
Linux-reader, resource and activation states do not override this checkpoint.**

## S5 deployed; original connection and UI acceptance passed — 2026-10-26

Current SparkClaw `0f46702a` and unchanged App-CLI `.41` are deployed; Mac installation,
Reader import, loaded-service checks and supported read-only diagnostics passed. The
original connection was restored by an independently deployed native issuer capacity
repair and an explicitly authorized one-time cleanup. The owner rejected automatic
expiry/GC: only the aggregate seal/open/SQL 4 MiB and 1,024-record limits were removed;
wire/request limits, identity, UI, public codes and scheduling remain unchanged.

The exact ISCP `22da89f` base plus the narrow verified patch produced native issuer
`a866beae…b383f`. Normal maintenance stopped/restarted only issuer; Gateway, Controller,
Executor and browser PIDs stayed unchanged. One transaction removed 865 Records and
865 Parents across two active devices, retaining their latest record; eight nonactive
rows were untouched. Current devices, invitations, profile and identity configuration
were retained. See [change card 13](../archive/email-diagnostics-and-change-control.md) and
[redacted issuer evidence](evidence/issuer-capacity-cleanup-s5-2026-10-26.json).

- Normal `getApp` restored the original selected Mac profile connection. Existing mail
  entry/list, retained acceptance-message detail and expanded body passed. Reading one
  old message changed unviewed from 118 to 117; this is a normal application-state
  change, not a claim that UI acceptance had zero effects. No reply, reanalysis, draft
  or send was performed.
- The personal browser opened the public Apple page. The 462 px panel, wide/restore,
  new-tab/close and back to `about:blank` passed.
- At 08:40 UTC normal quit left zero application processes. Original main device,
  invitation, workbench/connection/profile and identity-configuration hashes matched;
  only five credential/Relay journal files changed during normal recovery. Generation
  stayed 548 during cleanup and reached 550 after normal recovery, with zero pending
  pins. Installed-helper `-check` exited 0 without changing its 17 profile files.
  Normal relaunch reloaded 121 mail-list entries and returned to the Owner workbench.
- The final post-mail preservation comparison at approximately 08:41 UTC passed:
  all nine protected sections stayed exact, including 47 send / 154 unknown / one
  overlapping unknown-send, 200 task rows, 1,003 events, 101 draft/send-snapshot rows
  and 10 devices. No unknown task or send change was added after issuer maintenance.
  The pre-issuer-maintenance snapshot already contained these 154 unknown tasks. The one new
  QQ uncertain `collect_page` occurred at 08:08:56 UTC, before maintenance, with
  `EMAIL_NETWORK_LIST_UNQUALIFIED`, null dispatch/token and five events. All original
  send/153 unknown rows remain exact; the additional collection row is protected and
  is not retried. Its underlying cause is unproved and it is not a new send.

No live provider-rejection/first-ACK-failure injection or real sending was performed.
S4 Linux ledger access still reports `incomplete` without opening the ledger. No push
or App-CLI `.41` change occurred. The history below, including the old connection
blocker, full-export/memory prerequisites, `2396381e` candidate and send approvals,
remains historical. Current no-real-mail constraints and focused preservation take
precedence; section 13 replaces the blocked acceptance state in section 12. Remaining
mail-delivery/body/Sent-original cases are not closed by these UI checks.

## Deferred work list — 2026-10-26

The owner requested an inventory now and handling later. This update only records
the remaining work; it does not resume deployment, installation, live acceptance
or mail. The facts below come from the last acceptance checkpoint, **2026-10-24
04:21 Asia/Shanghai**, not a new live check today. BR-01 through BR-05 retain their
existing native acceptance passes; BR-06 and the follow-up release remain open.

| Pending item | Evidence and boundary | Completion condition |
| --- | --- | --- |
| First QQ→Outlook send | Actual sends remain zero. The old version stopped before dispatch because its Sent-entry target was missing. `.41` contains a readiness-wait repair that has not passed live acceptance. | After deployment, health and account checks, send the originally approved message once and verify arrival, body and original attachment bytes. |
| Reader whitespace preservation | The old presentation loses leading/trailing whitespace. `.41` implements plaintext preservation and explicit reanalysis, but is not live. | Reanalyse the two existing recipient originals, compare displayed text with original bytes, retain old representations/files and test the existing UI interactions. |
| Extra terminal LF in the Outlook original | The already-sent original has one more LF than the approved body. Its originating stage is unproved; strict body equality remains failed. | Locate the stage and retain its evidence. Do not trim, rewrite the original or resend this message to remove the failure. |
| Independent Sent originals | Two messages have send receipts and recipient Inbox originals. Independent Sent-original acceptance is incomplete. Gmail has a normal typed tool implementation; QQ and Outlook retain documented entry/capability limitations. | Verify the Gmail Sent original first. Retain QQ/Outlook limitations pending a normal authorized path; a send receipt is not an independent original. |
| Background collection failures | The last complete protected set was113; a later compact observation found116. Three additions are one Gmail and two QQ uncertain collect_page results, all without send dispatch. Exact network causes are unproved; an earlier Outlook extension-unavailable record is also retained. | Read genuine current state and correlate task, native request and failure stage. Protect every added row; do not treat collection failures as sends or automatically replay them. |
| Missing historical task rows | The last complete comparison found381 old terminal rows absent:380 completed collection tasks and one cancelled watch, with no protected send/unknown overlap. Deletion cause is unproved. | Preserve the full differences and investigate the deletion path and retention policy. Do not silently restore/delete data or claim proven garbage collection. |
| `.41` rollout and final Mac acceptance | The pinned candidate is built/staged but not activated/installed. Remote saved-data replay passed; local complete receive failed before decoding at its memory precheck. No new complete running baseline has been acquired. | Complete local receive, a genuine current full baseline and full difference review before controlled cutover, health handoff, Mac installation and existing-UI regression. |
| Retained CI failures | Compose error-priority, Electron sandbox/startup and Gateway temporary-directory cleanup failures remain recorded. Targeted candidate passes do not close these historical failures. | Revisit the original runs against pinned source and document each result; do not rewrite failed runs as green. |

**Last environmental blockers:** the Mac was locked. After stopping four completed
test containers, available memory was about3.70GB, below the4GiB required for the
2GiB local working minimum plus2GiB reserve. The rule reserving at least half of
available memory also remains. These are historical readings; recheck desktop
access and memory before resuming.

**Resume order:** recheck environment and running versions → receive the identical
saved response locally → acquire a genuinely current complete baseline and review
every difference → controlled `.41` deployment and health/account verification →
Mac installation and UI acceptance → verify the two existing messages and Gmail
Sent original → first QQ send with arrival/attachment acceptance → remove temporary
acceptance permissions and archive results. Background collection, historical row
loss and CI issues remain separate work items; delivery alone does not close them.

**Preserve on continuation:** existing pages, menus, layouts and interactions;
all failures and original data; actual send counts QQ0/Outlook1/Gmail1. Keep the
approved ordinary progress-report bodies and attachments; never resend cases2/3.
The candidate remains SparkClaw `2396381e62f208a1503e13841b9b12bbdb5053ff` and
App-CLI `bcc55506cc933f981668e3b2d1ed1eba1bf4c6a3`; later documentation commits on
floating main are not a substitute release pin. Deployment, local receive and new
inventory gates were checked closed in this documentation pass. No automatic
resume or background mail was scheduled.


Latest checkpoint (20:21 UTC): BR-01 through BR-05 retain their passed native acceptance. Candidate `.41` remains unactivated and uninstalled. Its corrected remote saved-data replay passed, but the local receive has not started decoding because the unchanged memory reserve leaves less than the 2 GiB minimum working budget. Four completed test containers belonging to this task were stopped without deleting containers, volumes or evidence; the other 18 containers were not changed. Available memory remains about 3.70 GB. The Mac is still locked, and the owner has been asked to unlock it and free approximately 1 GB by closing idle applications. All execution gates stay closed. Actual sends remain QQ 0, Outlook 1, Gmail 1; the two sent messages will not be resent.

## Implementation and live acceptance update

The owner subsequently authorized a combined implementation, preserving the original
UI, followed by real-machine acceptance. Product revision `cf1b8100` is now installed
on the Mac and deployed to work2. Test-only capacity correction `36240150` does not
change the deployed binary. The original investigation below remains a historical
checkpoint; its “all open” statements are not the current status.

| ID | Current result | Evidence and remaining boundary |
| --- | --- | --- |
| BR-01 | Adaptive display implemented; native layout acceptance passed. | Both active and released task pages fill the panel. Local revisions reject stale actions before dispatch. Actual original renderer/native-view qualification covers 48 existing layout cases plus 12 leased/released cases, narrow panels, 1×/1.5× zoom, occlusion and page identity. Installed main UI shows the real Apple page at 240 px, normal split width and full browser width. |
| BR-02 | Requested title/body reading succeeds on the deployed version. | The former workflow navigated twice. Same-target reads now reuse the live binding and do not navigate again or silently rebind. Real work2 comparison changes `acquire → navigate → navigate → read → release` into `acquire → navigate → read → release`; title/body and final business completion pass. The exact older request `5748f181…` is not fully reproducible, so duplicate navigation is not claimed as its sole proven cause. |
| BR-03 | Explicit verified revocation reason and existing login UI passed. | A bounded issuer authorization check preserves the typed signed revocation signal across reconnect/restart. Ordinary disconnection and generic 401/403 do not manufacture revocation. Existing credential form/history remain; Reconnect is disabled for revoked authorization. |
| BR-04 | Real in-flight revocation passed using a disposable identity. | Installed helper/UI hashes and product source match. One live read had executed but its result remained in flight. Revocation clears the active lease/page, fences the old result, rejects the old binding and returns business 401. Restart remains revoked. Already-read content cannot be undone. |
| BR-05 | Native navigation diagnosis implemented and verified. | The original example.com log contains `ERR_NAME_NOT_RESOLVED`; it is an environmental DNS failure whose reason was lost. Bounded native error codes and command deadlines now remain distinct from true fencing. Installed UI reports `browser dns resolution failed` for a controlled `.invalid` domain; Apple success is independently verified. |
| BR-06 | Two `.39` messages were sent once and captured in the recipient Inbox; the QQ route and strict acceptance gaps remain open. | All nine earlier requests had zero dispatches. In `.39`, QQ fails before dispatch on a missing Sent-entry click target. Outlook→Gmail and Gmail→QQ each have one actual send and independently captured receiver originals plus exact attachment bytes. Gmail→QQ preserves the full approved original body; Outlook→Gmail has one additional terminal LF in the native original. Independent Sent originals and MessageView whitespace preservation remain unfinished. Original UI and historical failures are retained. |

The optional capacity fixture previously put 10,000 mails and related records in
one transaction despite production admission allowing only 100 per command.
Bounded 100-mail fixture transactions retain all 10,000 mails, 9,000 captured mails,
900 conversations, 1,000 queued jobs, original assertions and the 60-second limit.
Mac and Linux PostgreSQL list/detail P95 were 34.85 ms and 13.38 ms. Original failed
runs remain recorded rather than being replaced with successful logs.

The installed application matches 296 package entries; the stopped cutover preserved
6 existing profiles and 97 tables exactly. Work2 preserves 41 business tables,
77 original draft/send snapshots and 106 historical unknown records. The first
strict cutover comparison failed on three periodic discovery jobs advancing through
normal restart states; field-level classification and the original failed receipt
are retained. No historical send was retried. Revocation acceptance leaves all six
QA identities revoked and all four original invitation records exactly unchanged.

The approved mail matrix used normal progress-report bodies with unchanged tiny
synthetic text attachments: QQ → Outlook, Outlook → Gmail, Gmail → QQ, once each.
Formal HTTPS object upload and saved draft attachment metadata passed, but native
attachment upload, sender Sent proof, receiver arrival, Inbox/Spam classification,
automatic intake and received-file SHA checks were not reached. This is not Mac
ISCP local-file upload acceptance. The owner already approved these three actual deliveries. Because all original
attempts are confirmed not dispatched, that authorization remains valid for the
same exact approved messages after repair, with at most one actual dispatch each.
Use fresh internal execution IDs while preserving the original failed records;
never replay an uncertain send or broaden the recipient/content scope.

App-CLI `7371628` fixes Chromium plaintext editors whose empty-line `<div><br></div>`
structure was double-counted by `innerText`. The reader recognizes only the exact
native plaintext shape, preserves empty/trailing lines and all text bytes, and
keeps the original strict body digest comparison. Other rich markup retains the
existing fallback. It does not modify the editor or trim mismatches away. The
old live logs lack per-field hashes, so the original three failures cannot be
attributed solely to this cause; the isolated reproduction and fix are verified.
Frozen release `.37` is App-CLI `91c3a160`, consumed by SparkClaw `29097af7`.
The minimal work2 cutover completed healthy at 10:43:47 UTC. Gateway binary
`cf1b8100`, Gateway/WebChat containers, browser PID, managed components and the
installed Mac application stay unchanged. All 41 tables, 83 draft/send snapshots
and 108 existing unknown records pass preservation checks.
Runtime 581 tests pass (2 pre-existing skips), Python 90 pass, and Controller
469/469 cases run with no skips across the initial 356 passes and a 113-case
rerun after missing Chromium OS dependencies were installed. That environmental
failure remains retained. All three frozen subject/body/attachment combinations
reach the actual send adapter's pre-dispatch gate in an isolated Chromium fixture;
no dispatch is released. This is preparation, not provider delivery acceptance.

The first `.37` continuation stopped at QQ `EMAIL_REPLY_EDITOR_UNVERIFIED`,
before field filling or attachment upload. Its receipt has `effect=0`,
`attempted=false` and `confirmed=false`; two observed clicks do not establish
which editor guard failed. The failed runner was closed and its QA identity
revoked (old token 401), preserving all 83 old draft/send records and adding two.
The independently continued Outlook case also has proven zero dispatches and
fails `EMAIL_DRAFT_FIELDS_UNVERIFIED` on the body alone: expected length 106,
actual 109. Its actual hash equals the earlier synthetic `innerText` failure,
which proves the same wrong readback text, not the live DOM shape or fallback
branch. All 85 preceding draft/send payload hashes and 108 unknown records remain exact;
two Outlook records bring the observed draft/send total to 87. The original
message content and attachment bytes stay unchanged. Gmail was continued only
under its original authorization; neither failed case was silently replayed.

The Gmail continuation passes body preparation but fails
`EMAIL_ATTACHMENT_UPLOAD_UNVERIFIED`, again with `effect=0`, `attempted=false`
and `confirmed=false`. The existing logs do not identify the exact attachment
readiness guard, so this does not establish complete provider attachment upload.
All preceding 87 draft/send payload hashes and 108 unknown records remain exact. Both
continuation entry points are closed; the QA identity was revoked at 11:15:08 UTC,
the old token returned 401, and local credentials were deleted. None of the three
approved original messages has yet been dispatched. The final full inventory proves
all original 83 draft/send rows unchanged and provides full-row fingerprints for
the current 89 rows; later per-case 85/87 checks used payload hashes, not all columns.

Privacy-bounded editor, body and attachment diagnostics are integrated locally in
App-CLI `dad885dd` (including `902e3cb` and `6a9b546`). Fixed guard/error enums,
bounded structure and counts identify future failures; strict account, ownership,
body and attachment checks remain intact. The last attachment readiness result
survives the unchanged 20-second wait. Optional structure logs retain a bounded
first context or a minimal record when the 16 KB limit is exceeded. That source
risk does not establish why the prior live Gmail diagnostic was absent.
Runtime 602 tests pass (2 existing skips), Python 90 and 24 focused checks pass.
Final isolated QQ/editor Chromium qualification passes 12 cases; the preceding
`6a9b546` passes 9 cases through the actual pinned MCP wrapper, including full
synthetic file transfer and a real 20-second rejection. No live page or email is
used by these fixtures. Reader assets remain exact. The paired `.38` release is
frozen at App-CLI `aa93070b` and integrated in SparkClaw `58c347b5`. Two independent
builds produce four byte-identical artifacts; 236 affected Controller cases,
526 desktop tests, 3 projection tests and 11 paired-release checks pass without
skips. Reader/preload, native provisioning, desktop, WebChat and production Go
remain unchanged. The third cutover is healthy at 12:10:35 UTC, preserving
41 tables, 89 draft/send rows and all 108 historical unknown rows. The Gateway
binary remains `cf1b8100`; Mac, WebChat and browser components remain exact.
None of these diagnostic checks proves a live root cause or closes the three
mail blockers.

The first `.38` cutover stopped before activation when Gateway shutdown cancelled
an in-flight Gmail `collect_page` task. Its local capture effect became transiently
uncertain, raising the observed count to 109. After restoring `.37`, the existing
mail client reconciled the same local task to completed; no manual replay or
resolution occurred. The original 108 unknown rows remain exact. This is not a
mail dispatch and is not added to the permanent unknown baseline. The failed
cutover is retained; subsequent attempts first wait for a short stable idle window.
The second attempt passes the frozen database/ledger checks and starts `.38`, but
rolls back because one operation-receipt file changed. Authenticated decryption
then proves that exact file is the mutable `events.pull` / `event-subscription`
state, including a matching cursor scope and derived filename. All other 85,454
original receipts are exact and none are missing. Only this proved subscription
file is allowed to advance in the recovery attempt; the initial strict failure
and successful `.37` rollback remain recorded. The third attempt passes with
this exact exception. The live-mail preflight then identifies a harness-only
JSON hashing difference (`ensure_ascii`): recomputing all 108 current full rows
with the original algorithm matches every protected hash. It stops before QA
creation or draft/send; the original baseline is retained.

A read-only preflight before the `.37` deployment found one additional Outlook
`collect_page` / `PROVIDER_SCRIPT_FAILED` uncertain record at 10:21:52 UTC.
The original 106 unknown records remain exact; the complete protection baseline
was 107. A second pre-stage Outlook collection failure at 10:28:17 UTC raised
it to 108 and correctly blocked the first staging attempt. The original failure
and the independently reviewed protection appendix remain retained; the resumed
stage and final cutover preserve all 108 records. Each new record is a local collection operation, not `send` or
`prepare_draft`, and predates any `.37` deployment. It is retained, not resolved
or replayed, and must not be described as a new send-unknown outcome.

The two Outlook collection failures remain a separate retained diagnostic gap.
The available ledger only preserves `PROVIDER_SCRIPT_FAILED`; the mail handler
replaces uncoded errors and loses their original class and phase. Nine nearby
successful discovery rounds were empty and captured no originals, so they prove
recovery of discovery only. The receive modules are unchanged in `.37`; do not
claim the send-body repair fixes collection or that empty rounds qualify delivery.
The `.38` runtime adds bounded phase/exception diagnostics for future failures
without exposing message content or changing unknown/retry semantics; it does not
retroactively identify those two earlier causes.

The `.38` QQ and Outlook attempts again prove zero dispatches, now with a
specific shared cause: each editor contains six direct style-only DIV lines,
alternating text and empty-line BR placeholders. The attribute guard selects
`innerText`, producing 109 characters instead of the approved 106. Both live
structures and fallback reasons are captured; original CSS values are not.
App-CLI `2a7b87c` accepts this flat style-only shape only after visible/plain-text
style checks on the body root and each line. Exact digest verification remains.
An independent pinned Chromium wrapper passes 16 cases, including preservation
of the DOM, focus and selection, and rejection of hidden/generated content.
This is a local candidate, not a live repair qualification.

Before Gmail staging, a new QQ `collect_page` failure raised the retained unknown
count from 108 to 109. Its full row proves a local collection operation with no
send dispatch; the prior 108 unknown rows and all 93 current draft/send rows are
exact. The safe diagnostic records a handler Error after about 20 seconds, but
contains no task ID or specific timeout code; this alone does not prove a timeout.
The stopped runner was closed and its QA revoked (old token 401, credential
removed). Gmail was untouched, and its separately reviewed continuation protects
all 109 unknown rows and all 93 draft/send rows. Old failures are not replayed.

The independent `.38` Gmail continuation also conclusively stopped before
dispatch (`EMAIL_ATTACHMENT_UPLOAD_UNVERIFIED`, effect 0). Its exact guard is
`row_count`: zero recognized rows for one expected attachment, with an already
captured File manifest and no pending upload. The live structure contains a
visible `.dL` card with the matching `.vI` filename and enabled remove control,
but the adapter requires an `.aQH` ancestor. The original file input has been
replaced. This proves a recognition gap, not completed delivery. The journal
reader initially failed because default `journalctl -o json` emitted null for a
large MESSAGE; `--all` recovered the original diagnostic. That harness failure
and all old receipts are retained. Full lifecycle classification proves zero
actual sends across all nine `.36`/`.37`/`.38` requests. The Gmail QA is revoked
(token 401, credentials deleted), both continuation entries are closed, and
all 109 unknown rows plus the preceding 93 draft/send rows remain exact; the
current draft/send inventory contains 95 rows.

App-CLI `80bdd51` separately fixes a confirmed reader error-mapping defect:
numeric DOMException codes previously became a generic provider script failure.
The adapter now uses the existing fixed read-failure code and preserves only safe
TimeoutError/AbortError names. It neither retries nor changes timeouts or Reader
assets. Targeted tests pass 29 cases, and the integrated body/error check passes
19. This does not prove that the earlier live collection failures were timeouts.

The functional `.39` release is frozen and pushed in both repositories: App-CLI
`8308d99f535597504ca9a903caad3e9eed78d1f9`, consumed by SparkClaw
`9eab082c32dbf8abf2b120247af8f5f107a563c8`. The combined product source is
`c1ef60d50e84d6b7799df9b9912cd20cf4d20989`; generated bindings, version preparation
and freeze are separate commits. Besides the style-only body repair and safe
reader error mapping, Gmail now recognizes the observed completed card without
requiring an `.aQH` ancestor. It preserves ownership, exact filename/remove
controls, captured File bytes and the original composer/input context even after
that input is detached. Independent pinned-wrapper checks pass 16 body cases and
9 attachment cases with zero send clicks; the live `.38` failures remain evidence.

Linux Runtime passes 630 cases with the same two pre-existing skips. Python passes
all 90 tests against the installed final wheel; affected Controller and optional
Chromium checks pass 236 with no skips, paired-release checks pass 11, and projection
regressions pass 3. The Runtime snapshot differs from final freeze only in release
metadata. Four outputs from independent builds at `SOURCE_DATE_EPOCH=1792760234`
are byte-identical, and all 87 packaged Runtime files match their frozen source
hashes. The paired manifest SHA-256 is
`a8c2acebfa2bdc35ab6b0faff62a0b319209af0150ec3c1f4cf19063c87ee011`; Runtime digest is
`dd1c55fb6173f3bfba4b7cb00119599bb2810d207d5f0fa4a6948eb454c7d44e`.
All five mail assets and four consumer projections remain byte-identical, retaining
TM `5.5.0.19` and the Reader's actual fixed source `da62e873…`. Native/Desktop,
WebChat, Gateway Go and runtime/host/ledger protocols remain unchanged. The initial
Python missing-project failures, offline editable-install dependency failure and
host contract-check missing dependency are retained beside their successful bounded
reruns; no product assertion was relaxed to produce a pass.

The pre-deployment historical preservation check failed on 106 missing completed
executor rows. Their intersections with all 109 protected unknown rows and all
54 protected send task IDs are both zero. The retained old snapshots contain only
status and digest for those tasks, so their original command, timestamps and
individual GC eligibility cannot be reconstructed. Existing terminal-row retention
can explain a possible mechanism, but does not prove GC caused these 106 deletions.
One qualification state file, one execution control file and three provider-settings
row fingerprints also changed; old raw contents are unavailable, so exact earlier
field changes remain unproved. The observation spans multiple stores and is not
an atomic snapshot. This remains a historical preservation failure, not a pass.

At 13:02:05 UTC, the root review accepted the fresh observed baseline for preparing
the repair while retaining those historical limits: 95 full draft/send records,
109 exact unknown rows, all 54 protected send task IDs and 10 original device rows,
with mailbox identities and aliases unchanged. That acceptance adds no protection
exception and does not itself authorize activation. After producer stop and drain,
current raw tables, workspace/control files, ledger, drafts and unknown rows must
remain exact through switching; only the previously authenticated single
event-subscription receipt may advance after admission.

The `.39` stage completed, but the 13:11:13 UTC gate stopped before calling cutover:
the original 109 unknown rows remain exact and a new QQ `collect_page` uncertain
record raises the observed count to 110. It ran from 13:08:32 to 13:08:54 UTC and
records `PROVIDER_SCRIPT_FAILED` with a local mutation, not a mail-send operation.
No service was stopped, the live checkout/Gateway/browser stayed unchanged, and
there was no retry or baseline rewrite. This checkpoint therefore establishes
neither a healthy `.39` deployment nor actual mail success. All nine previous API
requests still have zero actual dispatches; Sent, receiver originals and received
attachment SHA acceptance remain open. The redacted receipt below indexes the
freeze, historical review, fresh-baseline acceptance and stopped-stage evidence.

Following that retained stop, root approved `unknown-appendix-01.root.json` at
13:18:40 UTC to add only the exact new QQ collection row to the protection set,
109 → 110. The row was neither replayed, resolved nor deleted; strict protection
checks and the original baseline were not relaxed. The single resumed cutover
completed healthy at 13:22:29 UTC, followed by a fresh handoff at 13:23:04 UTC.
Root independently verified all 95 full draft/send rows, 110 unknown rows,
54 protected send task IDs and 10 device rows. Raw stopped-state snapshots of
all 41 tables were exact before admission, and the post-start strict check passed.
Exactly one previously authenticated `events.pull` subscription receipt changed
under its existing exception. The source/release pins above apply; Gateway binary
`cf1b8100`, original Gateway container, browser PID, Reader/TM19, UI and installed
Mac remain unchanged.

A new retention sidecar records 27,086 executor rows with metadata for future
preservation analysis. It cannot reconstruct the earlier 106 missing rows or prove
their GC cause; that historical failure remains open. The fresh redacted handoff
SHA-256 is `e15f7d9caaa0eaad92bffafe688a6ca8c01d79c2c5d584c0ec89344dc586941a`,
and the private full handoff SHA-256 is
`283be3809e1d3e9357f2651b09a66972d0c5d79db95ca44816926eb74eb457d0`.
Root subsequently released execution of the same original three approved messages.
No new mail result is available at this checkpoint: a healthy runtime and a send
release do not establish dispatch, independent Sent evidence, receiver arrival or
received attachment integrity.

The `.39` live run submitted each approved case once. QQ→Outlook failed before
provider dispatch: the existing Controller event identifies `phase=click`,
`command=click`, `reason=process_exit_target_missing` during the Sent baseline.
This narrows the generic extension error to a missing click target, but does not
yet prove delayed hydration rather than a selector change. Its complete negative
journal/response/snapshot/task proof establishes zero dispatches.

Outlook→Gmail and Gmail→QQ each returned a durable sent result, independently
reviewed against the exact response, snapshot, task and journal. Each message was
automatically captured in the recipient Inbox, with native RFC822 provenance,
expected sender/recipient and the sole attachment's original and downloaded-part
SHA-256 verified. Neither successful message will be resent. Gmail→QQ also passes
the complete approved original body. Outlook→Gmail differs only by one terminal
U+000A after CRLF normalization (107 versus 106 code points). Its base64 plain MIME
payload already ends with two CRLFs; the Reader preserved native bytes. This proves
the difference predates Gateway parsing, not which provider/transport step added it.
The strict body result remains failed. MessageView normalizes to 105 code points
for both messages because the existing MIME parser trims surrounding whitespace;
this is a distinct product defect, not loss from the retained original.

Both independent stored Sent-original counts remain zero. The current formal
Reader/capture path filters those targets; a send receipt or local send_snapshot
cannot substitute for native Sent capture. Consequently the original strict
whole-route collector remains incomplete, despite proven Inbox delivery and
attachment integrity. Work continues on the QQ entry readiness/target path, plain
body preservation and observed exact-target Sent reads. QA was revoked at 13:37:04
UTC (200, then token 401), credentials deleted and all local/remote entries closed.
The 13:38:04 UTC handoff preserves the original 95 full draft records, 110 full
unknown rows, 54 prior send IDs and 10 device rows, with exactly six new draft/
snapshot records and three send tasks: totals 101/110/57/10. No new unknown or
uncertain-send replay occurred. The original approved QQ message remains unsent.

The [redacted combined receipt](evidence/desktop-browser-six-fixes-2026-10-23.json) indexes the immutable local evidence. During the installed conversation-switch check, the helper was replaced and released task pages disappeared. Existing session-fence code clears those pages; Grant timing supports renewal as the trigger, but no continuous transport log establishes the initiating event. Chat history remained. Do not count this cross-reconnect check as retained-page acceptance; the separate same-connection native fixture passes 20 switches. This retention boundary remains recorded for follow-up.

Remote CI run `39937253127` passes Docs, Gateway, Gateway race, WebChat and ASR. Desktop unit tests, native LAN host and paired-release steps also pass. Overall CI remains red: Compose error-precedence and Electron anchor sandbox setup match the prior baseline; the separate phase-one Electron exits before readiness with discarded stderr, so its exact cause is unproved. These are retained limits, not a full-green CI claim.

The later `.37` run `39939779045` retains those three failures and adds one
Gateway test cleanup failure: `TestSessionMessageAdmissionRejectsConcurrentSubmission`
cannot remove a nonempty temporary execution directory. That test and production
Go source are unchanged from the prior passing run; this log alone does not prove
the cause. Docs, Gateway race, WebChat and ASR pass. Retain the new failure as well;
the earlier Linux 75-package pass does not make this later CI run green.

## Combined mail repair `.40`: cutover aborted before activation

AppCLI `529d14fd` and SparkClaw `08b14c4a` are pushed. The candidate adds bounded QQ Sent-entry readiness, preserves plain MIME whitespace, permits explicit reanalysis of existing legacy captures, and provides internal exact-ID Gmail Sent capture. A complete normal typed Sent-selector entry is still being implemented; internal capability alone is not live Sent-original acceptance.

The release passes Linux build/vet and 75 Go packages, Runtime 650 tests (two original skips), Python 90, Controller 236, Desktop 526 and three projection checks. Four paired artifacts reproduce byte-for-byte. Eleven paired installer checks pass on macOS Python 3.12; the Linux Python 3.11.2 `tarfile.extractall(filter=...)` compatibility failure is retained, not reported as a passing Linux check. The Mac candidate only changes packaged managed Reader assets and the corresponding archive integrity value; it is built but not installed while the Mac is locked.

One read-only preflight at 14:42 UTC stopped before stage/cutover. All 101 draft/send rows, 57 send task identities, 10 device records and the prior 110 unknown rows remain exact; two additional `.39` QQ `collect_page` unknown rows were observed. Both are local capture operations with no released dispatch. Their time windows contain explicit `TimeoutError`/`email_network_read_failed` handler events, but those logs lack task IDs and native request stages, so the precise network cause remains unproved. Full rows, raw logs and the original STOP are retained. They must be reviewed and protected individually before proceeding; no unknown is replayed, deleted or silently treated as success.

The two successful `.39` messages will never be resent. Only the original approved QQ message remains eligible for its first actual dispatch. The receiver originals will be reanalyzed explicitly after deployment, preserving originals and old representations. The Outlook extra terminal LF already present in the native original remains a separate strict-content mismatch.

After individual review, an exact appendix added only those two collection rows to protection, retaining the original failed preflight. Stage passed at 14:58:46 UTC. Cutover attempt 01 stopped during the frozen business comparison at 15:02 UTC, before switching source or activating components. The original `.39` services were restored and checked healthy at 15:04:17 UTC. All deployment entry points are closed; no mail was sent or reanalyzed by `.40`.

The five differing business rows have distinct causes. Two discovery jobs advance the existing `post_activity_recheck` flag. Two mailbox differences result from inconsistent zero-time normalization in the comparison scripts; their actual field changes are already permitted runtime progress. One sync-history row is a real product defect: periodic commits omit the command identity when admitting discovered mail, so the owner plus an empty key repeatedly selects and overwrites the same sync-history row. The actual frozen row ID matches that calculation. A minimal command-identity propagation fix is being qualified; old history is not rewritten or deleted.

The complete frozen audit preserves all 101 draft/send rows, 57 send tasks, 112 unknown rows, 3,310 workspace files and two control files. All 86,357 prior receipts exist; only the previously approved event-subscription receipt advances. Separately, 57 historical task rows (56 completed, one cancelled) are absent, with no overlap with protected sends or unknowns. Their deletion cause is not yet proven; retain that failed preservation check and do not label it confirmed garbage collection.

The typed Gmail Sent-original adapter is now implemented locally in AppCLI `38e15e2a` and Gateway `d1b3b539`. Gateway affected-package checks pass with 1,479 cases and 14 existing skips; build and vet pass. The stored Gmail-origin original also passes the new full-file hash and exact header predicate. These are local compatibility checks, not live Sent evidence. AppCLI's full concurrent suite retains one executor deadline failure; the unchanged isolated executor suite passes. A successor release is under review, with no further deployment authorized by the closed release scripts.

## Successor `.41`: qualified and pushed, live acceptance pending

AppCLI `bcc55506` and SparkClaw `2396381e` are pushed. They include the minimal sync-history identity fix and a normal authenticated typed Gmail Sent read. Independent review reproduced and fixed three cases where a stale same-query response or a continuation page could appear to prove a unique result. The Reader now binds evidence to the request that started in the current query round, requires initial-page semantics and a terminal response, and rejects ambiguous candidates. Native original headers and the complete file digest remain checked before success.

Runtime passes 678 tests with two existing skips; seven isolated Chromium wrapper cases pass with zero sends. The integrated Linux Gateway passes all 75 packages, build and vet (5,490 passing test nodes). The original 191 skipped nodes remain; two new PostgreSQL history subtests skip in this network-disabled run, but both were separately executed successfully against isolated PostgreSQL before integration. Final installed-wheel Python 90, Controller 236, Desktop 526, paired installer 11 and projection 3 checks pass. Four final release outputs reproduce byte-for-byte, and an independent check matches all 88 Runtime files to the frozen source. The earlier concurrent executor deadline failure remains recorded; the final full suite passes without changing that deadline.

The frozen Mac package contains the same 296 outer entries and 83 ASAR files. Four outer entries change: the ASAR, its plist integrity value, the helper binary and its audit digest. Within the ASAR, only the two managed Reader projections change. Shared Sent types and validation account for the linked helper change; a fresh rebuild is byte-exact and both Mac helper protocol packages pass. The initial four-entry audit failure remains recorded. This approves the package differences, not installation or native UI acceptance; the desktop was still locked at the last check.

The consumer updates managed Reader assets and Tampermonkey patch 21, preserving the original UI and interactions. The Gateway binary is rebuilt from the final consumer source; its Gateway/module tree and output bytes match the already tested integrated source. No `.41` deployment, Mac installation or live email action is claimed at this checkpoint. The new mail runner remains closed: one original QQ first dispatch, explicit reanalysis of the two existing receiver captures, and one Gmail Sent read of the already-sent third case. Cases two and three remain structurally excluded from send commands.

The `.41` stage subsequently passed at 16:18 UTC. Cutover attempt 01 stopped at the frozen comparison before source or component activation; the old `.39` returned healthy. During the live-to-frozen interval, the arrival counter changed 174→175, captured count and parsed jobs changed 142→143, and the search reference incremented once. These values match the unchanged source paths for a new admission and representation; they are not a new blanket exception. The old empty-key sync row was overwritten again, one qualification digest changed, and 26 original completed ledger rows disappeared. This time per-task lifecycle evidence exists, but actual deletion proof is still absent. All 101 draft/send snapshots, 57 send tasks and 112 unknown rows are exact; old workspace/receipt identities and controls remain. Original strict failures stay recorded. A separate local freeze-and-review continuation is being prepared, with all execution flags closed and no changes to the original deployment scripts.

The separately reviewed V2 freeze then stopped at 17:00 UTC because a running-container IP comparison was applied after Docker had stopped the Gateway. A compact read at 17:14 UTC confirmed unchanged source, image, container identity, configuration and persistent network settings; exactly five runtime endpoint fields were cleared. Browser, Controller, Executor and Gateway were stopped, and no candidate activation occurred. The first full read was explicitly terminated after returning no data; that failure remains recorded. At that checkpoint original-service recovery was still pending; the later result follows.

The reviewed minimal recovery restored old `.39` healthy at 17:22:12 UTC, starting the original Browser/Controller/Executor and the same Gateway container. All 101 draft records, 57 send tasks, 112 unknown records and 10 devices passed full-row comparisons before and after startup. Source, image and configuration stayed unchanged; no installation, container rebuild, business-data restoration/deletion or new mail dispatch occurred. The recovery flag is closed. Receipt SHA is `f8d92810aded8c41c679319ae3d5fe80427cffafb6a9a10d32f0a31473d03248`. This confirms core preservation and old-service health; the broader historical review and `.41` activation remain pending. Subsequent tooling must compare stopped runtime fields separately from persistent network settings and use bounded transfers instead of embedding the large baseline in SSH input.

A fresh read-only observation at 17:30–17:31 UTC confirms the restored old release is healthy and its core rows, configuration, source and image remain exact. The compressed snapshot transferred and verified in 73 seconds. Relative to the original 16:09 baseline, 216 completed collect-page tasks are absent (including the earlier 26), 197 are new and three running watches became cancelled. No absent row is a send task; unknown rows remain exact. Original workspace/receipt identities and controls/read states remain present; the qualification file and the previously approved event receipt changed. Exact changes and missing-task identities are retained, with no per-task deletion attribution, blanket exception or full historical preservation claim. The reviewed fresh baseline prepares the next freeze only; it does not establish `.41` activation.

V3 freeze passed the corrected stopped-network check but failed raw PostgreSQL export at 17:43:32 UTC. The actual PostgreSQL log reports that aggregated JSONB array elements exceeded 268,435,455 bytes. This is a capacity defect in the upgrade exporter; no `.41` source or component activation occurred. A separately reviewed minimal start restored the same old Gateway and services healthy at 17:51:41 UTC, with 101 draft / 57 send / 112 unknown / 10 device full rows exact before and after. Its unique execution receipt is `804f0e2a2d026042437b7dc7adeb71828399cbb8eae222897cf96e69f92fa0db`; all flags are closed. The original failed run is retained. Before another stop, the exporter must stream complete rows without one giant JSONB aggregate, pass a real local PostgreSQL test above 256 MiB, and pass a bounded read-only export at actual work2 scale while the old service remains healthy.

The replacement row exporter passed a real network-isolated PostgreSQL test with 270 MiB of payload, 41 tables and 38 empty tables; all 270 payload hashes matched, while the former aggregate reproduced its actual limit error. A complete local output/decode test then retained a real 132 MB baseline plus synthetic ledger data: the 533 MB envelope passed all hashes, with about 2.5 GB server-side and 3.0 GB client-side peak RSS. These are local qualifications only. The independently reviewed live read-only candidate passed 12 checks but has not executed: the Mac currently offers about 4.9 GB available memory, below the unchanged 4 GiB verifier budget plus business reserve. macOS rejected RLIMIT_AS/DATA, so the local decoder uses a separately tested child-process RSS watchdog, not a claimed hard limit. Stopping only this task's completed PostgreSQL fixture freed about 4 MB; other 15 containers remained unchanged. A staged read-only transfer and lower-memory implementation are being prepared without lowering the resource gate. Old `.39` remains the last verified healthy release; no new freeze, installation or mail action occurred.

At 18:28–18:32 UTC the separately reviewed staged read-only capture completed all 41 PostgreSQL tables and 289,338 rows while old `.39` remained healthy before and after. The complete 767,100,884-byte envelope transferred as a 155,251,490-byte response with exact SHA-256. The run still failed: draft, send and device checks passed, but the unknown-result set differed from the previous baseline. Its cause and whether original rows are unchanged are not yet established. This is not V4 qualification. The one local forensic decode at 18:48 UTC was stopped by its owned-child RSS watchdog (2,406,383,616 bytes sampled against a 2,287,730,688-byte cap); no complete decoded result or unknown classification was produced. Full decompression and its raw hash were verified, but that does not establish parsing success. Both failures, original response and closed execution receipts remain retained. No new freeze, candidate activation, installation or email occurred. Work continues on bounded parsing and full freeze/resume resource protection without dropping rows, bypassing preservation checks or treating a local decoder pass as deployment qualification.

The repaired bounded parser subsequently completed one local decode of the same response at 18:57 UTC: 51.49 seconds, 2,027,896,832-byte peak RSS under a 2,301,632,512-byte child cap, all complete raw/canonical hashes exact. All 112 previous unknown rows are unchanged. The sole addition is an Outlook `collect_page` task ending `uncertain` with `BROWSER_EXTENSION_UNAVAILABLE` at 17:52:37 UTC, before the read-only capture began; its row hash is `94f8461818a4e5b2afd5f4a479656983b32e0150b6ac233d872c62508baacf19`. The exact underlying extension failure remains unproved. This is not a new send; the one historical unknown send remains protected. The original capture still has `unknown_full_rows_exact=false`, and V4/V5 deployment qualification is not granted. The added full row will be explicitly protected without replay or resolution; full fresh-baseline differences and all-phase resource qualification remain pending. Closed local-execution receipt: `00f08eac52051ea0bb7693da15e91aad454039add088d08057877ff57884aa1e`.

Root independently recomputed all 4,301 original-to-current differences and signed this exact fresh-baseline review plus the single-row unknown protection appendix. This authorizes preparation only; all deployment phases remain closed. The old 101 draft, 57 send, 10 device and 112 unknown records are exact, as are all existing mail records. Relative to 16:09, 381 old terminal executor rows are absent (380 completed collect tasks and one cancelled watch), with no send/unknown overlap; the 17:30-to-current increment is 165 missing rows. Their deletion cause is not proved, and complete history preservation is not claimed. Existing workspace, receipt, control and read-state identities remain; only the same qualification file and previously approved event receipt changed. The full raw differences and values are retained. The selected baseline is now 113 protected unknown rows; subsequent frozen comparisons remain exact with no new preservation exception.

At 19:28 UTC a separately bounded compact read confirmed the same old `.39` Gateway and three service processes healthy, with all 101 draft, 57 send and 10 device rows exact. All 113 previously reviewed unknown rows remain unchanged, but three more background `collect_page` tasks were observed. The exact three full rows and their 15 associated events were read once in one read-only SQLite transaction at 19:31 UTC. One Gmail and two QQ tasks ended `uncertain` with `EMAIL_NETWORK_READ_FAILED`; all have null dispatch, dispatch sequence, token, acknowledgement and resolution. Root independently verified their native full-row hashes and the original 113 rows. No new send occurred. The precise network causes remain unproved. The failed 113-set check and all original evidence are retained; a genuinely new complete baseline and exact cumulative appendix are still required before any freeze. The old 113 snapshot is not patched to manufacture a newer observation.

The local deployment preparation and receiver now use the reviewed bounded JSON parser. The local minimum working budget is explicitly revised from 4 GiB to 2 GiB based on the complete 767 MB decode measured above; the remote minimum remains 4 GiB. Both retain at least half the available memory and at least 2 GiB for other work, plus the existing disk reserve and time limits. This policy revision does not establish full phase qualification: an actual fixed-data replay and monitored complete preparation remain pending. Mac UI access at 19:25 UTC still reports a locked screen; no new installation or live mail action occurred.

At 19:54 UTC the first fixed-data computation replay failed after 222.258 seconds before compression: opening its ASCII response file caused Python 3.14 to load that codec lazily, and the exact-path audit guard rejected the library read. The full traceback and a separately bounded read of this attempt’s small failure/resource files prove the failure location. This was not a timeout or a live product failure. No SQL, service, installation or mail action occurred. The complete boundary and envelope files were written, but no completed replay, peak-memory qualification or wire result exists. All failed artifacts remain retained.

The corrected replay initializes only the required ASCII codec before installing the unchanged guard. Thirteen small tests, independently rerun by root, reproduce the cold failure and verify unchanged complete emitter bytes and denied outside access. V5 revision 3 changes only three runtime time-limit constants: its prospective freeze SSH window is 900 seconds (890 remote), while the corrected saved-file replay has one 900-second calculation-and-transfer alarm and a 910-second SSH limit. Other phases remain 1,800 seconds and local preparation/receive remain 240 seconds. All full data checks and memory reserves are unchanged. This is an explicit bounded harness-policy revision, not proof of capacity and not a browser product timeout change. The original 300-second policy and all 47 revision-2 files remain preserved. The corrected one-shot replay began at 20:03 UTC; deployment, new baseline admission and live mail remain closed pending its results and separate exact reviews.

At 20:11:59 UTC the corrected remote replay completed: 477.105 seconds of calculation, 524.981 seconds including capture, six completed checkpoints, and two exact full-boundary comparisons. Peak RSS was 3,920,748,544 bytes under a 5,115,928,576-byte hard address-space limit. The complete response was streamed and independently hashed. The original unknown-row mismatch remains false; this fixed-file replay performed no SQL, service or mail operation and does not qualify a live deployment. At 20:14:54 UTC its separately released local receive stopped at the memory precheck: 3,977,822,208 bytes available left only 1,830,338,560 bytes after the required reserve, below the 2 GiB working minimum. No decode child started. The original successful remote output and failed local receipt are retained; no automatic retry or reduced memory reserve is permitted. A new local-only receive must use the identical saved response after sufficient memory is available.

## Historical investigation: scope and acceptance correction

The owner requires an automated page to display like a normal browser page:
fill the available browser area and adapt when the window/panel changes size.
The owner asked for diagnosis, Codex open-source research and preservation of
the outstanding work for a later combined fix. This checkpoint changes records
only; it does not change, install or deploy product code.

The earlier [acceptance continuation](../archive/desktop-iscp-capability-expansion-design.md#920-reverse-browser-command-acceptance-continuation-2026-10-23)
proved retained controls and successful native page opening. Fullscreen/widening
was a workaround, not acceptance of the viewport experience. Reclassify the
fixed-size, centered, disappearing task view as **open product defect BR-01**.
The earlier command, restart and data-preservation observations remain valid.

## Confirmed local cause

SparkX creates actual local Electron `WebContentsView` pages in
[main.mjs](../../apps/desktop/src/main/main.mjs), for both personal and task roles.
ISCP transports commands/results; the visible page is a local browser surface.
The disappearance is explained by local presentation code, without assuming a
transport failure or any implementation detail of Codex's desktop browser.

- [presentation.mjs](../../apps/desktop/src/main/presentation.mjs), lines 1–2,
  hardcodes a 640 × 720 task view. Lines 145–150 center that rectangle and return
  no rectangle when either panel dimension is smaller.
- `showTask` and `setPanelBounds` leave/hide the native page when that check fails.
  Personal pages instead receive the complete panel bounds, including small sizes.
- [BrowserPanel.tsx](../../apps/webchat/src/desktop/BrowserPanel.tsx) already measures
  the browser host with `ResizeObserver` and sends bounds to the main process.
  The task-specific branch discards that adaptive sizing; adding another observer
  or changing a CSS alignment alone will not remove the restriction.
- [page-registry.mjs](../../apps/desktop/src/browser/page-registry.mjs), lines 70–78,
  releases controller ownership without changing the retained page's task role.
  Thus the same restriction also applies after a task has finished.

The [earlier embedded-browser design](../designs/desktop-client-embedded-browser-design.md#observation-and-input)
deliberately fixed an active task's viewport and protected it from user input.
Its engineering rationale was stable automation layout and fresh evidence at
viewport changes. The implementation carried that choice into the owner-facing
view, including completed pages. Automation does not inherently require a fixed
visible rectangle. The owner's new requirement supersedes that display target;
ownership, authorization and uncertain-write protection remain separate concerns.

A diagnostic invoking the production presentation class with fake native views
reproduced these decisions. It is a logic check, not a new native rendering test:

| Role | Available panel | Result |
| --- | --- | --- |
| Task | 800 × 900 | 640 × 720 at offset (80, 90), centered |
| Task | 640 × 720 | Visible, exact fit |
| Task | 639 × 720 | Hidden, insufficient space |
| Task | 640 × 719 | Hidden, insufficient space |
| Personal | 480 × 600 | Visible, fills 480 × 600 |

These are native view layout units (Electron DIPs); they are not physical Retina
pixels. The minimum 1180 × 720 application window cannot reserve a 720-high page
plus its browser/workbench controls, explaining why widening alone can fail.
The earlier real Mac observation is recorded separately in section 9.20.

## Codex open-source research

Checked on 2026-10-23 using official documentation and the official GitHub
repositories. `openai/codex` main was `d6817454d76885e9d0e118bbf82e507aed6f715a`;
the inspected `openai/plugins` tree was `0722921d5542fc593105c27bd52630babd8b8c2a`.

| Component | Verified scope |
| --- | --- |
| CLI, SDK and App Server | Listed as open source in the [official inventory](https://learn.chatgpt.com/docs/open-source). The [Codex repository](https://github.com/openai/codex) is Apache-2.0 licensed. |
| Agent integration | The [App Server documentation](https://learn.chatgpt.com/docs/app-server) describes authentication, history, approvals and streamed agent events. This is useful backend integration code, not a complete embedded-browser UI. |
| Browser policy/configuration | Public source includes [in-app browser requirements](https://github.com/openai/codex/blob/d6817454d76885e9d0e118bbf82e507aed6f715a/codex-rs/config/src/in_app_browser_requirements.rs) and browser-use policy types. Their presence does not establish public viewport/control implementation. |
| Desktop browser surface and control implementation | No complete reusable implementation was found in the inspected public repositories. The [browser documentation](https://learn.chatgpt.com/docs/browser?surface=app) describes a shared desktop page and says this browser is unavailable in CLI/IDE. It does not publish the internal layout algorithm. |

This is a bounded finding, not proof that no browser-related OpenAI code exists.
Do not describe the whole Codex product as open source, assume its internal view
class, or copy installed application assets as if the CLI license covered them.
Its documented user experience is a reference; SparkX already has a native
browser engine and does not need Codex's desktop source to resize it.

## Outstanding work retained for a combined fix

Every row remains open. Passing unit tests, delivered/ACK messages, or a successful
navigation cannot close a missing end-to-end business result.

| ID | Status and impact | Next work and closure evidence |
| --- | --- | --- |
| BR-01 | **Confirmed display defect; first priority.** Task pages are centered at 640 × 720 and disappear in smaller panels, including retained completed pages. | Keep the existing browser panel/tabs and use its available area. Qualify native rendering at minimum/default/large windows, panel dragging, zoom/DPI, hide/show, task completion and conversation switching. A smaller panel may cause normal page reflow/scrolling, but must not hide the whole page solely because it is below 640 × 720. |
| BR-02 | **Observed business failure; cause unresolved.** Extra Apple read task `5748f181-74af-476f-b00c-abbd6ac6cdee` completed navigation but returned `browser_open_failed`; no read/snapshot ran. | Reproduce through the normal desktop path and retain the tool outcome plus stage assessment. Inspect completion signal, page reference and target matching. Close only when requested heading/body content is actually returned. Do not equate this with the already-fixed browser-open summary defect. |
| BR-03 | **Observed reason/presentation gap.** Revoked test device is denied access, but shows generic disconnected/reconnecting and “Reconnect to continue.” | Locate where revocation cause is lost; distinguish temporary connection loss from deleted authorization in the existing UI. Confirm restart cannot restore revoked access and recovery guidance is accurate. |
| BR-04 | **Live acceptance gap.** Revocation happened after the browser lease was released. | After BR-02 is usable, revoke during a deliberately observable active operation on a disposable device. Prove cancellation/fencing, cleanup, and rejection of delayed old bindings; report any already-completed effects accurately. Local fixtures do not replace this live check. |
| BR-05 | **Navigation failure awaiting attribution.** Separate example.com attempt reached about 25 seconds and returned `command_fenced`. | Correlate native load stage, deadline, network and result handling. Determine whether the failure is environmental or product logic; test an appropriate success/failure path. Preserve the original fenced request without replay. |
| BR-06 | **Business acceptance outstanding.** Real mail send/receive/attachment delivery and optional provider/PostgreSQL cases were not established by this browser run. | Track each capability separately with real business evidence. Existing instruction to confirm before a real email send still applies; no email is sent by this investigation. |

For BR-01, an active resize can invalidate prior screenshots, element positions
or layout-dependent evidence. The later implementation should coordinate layout
changes with commands and obtain fresh observations before further effects.
Do not solve the display defect by disabling authorization/ownership checks,
replaying unknown writes, replacing the original UI, or presenting a new login
session at a copied URL as if it were the same task page. The exact coordination
design remains to be implemented and verified.

Existing [acceptance evidence](evidence/desktop-browser-reverse-2026-10-23.json)
remains unchanged. Protected data, historical unknown receipts and the installed
Mac/work2 versions are not modified. Shared protocol changes, if later needed,
must go through InfiniCenter; this investigation establishes none.
