# JingSi Runtime v1 Provider

> Language: English | [简体中文](../zh-cn/docs/jingsi-runtime-v1.md)

SparkClaw implements the provider side of the accepted ProjectGroup-2
`JingSi → SparkClaw` Runtime v1 contract. The authority remains InfiniCenter
decision 0007 and its central JSON Schema, HTTP binding, and conformance fixtures.
This provider is separate from the removed JingSi-LAN Web presentation routes
([archived design](archive/jingsi-lan-connection-design.md)).

## Enablement

The surface is disabled by default and is served on the normal Gateway listener.
While enabled, `gateway.bind` must be a literal loopback IP. Supply exactly one
dedicated service credential through the environment or an owner-only regular
file:

```bash
export SPARKCLAW_JINGSI_RUNTIME_V1_ENABLED=true
export SPARKCLAW_JINGSI_RUNTIME_V1_BEARER_TOKEN='<random service credential>'
export SPARKCLAW_JINGSI_RUNTIME_V1_STATE_DIR='/var/lib/sparkclaw/jingsi-runtime-v1'
```

Alternatively set
`SPARKCLAW_JINGSI_RUNTIME_V1_BEARER_TOKEN_FILE`; the file must not be a symlink
and must have no group/other permissions. The token is secret-only: it is not
serialized into public configuration, responses, records, or errors.

`SPARKCLAW_JINGSI_RUNTIME_V1_MAX_CONCURRENT` bounds active Runtime v1 work to
1–64 executions (default 4). `SPARKCLAW_JINGSI_RUNTIME_V1_RETENTION_DAYS`
(`jingsi_runtime_v1.retention_days`, default 30, 0 keeps records forever, at most
3650) bounds how long terminal records and negative fences stay in the state
directory; see "Operational bounds" below.
`SPARKCLAW_JINGSI_RUNTIME_V1_ASSISTANT_NAME` (`jingsi_runtime_v1.assistant_name`,
at most 64 characters, default empty) is the name the assistant uses for itself in
the answers of JingSi executions; empty keeps SparkClaw.
`SPARKCLAW_JINGSI_MAIL_ZONE_FILE` (`jingsi_runtime_v1.mail_zone_file`, an absolute path, default
empty) turns on the copy of synchronized mail into the JingSi data zone; see "Mail in the
data zone" below. `SPARKCLAW_JINGSI_DATA_ZONE_ROOT` (`jingsi_runtime_v1.data_zone_root`, an
absolute path, default empty) lets JingSi register the mailboxes at run time instead, and
enables the `mail` actions. SparkClaw receives, parses and copies mail; no model
summarizes or classifies it. The POST actions use media type
`application/vnd.infinimesh.sparkclaw-runtime.v1+json`:

- `/v1/executions:submit`
- `/v1/executions:lookup`
- `/v1/executions:status`
- `/v1/executions:cancel`
- `/v1/execution-events:list`
- `/v1/execution-approvals:resolve` (app-chain extension, below)

## Durable reconciliation

Before any Agent Runtime work starts, Submit atomically persists the authenticated
caller/request-key binding, canonical semantic digest, stable execution ID,
authorization, bounded input, and initial accepted/queued events. Exact replay
returns that execution; drift conflicts without creating work. Lookup of a key
that has never been bound commits an irreversible `not_started` negative fence,
so a later Submit cannot revive the key. The contract forbids reusing a request
key across callers or spaces, so the key is bound to the authenticated caller and
a replay of the same key from another space conflicts instead of creating work.

Records are owner-only JSON files written by file-sync, atomic rename, and
directory-sync. They contain the bounded goal and Memory Context needed to resume
an accepted execution after a process restart, so the state directory is personal
runtime data and belongs in the same encrypted backup and access-control boundary
as other SparkClaw state. The bearer is never stored there.

On startup, nonterminal accepted/queued/running records are re-entered with the
same execution/run ID. Existing Agent runs are read idempotently. Work that cannot
be resumed safely becomes an explicit failed outcome; it is not silently replayed
under a new identity. Approval-required work remains stopped until it is decided:
through the resolve action when the submit declared `approval`, otherwise in
SparkClaw's own approval flow. Cancel intent is persisted before the active context is canceled,
and terminal cancel replay is stable.

