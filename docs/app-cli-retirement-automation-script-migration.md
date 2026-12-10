# Retiring App-CLI: mail over Automation Script MCP

> Language: English | [简体中文](../zh-cn/docs/app-cli-retirement-automation-script-migration.md)
>
> Date: 2026-11-27. Status: **switched and App-CLI removed** (2026-11-27). work2 runs every mail
> operation over Automation Script MCP; the App-CLI code, release pin, Controller host and Gateway
> runner are deleted. The handler contract and the deviations found while porting are in
> [Mail userscripts: handler contract](mail-userscripts-contract.md); the execution record is §14,
> and the live record and current open items (updated 2026-11-30) are §15.
> Source reviewed: SparkClaw `main`
> at `89b36214` with App-CLI release `0.3.0-sparkclaw.41`, Automation Script `8d98fa3f`, and the
> local `mail-collection` project. Owner decision (2026-11-27): the project is in development, the
> migration cost is accepted, and App-CLI leaves the architecture completely, including sending.
> This is SparkClaw-local work, with no project-cluster coordination.

## 1. Decision

Mail browser work moves from App-CLI to userscripts managed by the Automation Script extension.
Gateway calls those scripts through the extension's MCP server, receives JSON results, and imports
the files the scripts save. App-CLI, its executor, its ledger, its release pin and every
App-CLI-only part of the Browser Controller are deleted when the migration ends.

Three rules hold throughout:

1. **Gateway is the only owner of durable state.** Send dispatch records, operation identity and
   unknown-outcome resolution live in Gateway's database. The extension keeps results in memory
   for five minutes and is treated as a transport.
2. **Mail remains browser-network-only.** No IMAP, SMTP, OAuth or provider API is introduced. The
   scripts use the signed-in web client's own requests, as the Network Readers do today.
3. **Existing UI is unchanged.** Mail pages, the draft resolve entry, settings and login entries
   keep their components and behaviour. When a capability is temporarily unavailable during the
   migration, its entry stays and the operation is disabled.

Not affected: generic browser operations (`page.*`, `tabs.*`), AI chat export, the embedded
Controller in the desktop client, and the link layer.

## 2. What exists today

One mail operation currently passes through these parts:

```text
Gateway emailautomation
  → browsercontrol HTTP client
  → Browser Controller /v1/run-script
  → AppCLIClientFactory → MailboxClient → ProductClient
  → python -m app_cli --machine → executor.sock → executor service
  → POST /v1/application-host (back into the Controller)
  → HostPage → Playwright CLI → Browser Bridge → Chromium page
  → Tampermonkey Network Reader (window.SparkClawMailReader)
```

App-CLI supplies two things:

| Role | Content | Consumer in Gateway |
| --- | --- | --- |
| Page work | Nine operations for each of `qq_mail`, `gmail`, `outlook`: `probe`, `discover`, `collect_page`, `capture`, `read`, `enumerate_thread`, `mark_read`, `observe`, `send` (including reply and read-only `reconcile`) | `emailautomation`, `emailmanagement` |
| Send safety | `op3` operation IDs, epochs with drain and seal, the dispatch ledger, `ack_result`, `resolve`, lookup outcomes | `emailmanagement/compose.go`, `lifecycle_maintenance.go` |

The desktop client does not bundle the App-CLI runtime. It carries three Reader userscripts
extracted from the App-CLI package (`apps/desktop/src/preload/managed-scripts.cjs`).

## 3. Target architecture

```text
Gateway emailautomation (script runner)
  → internal/mcpclient (Streamable HTTP, bearer token, 127.0.0.1)
  → Automation Script MCP server (--http)
  → Automation Script extension
  → SparkClaw mail userscript in the signed-in mail tab (GM.mcp handlers)

Files:  script → GM.mcp.saveFile → browser download directory → Gateway import
Events: script → GM.mcp.report → Gateway polls script_results(afterSeq)
```