## Authorization and output projection

The provider validates and persists the complete v1 authorization envelope on
every action. Status, events, and cancel return uniform `not_found` for an unknown
or differently authorized execution. Agent ingress receives the exact task
identity and sorted tool/data/network/approval/grant projection. Runtime tool
exposure requires an exact `tool_scope` match; `approval_policy=deny` removes
approval-requiring tools; `data_scope` and `network_scope` must cover every
effect the tool declares (see below). Per-request deadline, maximum runtime,
and maximum tool-call count only narrow the existing global Runtime policy.
`budget.max_output_bytes` is applied by the provider alone, to the result
summary; it is not projected into the run because nothing inside the run
consumes it. The contract accepts it up to 1 MiB but caps every response at
131072 bytes, so result summaries are held to 64 KiB regardless of the
requested budget.

Routing offers the model only the capabilities whose first step, and whose changing
step after a lookup, the grant covers; listing reminders does not offer creating one.
When none fits, the execution does not fail: the model answers in words from the goal,
the Memory Context and the recent messages, is told which actions this task lacks, and
says what it did not do. Requests for a reminder, a lookup or a note end this way. Only
a request whose point is an effect fails: a change that is not granted with a text that
says so and the summary code `capability_not_granted`, and a request to send something
to someone else with the summary code `external_delivery_unsupported`. A matched task
that cannot start or go on because a tool it needs is not enabled, not registered or
outside its grant fails with `tool_unavailable`. A caller may submit a new execution
with other tools, or none, for these two tool codes. JingSi keeps the owner's long-term memory, so "remember
this" is confirmed in words and calls no memory tool. A weather
question is answered in words from `weather.lookup` unless
`media.render_weather_card` is granted as well, which renders the card.

### Data and network scope

The contract lets SparkClaw only narrow `data_scope` and `network_scope`; it does
not enumerate their vocabulary. SparkClaw therefore grants nothing it cannot
classify. Every tool declares its effects in the tool registry
(`ToolDirectoryMetadata.Effects`), and the exposure boundary maps each declared
effect to the token JingSi must have granted. The token is the effect name, so
the vocabulary JingSi can grant is exactly the effect vocabulary the registry
declares. The mapping lives in one place, `jingsiscope.EffectRequirement`, and a
registry test proves every exposable static tool declares only mapped effects.

| Declared tool effect | Required scope list | Required token | Example tools |
|---|---|---|---|
| `external.read` | `network_scope` | `external.read` | `web.search`, `browser.open`, `browser.read`, `weather.lookup`, read-only MCP and LocalMind status tools |
| `external.interact` | `network_scope` | `external.interact` | `email.send`, `browser.click`, `browser.type`, `browser.close`, mutating MCP and LocalMind delegate/cancel tools |
| `workspace.read` | `data_scope` | `workspace.read` | `files.read`, `files.search`, `images.inspect`, `pdf.extract_text` |
| `workspace.write` | `data_scope` | `workspace.write` | `file.delete`, `docx.*`, `xlsx.*`, `pptx.*`, `pdf.transform` |
| `local.read` | `data_scope` | `local.read` | `reminders.list`, `observation.read` |
| `local.write` | `data_scope` | `local.write` | `reminders.create`, `reminders.update`, `reminders.cancel` |
| `local.compute` | none | none | `notify.ask_approval`, `browser.finish`, `browser.request_user` |

A tool is exposed to a JingSi execution only when it is named in `tool_scope`
and every one of its declared effects is covered. A tool that declares no effect
(`memory.*`, `shell.exec_sandboxed`, `notify.ask_approval`) or an effect outside
this table is hidden from every JingSi execution; it cannot be granted through
`data_scope` or `network_scope` at all. An unknown token in either list widens
nothing. The token `memory.context`, which the central fixtures use, names the
Memory Context JingSi supplies in the submit payload; it maps to no tool effect,
and the provider includes Memory whenever `memory_context` is present without
consulting that token.

`local.compute` is the registered pure-compute exception: such a tool needs no
data or network token but remains bound by `tool_scope`, the approval policy,
and the tool-call budget. A tool with mixed effects must satisfy every one of
them.

InfiniCenter decision 0034 is accepted. All new executions record
`sparkclaw.admission:effect_scopes_enforced`; their grant is persisted exactly as
JingSi sent it. Every declared effect must be authorized. Document preflight and
registration also require an authorized, non-approval document reader before
format sniffing or any file-content read. Missing/unknown admission and the retired
`effect_scopes_legacy` value fail closed instead of being reinterpreted.

The compatibility setting `jingsi_runtime_v1.enforce_effect_scopes` and environment
variable `SPARKCLAW_JINGSI_RUNTIME_V1_ENFORCE_EFFECT_SCOPES` are removed. Config
loading rejects either retired setting, including `false`, `true`, or an empty
environment value. Existing deployments must drain legacy executions before
upgrading and remove the setting. Terminal lookup/status/cancel/events and exact
submit replay retain their original grant and request key; no stored authorization
is migrated or widened.

JingSi's real-process gate compiled the shipping gateway and used its typed HTTP
consumer, real executor/ToolHub, file store and Linux file-access observation: one
allowed read succeeded and six denied cases never read the fixture; all seven
terminal executions reconciled unchanged after process restart, with no repeated
read and no scope-drift execution. Explicit enforcement, the default-enabled
revision and this switch-free revision passed separately. Model selection used a
deterministic mock capacity profile; this is local provider/file-tool evidence,
not a live model, external-network or GB10 acceptance claim.

Memory is included only when JingSi supplied the bounded v1 `memory_context`.
The goal remains the sole owner-intent input for risk, guard, target grounding and
message control. The Memory summary is persisted in a separate task-context field for
deterministic resume. The routing decision reads it as data, so a question that it
already answers is not taken for a lookup, and the workflow prompts carry it under an
explicit data-only marker. The decision can choose only among the capabilities the grant
covers, and the step that recognizes a delivery never sees the summary. A malicious or
merely off-topic Memory Context can therefore influence which granted capability runs,
but cannot add a return endpoint or widen tool authority. Results expose
only coarse state, bounded summary, and opaque versioned trace/artifact references;
internal paths and store identifiers do not cross this surface.

Artifact references are the attachments the run delivered with its assistant
message, that is, the workflow outputs (files, images) the owner would have
received. Each reference id is a digest of the execution id and the artifact
object identity, so a replay or a restart re-entry yields the same reference
and no store id, path or URI is exposed; `version` is `v1`, `kind` is derived
from the media type (`image`, `audio`, `file`), and `media_type` carries the
attachment content type. Attachments without a registered artifact object are
not projected. The provider emits one `artifact.available` event per reference
before the terminal event and repeats the same list in `result.artifact_refs`,
bounded to the contract's 32 entries. The contract defines no fetch operation,
so JingSi holds these references for display and reconciliation only.

## App-chain extension (draft)

With the app chain (InfiniCenter decision 0054, proposed) SparkClaw executes one
task at a time and keeps no context between tasks. The wire additions are a draft
in InfiniCenter, `contracts/SparkClaw--JingSi/drafts/v1.1-app-chain/`; the accepted
v1 files are unchanged. A submit that uses none of the new fields gets the v1
responses, events and states described above, unchanged.

### Negotiation

`payload.capabilities` lists what the caller understands: `delta`, `progress`,
`approval`, `clarification`, `result_card`, `goal_run`, `browser_placement`, `result_screenshot`. The accepted response, its replays and a bound lookup
echo the supported subset; unknown names are ignored. Each new event, state and
field appears only for the capability that covers it. A SparkClaw without the
extension rejects the unknown fields with 400 `invalid_request` and binds nothing,
so the caller may submit the same key again without them.

### Context package

`payload.context_package` carries up to 64 recent messages (oldest first, without
the current request), up to 5 attachments, the client's IANA timezone and an opaque
session reference. With it `memory_context.memory_refs` may be empty.