| Part | Owner | Change |
| --- | --- | --- |
| `emailmanagement` (store, MIME, timeline, drafts, UI APIs) | Gateway | Lifecycle maintenance replaced by the send ledger (§7); the rest unchanged |
| `emailautomation` | Gateway | Same Go interface upward; the runner below it is rewritten for MCP |
| `browsercontrol` | Gateway | `script.go`, `lifecycle.go`, `mail_observer.go` deleted; generic session code stays |
| Browser Controller | `tools/browser-controller` | Mail routes and App-CLI client deleted; generic operations stay |
| Mail userscripts | `tools/mail-userscripts` (new) | Ported from the App-CLI Readers and send modules |
| Automation Script extension and MCP server | separate repository, pinned build | Replaces Tampermonkey as the managed script manager |
| App-CLI | — | Removed |

## 4. The MCP contract Gateway relies on

Verified against `automation-script/mcp/README.md` at `8d98fa3f`.

| Tool | Use |
| --- | --- |
| `tabs_list` | Find the authorized mail tab for a provider and account |
| `script_handlers` | Confirm the expected handlers and script revision are registered |
| `script_call` | Invoke a handler with `callId`, `params`, `wait:false` |
| `script_results` | Poll one call by `callId`; poll reports by `afterSeq` |
| `script_files` | Recover file metadata when a result was lost |
| `file_storage` | Read the save directory and confirmed download root |

Limits that shape the design:

| Limit | Consequence |
| --- | --- |
| `script_call` waits at most 25 s | Every call uses `wait:false`; Gateway polls `script_results` until the operation deadline from the script contract |
| Results and file metadata live in memory for 5 minutes; lost on extension restart, disconnect or tab close | A lost result on a read operation is retried. A lost result on a send becomes `unknown` and is never retried (§7) |
| `callId` deduplicates only while the result is retained | Durable idempotency is implemented by Gateway and by the script's own persisted marker |
| Parameters, results and reports are capped at 256k characters | Bodies, originals and attachments never travel in JSON; only metadata does |
| `saveFile` accepts 16 MB per file, 4 concurrent saves, into the browser download directory | See §6.3 |
| A timed-out call keeps running in the page | Gateway never reissues a mutation under a new ID because of a timeout |
| A page reload cancels pending calls | Treated like a lost result |

An MCP success is not a script success: Gateway always reads `result.status` and the handler's
own outcome field.

## 5. Mail userscripts

### 5.1 Source

The scripts are written in SparkClaw under `tools/mail-userscripts`, one per provider, built from
shared modules. Their page logic is ported from App-CLI, which is the logic already qualified on
work2:

- `assets/mail/*-mail-reader.user.js` and `userscripts/lib/reader-core.mjs` (observed requests,
  learned native request templates, original download);
- `applications/mail/*-send.mjs`, `lib/native-send.mjs`, `userscripts/lib/qq-sendmail-v1.mjs`
  (QQ native send; Gmail and Outlook send);
- `applications/mail/lib/read-capture.mjs` and `*-login-probe.mjs` (the parts that run in the page).

`mail-collection` is a reference for the Automation Script API usage, Outlook native `CreateItem`
send and Gmail original download. Its scripts are not adopted as they are: they use the earlier
`GM_saveFile` / `GM_reportResult` names, the compose scripts poll a local broker instead of
`script_call`, and none of them uploads attachments.

Logic that App-CLI runs in Node or Python and that needs no page moves to Go: capture manifest
writing, attachment staging, notification rules, admission caches.

### 5.2 Handlers

Each script declares `@grant GM.mcp`, `@grant GM_getValue`, `@grant GM_setValue`,
`@grant GM_xmlhttpRequest` and `@connect 127.0.0.1`, and registers one handler per operation with
`GM.mcp.register`. Handler names equal the existing operation names, so
`provider_scripts.json` keeps its nine operations per provider and the registry check in
`emailautomation/provider.go` stays.