Recent messages stand where a conversation's history would be, in routing and in
the workflow prompts, under a heading that marks them as read-only data that never
authorizes anything. Routing sees them because references such as "the second one"
can only be resolved there; tool exposure still depends on
the grant alone. They are stored with the run, not as messages.

A JingSi run never reads history from SparkClaw's store, with or without a package,
and saves no episode summary.

An attachment's `object_ref` is the `object_id` that the link layer's upload
returned. It must name a registered object of an existing or session-less upload,
and all attachments must live in one workspace, which becomes the task's
workspace. Otherwise the execution fails with `attachment_unavailable` before a run
starts. Reading the content still needs the matching tool and data scope.

### Text and progress events

`delta` events append `text` to the answer; one with `reset: true` first discards
the text received so far. `progress` events carry `tool_name` and `tool_status`
(`started`, `completed`, `failed`), never arguments or results. They share the
execution's sequence and cursor and are durable before they are visible.
`result.summary` is the authoritative answer.

Text is written every 250 ms or 2048 bytes; after 512 stream events the interval is
2 seconds. One execution writes at most 1024 stream events and as much text as its
summary may have (`max_output_bytes`, at most 64 KiB); beyond that the text stops
early. An event page ends at about 96 KiB even when `limit` allows more.

Routing takes a few seconds and writes no event. The separate call that splits a
delivery from the request runs only when the goal names one and has at most 300
characters, because it copies the goal word by word. A caller that shows the text as it
is written should keep a short poll interval through that silence while the
execution runs; one that backs off to seconds receives a short answer in one page.

### Approvals

`execution.approval_required` and the status payload list the pending `approvals`.
An item has the field names of the link contract's approval without `session_id` and
`run_id`; `detail` omits internal keys and absolute paths, and is dropped with
`detail_truncated: true` when it is too large.

`execution-approvals:resolve` takes `approve` or `reject`, an idempotency key and
the input form's values. The decision is durable before the response; the run
continues in the background and events follow under the same execution. The same key
with the same content replays; different content is `idempotency_conflict`; an
approval that no longer waits is `approval_not_pending`. A decision recorded before
a restart is applied after it, and an action whose outcome is unknown is not
repeated (`approval_interrupted`).

Refused input values return the execution to `approval_required` with
`approval_inputs_invalid`. A rejection ends the execution as `failed` with
`approval_rejected`. Waiting does not use up `max_runtime_ms`, which starts again
with the first decision after a wait; `deadline_at` still ends the execution as
`timed_out`. Cancelling or ending a waiting execution withdraws its approvals.

What an approval cannot settle fails instead of waiting: a browser sign-in with
`interaction_unavailable` unless the caller declared `browser_placement`, a request to send the result to an external recipient
with `external_delivery_unsupported`.

### Browser placement

InfiniCenter decision ProjectGroup-2/0061 (proposed). JingSi decides where the browser
tools of an execution work; SparkClaw works there and only narrows what it was granted.

With the `browser_placement` capability a submit may carry `browser_placement`:

| Field | Meaning |
|---|---|
| `location` | `backend`, this host's browser, or `desktop`, a desktop's built-in browser |
| `device_id` | the desktop, from JingSi's authenticated device identity |
| `conversation_ref`, `task_ref` | what that desktop knows the work by: its conversation and run |

`desktop` needs all three references and `backend` takes none. Without the field the
work stays in the backend browser. The field is part of the request's identity, so a
replay with another place is an `idempotency_conflict`.

The desktop must be the owner's, connected over the link and offering its built-in
browser. This is checked at the start and again after every decision. If it is not
there when a browser tool needs it, the execution fails with
`device_browser_unavailable`. No tool falls back to the backend browser or to a direct
fetch. Work that needs no browser is not affected.

The same capability turns a sign-in or another step that only the owner can do into a
pending approval with `kind: "browser_handoff"`. `approve` means the owner has done it
and continues the same execution; `reject` ends it as `canceled`. A round of a goal has
nobody to ask and still fails with `interaction_unavailable`.

A click or an Enter that submits something to a website waits for one approval of that
action (`web_submit`); with the `deny` policy it is blocked. Which control submits is
judged from its label, its role and whether the execution filled in a field before.
Sending, paying, deleting and publishing are not opened by an approval: they stay a
`browser_handoff`, so the owner does them.

#### Pages of the backend browser

All executions without a desktop share this host's one browser session, but each
conversation (`context_package.session_ref`) sees only the pages it opened. Pages of
other conversations and of SparkClaw's own chats are left out of the page list and
refused by id, and a call that names no page works on the conversation's own page.

An execution that waits for the owner keeps its pages. After success they stay open for
10 minutes, so that the next message of the conversation can go on with them. After a
rejection, a failure or a cancellation the pages the execution used are closed. A round of
a goal and an execution without a session reference close their pages at the end. A
desktop's pages belong to one run already.

A goal that says "the current page" works on the page the conversation used last. If the
goal also gives that page's address next to it ("当前页面 https://…"), the two are one
target: the open page at that address, or a new one. Without an open page the execution
fails and asks for the address.

### Result screenshot

Draft. With the `result_screenshot` capability a succeeded execution that worked on a page
of the backend browser returns `result.screenshot`: a JPEG of the visible part of the page
it used last.

| Field | Meaning |
|---|---|
| `object_ref` | an `object_id` of the link layer, readable with `object.read` |
| `name`, `media_type`, `size_bytes`, `sha256` | as in the link contract's attachments |

The picture is stored with the owner's uploads in the workspace's `media` directory and
stays there like them. It can show anything the page shows, also what the owner is signed
in to. An execution that only searched or read pages has none, and neither has one on a
desktop. If the picture cannot be taken the result stands without it.

### Clarification

`clarification_required` is a terminal state whose status and event carry
`clarification.question`. The caller asks the owner and submits a new execution.

### Result card

With the `result_card` capability a succeeded execution gets a summary for the
caller's archive: `result.result_card`, with a title, a summary, up to 12 `items`
(each a statement of kind `fact`, `event`, `preference`, `person` or `project` that
stands on its own), `sources`, `artifact_refs` and `archive`, which says whether the
items are worth remembering.

The card is written after the execution ended, so that it never delays the answer.
Until then the status payload has `result.result_card_pending: true`; no event
announces the card, the caller asks the status again. Cards are written one at a
time, each with one call of the model operation `jingsi.result_card` and at most 90
seconds. A restart continues with those still pending. If the model fails or answers
outside the contract there is no card and nothing is pending; the result stands.

`sources` come from the run's completed tool calls, never from the model, which only
refers to them by position. URLs lose their credentials and fragment, and absolute
paths are left out. Statements that mention a verification code or a password are
dropped, and a card without items has `archive: false`. Cards are not logged.

### Goal rounds

A goal that JingSi keeps is run here one round at a time. With the `goal_run`
capability `payload.goal_run` carries the operation, the goal document, what the
caller's archive holds about earlier rounds and the mail found for its mail watch
items. The round uses the goal workflow with that document alone: it neither reads
nor writes the goal and mail tables. Web and product searches need `web.search` in
the tool scope and a network scope; without them the source is unavailable.

`result.goal_run` lists what the round changed, also when it failed: `fields` of the
goal and `items` (watch items, questions, notes, objects, records), each with the
value before and after, so the caller can keep a change of its own; new `digests`;
the setup `card`; a wish for a `review`; and excerpts of the `evidence`. Files a
record produced are written to the owner's workspace and named by `object_id`. A
round interrupted by a restart fails with `goal_run_interrupted` and no changes. A
submit and a status with a goal may have 1 MiB; every other message keeps its bound.

`POST /v1/goals:list`, `goals:move` and `goals:purge` hand the goals kept here to
JingSi once. A moved goal stays readable, has no reminder and refuses changes and
runs; `moved: false` takes it back until it is purged. An older version ignores the
mark and would run a moved goal again.