| Operation | Handler result | Files |
| --- | --- | --- |
| `probe` | Login state, account identity | — |
| `discover` | Mail references and cursors | — |
| `collect_page` | Timeline page; progress through `report` | One original per mail |
| `capture` / `read` | Mail metadata, file receipts | Original source |
| `enumerate_thread` | Thread members | — |
| `mark_read` | Outcome with provider evidence | — |
| `observe` | Starts or confirms the page observer; events through `GM.mcp.report` | — |
| `send` | Receipt, or `unknown` (§7) | Reads staged attachments (§6.2) |
| `send` with `mode: reconcile` | Read-only Sent lookup | — |

Every handler validates its own parameters, because the extension does not enforce
`inputSchema`. Every result carries `script_revision`; Gateway rejects a revision that differs
from the contract.

The `provider_scripts.json` fields `app` and `command` are replaced by `handler`. `timeout_ms`
remains the Gateway-side deadline.

## 6. Files

### 6.1 Captures

1. The script downloads the original, computes its SHA-256 in the page, and calls
   `GM.mcp.saveFile` with a directory of `mail/<operation id>/`.
2. The handler returns `{fileId, path, size, sha256, mimeType}` for each file.
3. Gateway accepts a path only when it resolves inside `<downloadDirectory>/<directory>/mail/`
   as reported by `file_storage`, rejects symlinks, and re-computes size and SHA-256.
4. Gateway moves the file into the existing layout
   `email/YYYY/MM/DD/<scope>/<mailbox>/<mail>/source/<capture>/` and writes `capture.json` itself.
   `capture_verify.go` and everything downstream read the same manifest as today.
5. The per-operation save directory is removed after import. A startup sweep removes directories
   left by interrupted operations.

Gateway and the browser run on the same host on work2, so the download directory is directly
readable. Gateway reads `file_storage` at startup and refuses mail operations when the download
root is not yet confirmed or not readable.

### 6.2 Attachments for sending

The page cannot receive attachment bytes through MCP parameters. Gateway already stages send
attachments in `.sparkclaw-mail-send-<hex>/`. It additionally exposes them on a loopback-only
endpoint, one URL per file, authorized by a single-use token bound to the operation ID and
expiring with the operation. The `send` parameters carry `{name, size, sha256, url}` for each
attachment. The script fetches each with `GM_xmlhttpRequest`, verifies size and SHA-256, and
attaches the bytes through the provider's own upload request (QQ, Outlook) or through a `File`
set on the compose input (Gmail).

Attachment sending must reach parity with App-CLI before the send cut-over (§10, M4).

### 6.3 Size limit

The 16 MB `saveFile` limit is a constant in our own fork of the extension. M0 measures the
largest original in the existing store. If originals above 16 MB exist, the limit is raised in the
fork before M2; otherwise an oversized original fails with `source_too_large` and is shown through
the existing failure path.

## 7. Send ledger in Gateway

This replaces `op3` IDs, epochs, drain and seal, `ack_result`, authorization heads and the
App-CLI ledger. Those existed to keep two stateful processes aligned; with one owner they are not
needed.

**Identity.** One operation ID per send attempt, generated by Gateway and stored on the draft
before anything is dispatched. It is also the `callId` and is passed in `params`.

**States**, in a new table keyed by operation ID:

| State | Written | Meaning |
| --- | --- | --- |
| `reserved` | Before `script_call` | Nothing has reached the page |
| `dispatched` | After `script_call` returns `pending` | The page may act at any time |
| `sent` | Handler returned a provider receipt | Terminal |
| `not_sent` | Handler returned an explicit refusal before submission | Terminal; a new attempt may be created |
| `unknown` | Result lost, deadline passed, or handler reported an indeterminate submission | Needs reconcile or the owner |

**Rules.**

1. A `dispatched` operation is never dispatched again, under any ID, by automatic code.
2. If `script_call` itself fails before acceptance (connection refused, 4xx), the state returns to
   `not_sent`. If the failure is ambiguous (connection lost after the request was written), it
   becomes `unknown`.
3. On Gateway start, every `reserved` row becomes `not_sent` and every `dispatched` row becomes
   `unknown`.
4. `unknown` is settled only by the read-only `reconcile` handler finding the message in Sent
   (→ `sent`), or by the owner through the existing resolve entry (`confirmed_sent`,
   `confirmed_not_sent`, `accept_unknown`). Reconcile not finding the message does not prove
   `not_sent`.

**Second guard in the page.** Before the irreversible submit, the script writes the operation ID
with `GM_setValue`. A handler invoked with an operation ID that is already marked returns the
stored receipt if it has one and `unknown` otherwise; it never submits again. This survives
extension restarts and covers a Gateway bug that would violate rule 1.

**Cut-over precondition.** All `op3` sends are terminal or resolved by the owner before the send
path switches. Old rows stay as history and are not converted.

## 8. Observer

`observe` starts the page observer once per tab. New-mail events are sent with `GM.mcp.report`.
Gateway polls `script_results({tabId, scriptId, afterSeq})` and feeds the existing
`emailmanagement` observer loop, replacing `/v1/mail-observers/{reconcile,events,ack}`.

Reports are not durable. Whenever `dropped` increases, the sequence restarts, the tab reloads or
the connection is re-established, Gateway runs the existing reconcile (`discover`) for that
mailbox. Events are therefore a wake-up signal; correctness comes from reconcile, as today.

## 9. Tabs, login and authorization

- **Tabs.** The extension's managed mode opens and grants one tab per provider login URL. It
  reopens a closed tab within about a minute, and regrants a tab after a restart or replacement.
  Gateway finds mail tabs through MCP `tabs_list` by origin and does not open them: a Controller
  session closes the pages it opened when it is released. Opening the mail login waits for the
  managed tab. A long-lived provider document can go stale (a QQ Mail tab failed every list after two
  days until it was reloaded); when a receive-side handler fails with a stale-document code, Gateway
  reloads that tab and retries once, at most once per provider in ten minutes.
- **Login URLs.** The three provider login URLs move from the App-CLI binding into
  `provider_scripts.json`. `openProviderLogin` for mail reads them there; the AI platform branch
  is unchanged.
- **Authorization.** The extension requires an approved MCP connection and a per-tab grant
  followed by a reload. On work2 these must be provisioned without a person at the browser. This
  is the first thing M0 verifies; the migration does not proceed past M0 without it.
- **Scheduling.** `drainIdleMailReads` and `reserveApplication` are removed from the generic
  acquire path. Gateway's provider lock (`provider_lock.go`) remains the only serialization of
  mail work per mailbox. Whether a mail tab and a generic session can run concurrently in the
  same browser is measured in M1.

## 10. Phases

Each phase ends with the listed check. App-CLI remains installed and is the fallback until M5.

| Phase | Work | Exit check |
| --- | --- | --- |
| **M0 Feasibility** | Load the pinned extension in the work2 Chromium profile; provision connection and tab grants unattended; run the MCP server as a user unit; measure the largest stored original | A `script_call` to a test handler in a signed-in QQ tab succeeds after a browser restart with no manual step; `saveFile` output is readable by Gateway |
| **M1 Runner** | MCP script runner behind `emailautomation`; file import (§6.1); `probe` for three providers; runner selected by configuration per operation | `probe` matches App-CLI on all three providers; generic browser tests still pass |
| **M2 Read path** | `discover`, `collect_page`, `capture`, `read`, `enumerate_thread` | Same mailbox synced by both runners yields identical originals by SHA-256 |
| **M3 Observer and mark-read** | `observe` over reports; `mark_read` | A naturally arriving mail on each provider is ingested without manual action |
| **M4 Send** | Send ledger (§7); attachment endpoint (§6.2); `send` and `reconcile` for three providers | With owner approval for real sends: new, reply, with attachment, per provider; forced result loss yields `unknown` and no second message; the resolve entry works unchanged |
| **M5 Cut-over** | Default runner is MCP for all operations on work2; App-CLI units stopped but kept | Agreed soak period with no fallback |
| **M6 Removal** | Delete everything in §11; update documents | Build, tests and docs checks pass with no App-CLI reference outside history |

Real sends in M4 need explicit owner approval each time.

## 11. Removal inventory