`POST /v1/owner-profile:get` gives JingSi the default owner's profile kept here:
`found` and, when there is one, `profile`. It changes nothing. JingSi imports the
name, address and preferences once and shows the channel and workspace fields, which
stay with SparkClaw.

How the `goals` domain of `domain.call` answers is recorded in
`services/link/contract/testdata/goals-domain.json`: a script of calls with the
status and the shape of each answer, written by `TestLinkGoalsDomainVectors` with
the mock model. JingSi runs the same script against its own `goals` domain and
compares. A change of an answer fails that test; rewrite the file with
`SPARKCLAW_WRITE_GOAL_VECTORS=1` and tell JingSi.

### Cleanup

The retention sweep deletes an execution's hidden session, with its messages, runs,
tool records and approvals, before its record. Traces, uploads and files the task
wrote to the workspace stay.

### Downgrade

Records of executions that use the extension contain fields that older builds refuse
to read. Before a downgrade, let them reach the retention limit or remove them. Plain
v1 records are unaffected.

## Operational bounds and logging

The provider serves nothing until the Gateway has bound its lifecycle: every
authenticated action before `Start` receives the retryable `runtime_unavailable`
Problem with `side_effects=none`, so no execution can run under an uncancellable
context or escape shutdown.

Accepted work waiting for a concurrency slot is bounded too. At most 4 ×
`max_concurrent` executions may be accepted-but-not-running (16 with the default
of 4); a first Submit beyond that receives the retryable `runtime_unavailable`
Problem with `retry_after_ms=5000` and `side_effects=none`, so nothing is
persisted, no goroutine is parked, and JingSi may retry the same key later.
Exact replays of an already accepted key still return that execution, and
durable work resumed at `Start` is admitted regardless of the bound because it
was accepted by an earlier process.

The state directory is bounded by retention. An hourly sweep bound to the
provider lifecycle (the first run happens at `Start`) deletes bound records whose
terminal outcome completed, and negative fences that were committed, more than
`retention_days` ago; each sweep removes at most 5000 records so a backlog drains
over several sweeps. Nonterminal work (accepted, queued, running,
approval_required) is never swept. Deleting a record forgets its key: a later
Lookup of a swept key commits a fresh `not_started` fence with the same
deterministic fence ID, and a later Submit is treated as a first request. The
contract itself puts no time bound on reconciliation, but JingSi only resolves an
unknown Submit through Lookup, keeps it blocked until a `bound` or `not_started`
outcome arrives, and binds accepted executions atomically. The window therefore
only has to exceed the longest outage during which JingSi could still be holding
an unreconciled key; 30 days covers that with a wide margin, and operators who
must honor the fence indefinitely set the knob to 0 and accept unbounded growth.

Operational lines go to the process `slog` logger. Bearer rejections log a running
failure count and the remote address, never the presented credential; idempotency
conflicts log the request ID, request key and a reason code (`negative_fence`,
`authorization_drift`, `semantic_drift`); durable-record persist failures log the
operation and the opaque record ID; each terminal outcome logs the execution ID,
outcome and event count. No line carries the goal, the Memory Context, a result
summary or the bearer, as the contract requires of logs.

## Evidence and remaining boundary

`internal/contracttest` checks the central conformance manifest, HTTP binding,
and fixtures, then drives every fixture message through a real provider over
HTTP under the binding's method, path, media type and request-key header, and
maps each central assertion name to a concrete check (an unmapped name fails
the gate). It resolves the manifest from `SPARKCLAW_JINGSI_CONTRACT_MANIFEST`
first and otherwise from a sibling `InfiniCenter` checkout; when neither is
present on a fresh clone, the gate skips instead of failing `go test ./...`.

CI uses an InfiniCenter read-only SSH deploy key: register the public key under
InfiniCenter's Deploy keys without write access, and store its private key in
SparkClaw's Actions secret `INFINICENTER_SSH_KEY`. The hub checkout uses
`ssh-key` with `persist-credentials: false`; only a presence flag, not the private
key, enters the job environment. Main pushes and same-repository pull requests
fail if the key is absent. Fork pull requests have no repository secrets and skip
the central gate. A separate `Run the central JingSi contract gate` step runs
`go test -count=1 -v ./internal/contracttest`, so CI records every central case
without relying on a cached package result. This replaces the previous
`INFINICENTER_TOKEN` checkout; a personal access token is no longer required.