| Area | Removed |
| --- | --- |
| Vendor and pin | `vendor/app-cli`, `configs/app-cli-release.json`, the `app-cli` entries in `configs/browser-components.json` |
| Controller source | `app-cli-client.mjs`, `host-driver.mjs`, `host-page.mjs`, `cli-runtime.mjs`, `cli-read-batch.mjs`, `cli-page-transport.mjs`, `page-transport.mjs`, `cli-page-guards.mjs`, `cli-download.mjs`, `application-hook.cjs`, `mail-observer-feed.mjs`, `provider-script-contract.mjs`; the mail routes in `http-server.mjs`; the App-CLI hook patch in `install-playwright-downloads.mjs`; the runtime dependency in `package.json` |
| Controller tests | The App-CLI and mail test files and fixtures (about 40 of 52) |
| Gateway | `browsercontrol/{script,lifecycle,mail_observer}.go`; `emailautomation/{lifecycle,playwright_runner}.go`; `emailmanagement/lifecycle_maintenance.go`; `app/ids.go` `op3` helpers; `emaildiagnostics` ledger reader; `internal/progressanchor` and `cmd/progress-anchor` |
| Scripts and CI | `install-app-cli.py`, `qualify-app-cli-release.py`, `sync-app-cli-projections.mjs`, `app-cli-artifacts.mjs`, `app-cli-projections.mjs`, the three `build-*-release.py`, `qualify-playwright-email.sh`, `mail-control-gate.mjs`, the App-CLI parts of `setup-browser-controller.sh` and `setup-browser.sh`, the CI steps that qualify the release |
| Deployment | Executor and maintenance units, `executor.sock`, grants directory, issuer key, ledger files on work2 (archived first) |
| Browser components | Tampermonkey as the manager for mail; whether the AI chat exporter also moves is decided separately |

The desktop client's three Reader projections come from the App-CLI package. The client is not on
a mail acquisition path. M6 removes these entries from `managed-scripts.json` after confirming no
consumer; no visible client behaviour changes.

## 12. Deployment and pinning

- The extension build and the MCP server are pinned by commit and digest in
  `configs/browser-components.json`, installed by `scripts/browser_components.py`.
- The MCP server runs as a user unit beside the Controller, in `--http` mode on `127.0.0.1`, with
  the token supplied from a file readable only by the service user.
- Gateway configuration gains the endpoint, token file and per-operation runner selection. The
  mail MCP server is a dedicated client inside `emailautomation`; it is not registered in
  `mcp_servers` and its tools are never exposed to the model.
- Userscripts are installed from `tools/mail-userscripts` at a recorded revision; a mismatch
  between installed and expected revision fails the operation with an explicit error.
- Rollback until M5 is a configuration change back to the App-CLI runner.

## 13. Risks and open items

Statuses updated 2026-11-30 (twice); the live evidence is in §15.

| Item | Status |
| --- | --- |
| Unattended connection approval and tab grants on work2 | Verified in M0 through the fork's managed mode |
| Extension service worker restarts during long `collect_page` runs | Mitigated by per-file reports and retry; no separate measurement recorded |
| Originals above 16 MB | Not measured |
| Concurrent mail tab and generic session in one browser | Not measured; each mail tab now runs as the active tab of its own maximized window |
| Attachment upload through the compose input (Gmail, QQ DOM path) | Gmail verified live (1130-K). QQ delivered the attachment (1130-J) but sent the wrong subject; revision 14 fixes that, not yet confirmed by a real send. Outlook refuses attachments |
| New send ledger is unproven compared with the App-CLI ledger | Forced result loss is covered by fixture tests; one live result loss (1130-F) stayed `unknown` with no second message |
| Outlook TLS path from work2 | Handshakes timed out on 2026-11-30 and recovered without a change; the cause is not fixed and may recur |
| Our extension fork tracks upstream Violentmonkey | Ongoing maintenance cost, replacing the App-CLI fork |

## 14. Execution record (2026-11-27)

| Phase | Result |
| --- | --- |
| M0 | The fork gained a managed mode: a root-installed `sparkclaw-managed.json` makes the extension connect without approval, grant mail documents before their MCP channel exists, regrant and reload after a reconnect, and keep one tab per provider. On work2 the extension connected, the six userscripts were installed through MCP, handlers registered on the QQ and Outlook tabs, and QQ `probe`, `discover` and `capture` (original saved through `saveFile`, size and SHA-256 verified) succeeded on the live mailbox. |
| M1–M4 | Implemented in Gateway (`mcp_host`, `mcp_runner`, `mcp_capture`, `capture_store`, `mcp_send`, `send_ledger`, `mcp_observer`, `attachment_server`) and `tools/mail-userscripts`; covered by fixture tests. |
| M5 | Gateway `sparkclaw-gateway:mail-mcp-4b16d7ddf500` replaced `push-89b36214` on work2 (schema 24 → 25, no records lost; cold dump in `/var/backups/sparkclaw-mail-mcp-4b16d7ddf500`). The App-CLI executor and progress anchor units are stopped and disabled. QQ timeline rounds and the QQ observer run over MCP. |
| M6 | App-CLI removed from Gateway, the Browser Controller (AI platform login and generic operations kept), scripts, CI, `vendor/app-cli` and `configs/app-cli-release.json`. |

Deviations from the design:

- Gateway runs in a bridge-networked container on work2, so `sparkclaw-mail-bridge.service` forwards a Unix socket to the MCP server and a loopback port to Gateway's attachment socket; `mailScripts` gained `socketPath`, `attachmentSocket`, `attachmentURL` and `downloadDirectory`.
- `dispatched` is written before `script_call`, so a crash after acceptance can only leave `unknown`.
- Each provider has two userscripts: the Reader must run without a sandbox to wrap the page's `fetch`, `XMLHttpRequest` and `WebSocket`.
- Tampermonkey (AI conversation export only) is pinned to 5.5.1, because 5.5.0 is no longer served; its patches now find minified names by construct.
- An op3 send that App-CLI left unknown is adopted into the Gateway ledger when its owner resolves it.

Open at the time of writing (superseded by §15):

- work2 could not open TCP connections to Google or Microsoft hosts (DNS resolved, connections hung), so Gmail and Outlook rounds fail before any mail operation; they need the network restored, then a live read check.
- Real sends (new, reply, with attachment) were not made: each needs the owner's approval. Outlook attachments are refused by the handler; Gmail and the QQ DOM path use synthetic input events, unverified live.
- One op3 draft from App-CLI remains `unknown` and needs the owner's resolution.

## 15. Live record and open items (2026-11-29 – 2026-11-30)

work2 runs Gateway `sparkclaw-gateway:mail-mcp-5a4289184a9c` (schema 25) with userscripts revision
`mail-userscripts.14` and Automation Script `69bd585c` (2.49.10), deployed 2026-11-30 08:3x UTC. Every switch keeps a stopped
rollback container `sparkclaw-gateway-1-before-mail-mcp-<rev>`. Google and Microsoft hosts are
reachable again, so Gmail and Outlook rounds run; QQ and Outlook automatic polls are current.

Real sends, each approved by the owner:

| Send | Result |
| --- | --- |
| QQ → Gmail (1129-A) | Received in Gmail and captured |
| QQ → QQ (1129-C) | Captured and classified |
| QQ reply to 1129-C | Received and threaded into the same conversation |
| Gmail → QQ (1129-E) | Received in QQ |
| QQ → Outlook (1129-B) | Sent to the account's internal identity, not its mailbox address; QQ marks it undelivered |
| Outlook → QQ (1130-F) | Reached the submit marker, then `request_failed` after about 66 s; not found in QQ. Kept `unknown`, not resent |
| Outlook → QQ (1130-G) | Received in QQ; From, To, subject, plain text and the original's SHA-256 verified |
| Gmail reply to 1129-A | First attempt failed before submission (`email_recipient_verification_failed`); after revision 12, received in QQ in the same conversation |
| QQ → Outlook (1130-H) | Sent to the internal identity like 1129-B; QQ marks it undelivered |
| QQ → Outlook (1130-I) | Sent to the address read from Outlook's own compose From field; captured in the Outlook inbox about 70 s later |
| Outlook reply to 1130-I | First attempt failed before submission while work2 could not reach Microsoft hosts; the retry was received in QQ in the same conversation |
| Gmail → QQ with a PNG attachment (1130-K) | Received in QQ; attachment name, 1226 bytes and SHA-256 equal to the file sent |
| QQ → Gmail with a CSV attachment (1130-J) | Failed before submission three times (attachment endpoint, then subject and body readback); the fourth attempt was received in Gmail with the right body and attachment SHA-256 but with the attachment's name as its subject. The draft stays `unknown` (no Sent proof for the requested subject) and was not resent |