Provider tests cover exact replay/drift, durable negative fences across restart,
lost-response lookup, monotonic event pages, uniform authorization, idempotent
cancel, dedicated bearer routing, `return_nowhere`, data-only Memory Context,
opaque artifact reference projection, and dispatch into the existing Agent
Runtime. JingSi additionally owns a development
gate that starts PostgreSQL 18, IMMS, SparkClaw, JingSi and a real JingSi-Node
process independently, then proves successful Task result reconciliation,
Observation writeback and origin notification/ACK. This evidence does not prove
production credential provisioning, power-loss recovery, real networking, or
GB10 physical acceptance; those remain cross-repository exit gates.

## Mail in the data zone

With a registration file, the gateway copies synchronized mail into the `mail/` directory of the
JingSi data zone. The file is written by JingSi's deployment:

```json
{"schema_version": 1, "mailboxes": [{"address": "*", "directory": "/data-zone/v1/spaces/<space_id>/mail"}]}
```

`*` matches every address without an entry of its own; a mailbox that matches nothing is not copied.

- The gateway's store stays the source of truth for the workbench. The copy runs after a store
  write, on its own goroutine, and never fails or delays synchronization.
- A mail is listed as soon as it is discovered (`body_state: pending`) and again when its body is
  parsed: `message.eml`, `body.json` and the attachments are complete before the `ready` row.
- What has been written is read back from the zone. Every start and every hour compares the store
  with the zone; a failure is retried every 30 seconds.
- Nothing is written while the zone has no `MANIFEST.json`, because then it is not mounted.
- Deleting a conversation writes tombstones and removes the files, also after a crash in between.
  Cleaning up sources removes the original and the attachments and keeps the text, as in the
  workbench. A mail that the store does not know is never removed from the zone.
- Logs carry a cause code only.

### Registration and control by JingSi (draft)

With `SPARKCLAW_JINGSI_DATA_ZONE_ROOT` set, JingSi keeps which mailboxes are received. Until its
first registration arrives the file above stays in effect; without the setting the actions
answer 404.

| Action | Payload | Result |
|---|---|---|
| `/v1/mail-registration:apply` | `version`, `mailboxes` (`provider`, `directory`, `enabled`) | `applied`, `version` |
| `/v1/mail:status` | none | registration states, mailboxes, open warnings, capacity |
| `/v1/mail:sync` | `mailbox_id` | as the mail window's sync request |
| `/v1/mail:warnings` | `mailbox_id`, `cursor`, `limit` | `items`, `next_cursor` |
| `/v1/mail:delete` | `operation_id`, `mail_ids` (1–100) | `deleted_mails`, `freed_bytes` |
| `/v1/mail:cleanup` | `operation_id`, `mail_ids` (1–100) | `purged`, `freed_bytes` |

- A registration replaces the whole set. An older version, or the same version with other content,
  is answered with `applied: false` and the version in effect. It is stored in
  `<workspace>/email/.mail-zone-registration.json`.
- `directory` must be `spaces/<space_id>/mail`; it is joined to the configured root.
- Switching off happens before the answer. Switching on confirms the account in the browser in the
  background; the status reports `applying`, `applied` or `failed` with a reason code.
- A mailbox that is switched off gets no new mail in the zone. Its mail there stays, and can still
  be deleted and cleaned up.
- Refusals: `mail_conflict` (a reply to the mail is being sent), `mail_receiving_paused`,
  `mail_incremental_unqualified`.

The answers of the App's mail methods are recorded in
`services/link/contract/testdata/mail-domain.json` by `TestLinkMailDomainVectors`
(`SPARKCLAW_WRITE_MAIL_VECTORS=1` rewrites it). JingSi compares its own answers with it.

The code is in `internal/mailzone`, `internal/jingsiruntime/mail.go` and
`internal/emailmanagement/jingsi_mail.go`.