Fixes found during the live runs:

- Mail tabs must be visible and unthrottled: each is the active tab of its own maximized window,
  and the browser launcher disables background timer throttling and renderer backgrounding.
- A long-lived provider document goes stale; Gateway reloads it and retries once per provider
  every 10 minutes.
- A provider document can also hang: its main thread never yields, so no call returns and a
  reload keeps the renderer (QQ, 2026-12-09: one renderer at 100 % CPU for 22 hours). After two
  consecutive read calls of one provider pass their deadline, Gateway asks the extension's
  `tab_replace` to open the provider's managed URL in a new tab and close the hung one, then retries
  once, within the same 10-minute bound. An extension without `tab_replace` gets the reload.
- QQ reply opens the target row first, expands the collapsed recipient field, creates the
  recipient chip on blur, and keeps QQ's own `回复：` subject.
- Outlook boots from its service-worker cache without `startupdata.ashx` and now uses an Rspack
  chunk registry; revision 10 resolves native modules through either registry (§5 of the
  [handler contract](mail-userscripts-contract.md)).
- Reconcile uses the original send operation ID, and Outlook sends from the mailbox's native SMTP
  alias (revision 11).
- The extension service worker is cached across version bumps, so each build renames it per
  commit.
- Gmail replies keep prefilled recipients that already match: Gmail's chips cannot be removed by
  synthetic keys (revision 12).
- The attachment endpoint opened staged files from the Gateway process directory and answered
  410 for every real attachment; it now opens them under the workspace root (Gateway `171978e8`).
- QQ compose with an attachment uses QQ's composer: body readback no longer falls back to
  `innerText` on QQ's editor root, and the subject is written to and read from QQ's draft state,
  which QQ sends (revisions 13 and 14).
- The Gateway Outlook mailbox record holds the account's internal identity
  (`outlook_<hex>@outlook.com`), not its mailbox address; mail addressed to it is undelivered. Read
  the address from Outlook's own compose From field.

On 2026-11-29 the send ledger held 6 `sent`, 15 `not_sent` and 1 `unknown` (1130-F); the 17 failed
or never-submitted test drafts were deleted and send records kept. The 2026-11-30 runs added the
sends above; QQ auto-saved four test drafts from failed attempts and inspections, which were
deleted from QQ's drafts folder.

Open:

- 1130-F is `unknown` and needs the owner's resolution; it is never resent automatically.
- 1130-J is `unknown`: it was delivered with the attachment's name as its subject. It needs the
  owner's resolution; it is never resent automatically.
- Revision 14's QQ subject fix is checked without sending (state write and readback in an unfocused
  window, and QQ reply state equal to its field), not by a real QQ send with an attachment.
- One op3 draft from App-CLI remains `unknown` and needs the owner's resolution.
- Not verified live: Outlook attachments (refused with `email_attachment_control_unavailable`),
  `mark_read`, and originals above 16 MB. QQ reply only targets the first inbox page. Attachments
  arrive as `application/octet-stream`.
- The Outlook mailbox record stores the internal identity; fixing that changes mailbox identity and
  needs its own design.
- After a browser restart the extension can report a tab's document as Chrome's
  `www.google.com/search/warmup.html`; once the QQ tab had no handlers until a further restart.
- The Outlook TLS timeouts on work2 recur: on 2026-11-30 Microsoft and Google hosts alternately timed out while QQ stayed reachable (§13).
- The M5 soak period was not held because M6 followed directly; rollback is a switch back to the
  previous Gateway container.
