# Link Contract `sparkclaw.link.v1`

> Language: English | [简体中文](../zh-cn/docs/link-contract.md)

Date: 2026-11-19. Status: implemented. This is the specification of the transport-neutral contract in [Client link layer design](client-link-layer-design.md) section 3.1. The Go definitions are in `services/link/contract`; conformance vectors are in `services/link/contract/testdata/vectors.json`, and every client implementation (Go, Java/Kotlin, Swift) checks itself against them.

## 1. Frames

Every message is one JSON object, one frame:

| Field | Kinds | Meaning |
|---|---|---|
| `type` | all | `hello`, `request`, `response`, `event` or `cancel` |
| `id` | all | 1–128 bytes, no NUL or newline. A response carries its request's id |
| `hello` | hello | See section 2 |
| `op`, `params` | request | Operation name (≤ 96 bytes) and its parameters |
| `ok`, `result`, `error` | response | `ok` is required; a failure carries `error` |
| `topic`, `subscription`, `data` | event | `topic` is required |

An encoded frame is at most 600 KiB. Large objects use the chunked object operations (≤ 256 KiB raw per chunk).

A frame with an unknown `type`, or without its required fields, is invalid. A request whose `op` is unknown, or not available to this device, is answered with `unsupported_capability`, and **the connection stays open**. Unknown fields in `params` are ignored, so a newer client keeps working with an older backend.

Request ids sent by the backend (reverse calls) start with `s`; clients must not use that prefix.

## 2. Hello

The client sends `hello` first. It carries:

- `versions`: the versions it speaks;
- `profile`: `duplex` or `pull`;
- `device`: the device's conditions, as `{"class","name","app","conditions":{"browser_surface","attachments","microphone","screen"}}`;
- `reverse`: the reverse operations it serves.

The backend answers with a `hello` frame that carries:

- `version`;
- `profile`;
- `features`: the operations available to this device, computed by rule 3.9 from the conditions and profile;
- `principal`: `owner_id`, `device_id`, `class`, `name`;
- `server_time`;
- `reverse`: the accepted reverse operations;
- `lan`: the backend's LAN connector now, as `{"endpoints":[...],"tls_pin"}`; absent when the backend has none. It is the same on both transports. A device keeps it as its LAN candidates, so it finds the LAN from a Relay connection.

The reply does not depend on the transport: the same device gets the same `features`, `principal` and `reverse` over the LAN and over the ISCP Relay.

Device class comes from the console record. A hello whose class differs from that record is refused. Class also bounds what a device may claim:

- only a desktop keeps the browser surface;
- a watch gets no attachment transfer;
- a service keeps no conditions at all.

A repeated hello gets the same reply.

## 3. Profiles

| Profile | Connection | Live output |
|---|---|---|
| `duplex` | Long-lived. Events are pushed and reverse calls are possible | `run.subscribe` |
| `pull` | Request and response only. No subscriptions and no pushed events | Poll `run.status` |

Events only accelerate. Everything an event delivers can also be read with `sync.changes`, `session.messages` and `run.status`.

In the current clients the pull profile still opens one connection while the app is in the foreground. The backend neither pushes nor accepts subscriptions on it.

## 4. Operations

### Device classes

The class is the console device type: `desktop`, `phone`, `watch` or `service`. A `service` is a non-interactive owner device, an MCP client such as LocalMind.

Every operation names the classes that may call it:

| Class | Operations |
|---|---|
| `desktop`, `phone`, `watch` | Every operation except `mcp.dispatch` |
| `service` | `ping`, `device.describe` and `mcp.dispatch` only |

The backend applies this rule to every request, whatever the device claims. Any other request is answered with `unsupported_capability` and `reason: class_not_allowed`, and the connection stays open. `features` in the hello reply and in `device.describe` list only the operations the class may call.

### Core

Every conversation operation acts only on the calling device's own conversations, the ones it created with `session.create` ([design 4.4](client-link-layer-design.md)). Another device's conversation, or one created by the host WebChat or a message channel, answers `not_found`; `session.delete` on it answers `deleted: true` and removes nothing.

| Operation | Params → result | Notes |
|---|---|---|
| `ping` | — → `{time}` | Liveness |
| `device.describe` | — → `{principal, features, domains, backend}` | |
| `sync.changes` | `{cursor, limit}` → `{sessions[], cursor, more, scope}` | This device's headers with `revision > cursor`, ordered by revision. A tombstone has `deleted: true`. Revisions are shared by all devices, so the ones a device sees have gaps. `scope` is `device`; a client whose cache was built under another scope, or without one, clears its conversation cache once and reads again from cursor 0 |
| `session.create` | `{title, client_request_id}` → header | Idempotent by `client_request_id` |
| `session.rename` | `{session_id, title}` → header | |
| `session.archive` | `{session_id, archived}` → header | |
| `session.delete` | `{session_id}` → `{session_id, deleted}` | Deleting twice succeeds. Uploaded attachments are deleted with the conversation |
| `session.messages` | `{session_id, before_seq?, after_seq?, limit}` → `{session, messages[], more}` | Oldest first. `before_seq: 0` returns the latest page |
| `message.send` | `{session_id, client_message_id, content, attachments[], client_timezone, client_presentation?, replay_only?}` → `{message, run_id, replayed}` | The same `client_message_id` replays. With `replay_only` the backend only answers whether the message arrived: the original reply, or `not_found` with `not_sent` when it never did; it never starts a late run. A second send while a run is in progress returns `busy`. A desktop may declare `client_presentation {schema_version, schedule_show, timezone, requested_at, local_conversation_id}`; the backend may then answer with `extra.client_action` (`schedule.show`) in the final message instead of reading local schedules |
| `run.subscribe` | `{session_id}` → `{subscription, status}` | duplex only. The current snapshot first, then `run` events |
| `run.unsubscribe` | `{session_id}` → `{ok}` | duplex only |
| `run.status` | `{session_id}` → RunStatus | `state`: `idle`, `running`, `approval_pending`, `completed`, `failed`, `cancelled` or `blocked`. Also carries `preview`, `progress`, `final_message`, `pending_approvals` and `seq`, the last run event the snapshot includes. A finished run is answered from the stored conversation |
| `run.cancel` | `{session_id, run_id?}` → RunStatus | |
| `approval.list` | `{session_id?, pending?}` → `{approvals[]}` | Only approvals raised in this device's conversations; `approval.resolve` accepts only those |
| `approval.resolve` | `{approval_id, decision: approve\|reject, inputs?, idempotency_key}` → `{approval}` | |
| `session.search` | `{query, limit?}` → `{results[]}` | Case-insensitive substring match on this device's conversation titles and message content. `query` is trimmed, 1–200 characters, else `invalid_request`; `limit` defaults to 20, at most 50. Each result is `{session, message?, snippet}`, newest first: one per matching message, plus a title-only result (no `message`) for a conversation whose title matches and none of whose messages do. `snippet` is about 80 characters around the first match, with `…` where cut. A watch gets the trimmed message projection |
| `device.push.register` | `{token, environment: sandbox\|production, topic, titles}` → `{registered, delivery}` | Registers this device's APNs token (64–200 hex characters); `token: ""` unregisters. `topic` is the app's bundle id. `titles` lets notifications carry the conversation title. `delivery` is `apns`, or `unconfigured` when the backend has no APNs key and pushes will not arrive. Registrations survive restarts and are dropped when the device is revoked |
| `device.push.activity` | `{session_id, token, started_at}` → `{registered, delivery}` | Registers an ActivityKit push token for one of this device's conversations (`token: ""` removes it). `started_at` is the activity start in seconds since 2001-01-01 and is echoed as content-state `startedAt`. Needs an earlier `device.push.register` (an empty token is enough) for the topic and environment |

### Objects (device condition `attachments`)

| Operation | Notes |
|---|---|
| `object.upload.begin` | Params: `{upload_key, name, size, content_type, sha256, session_id}` or, for a business domain's object, `{…, purpose}` without `session_id`. Returns `{upload_id, received, chunk_size}`. The same `upload_key` resumes the upload |
| `object.upload.chunk` | Params: `{upload_id, offset, data}`, where `data` is base64 |
| `object.upload.commit` | Verifies the SHA-256 and returns `object_id` |
| `object.describe` | Does not require the `attachments` condition |
| `object.read` | Params: `{object_id, offset, length}`. Returns `{object, offset, data, eof}` |

A domain object (uploaded with a `purpose`, or returned by a domain method) belongs to the device that uploaded or received it, is read only by that device, never enters a workspace and expires after 24 hours. Its id is a UUID. Purposes in use: `mail_send_attachment`, `speech_recording`, `domain_args`, `domain_result`, `mail_attachment`.

Quotas:
- at most 25 MiB per file;
- at most 8 unfinished uploads per device;
- at most 512 MiB staged in total;
- staged uploads expire after 24 hours.

### Business domains

`domain.call` takes `{domain, method, args, args_object?, idempotency_key?, replay_only?}` and returns `{result}`.

- `method` is a typed domain method, for example `mail.conversations.list`; `domain` is its first segment. `device.describe` lists the domains the backend serves.
- `args` are the method's own typed fields. The records a desktop route names (a mail, a conversation, a binding) are fields too, never a path. Unknown fields are ignored.
- Arguments larger than one frame are uploaded first as a domain object of purpose `domain_args`; `args_object` names it instead of `args`. The call and its receipt are those of the arguments.
- Mutations need `idempotency_key`, a UUID. The backend records the attempt before it runs, and a retry with the same key gets the original result, `conflict` (the same key with other content) or `outcome_unknown` (the attempt started and never finished). It never runs twice.
- `replay_only: true` answers only the original outcome of a mutation and never starts it: `not_found` with `not_sent` means it never ran.
- Each method names the device classes that may call it. Today every method is open to `desktop`, `phone` and `watch` only. A method the caller's class may not call answers `unsupported_capability` with `reason: class_not_allowed`. `device.describe` lists only the domains that have a method the class may call.

Two result shapes:

- **Typed results** (`medicine`, `notifications`, `speech`, `browser`, `mcd`): the method's value. A failure is a link error whose `reason` is the domain's own (for example `medicine_sync_reset_required`); a model outage is `backend_unavailable` with the message 模型暂时不可用.
- **Domain results** (`settings`, `mail`, `presentation`, `xfeed`): `{status, body, body_object?}`, the status and JSON body the host WebChat answers the same business call with, which the desktop's original screens read unchanged. A file or a body larger than one frame comes back as `body_object`, a domain object read with `object.read`. A business failure is a result with its status (for example `409 revision_conflict`); link errors stay for the call itself.

| Domain | Methods |
|---|---|
| `medicine` | `medicine.sync`, `.operations.get`, `.items.create`, `.items.update`, `.items.delete`, `.items.batch`, `.import`, `.recognize`, `.parse` |
| `notifications` | `notifications.list` `{limit?, after?}` (with a sealed `watermark`), `.read` `{id}`, `.read_all` `{watermark}` |
| `speech` (condition `microphone`) | `speech.status`, `.transcribe` `{session_id, request_id, language, audio_object}`, `.cancel`, `.session.open`, `.session.frame`, `.session.events`, `.session.finish`, `.session.cancel` |
| `browser`, `mcd` (condition `browser_surface`) | `browser.receipt`, `browser.reconcile`; `mcd.session.provision`, `.revoke`, `.status` |
| `settings` | `settings.owner.get`/`.patch`, `.connectors.list`/`.patch`, `.integrations.list`, `.credentials.add`/`.activate`/`.check`/`.delete`, `.bindings.list`/`.start`/`.get`/`.poll`/`.revoke`/`.login`, `.browser.get`/`.save`/`.check`/`.delete`, `.mcp.catalog`/`.transports`/`.tickets.*`/`.bindings.*`/`.records.delete` |
| `mail` | `mail.providers.*`, `.intake.update`, `.intake.reconcile`, `.mailboxes`, `.sync`, `.attachment`, `.message`, `.conversations.*`, `.pending`, `.notifications`, `.interaction`, `.sent_sources`, `.sender_rules.*`, `.verification`, `.render_preview`, `.file`, `.presentations.*`, `.compose.capabilities`, `.sync.*`, `.drafts.*`, `.send`, `.replies.polish`, `.source.cleanup`, `.classification`, `.assignment`, `.viewed`, `.reanalyze` |
| `presentation` | `presentation.config`, `.owner`, `.ready` |
| `xfeed` (needs the host browser's Automation Script MCP) | `xfeed.list` `{generation?, after?, refresh?}` → `{source, generation, offset, posts[], next, has_more, loading, refreshing, fetched_at?, error?: {code, message}}`: one page (10) of the owner's X 推荐 timeline from what Gateway holds; `refresh` (or a feed older than 10 min) reads it again from the top as a new `generation`, and a page that ends within 5 posts of what is held reads X's next page in the background. `xfeed.replies` `{id, after?}` → `{id, focal?, offset, replies[], next, has_more, loading, fetched_at?, error?}`: one page (20) of a post's replies, read when the post is opened and page by page at the end; each reply carries `thread_id`, `depth` (0 replies to the post, 1 continues its thread) and `more_in_x` on the last shown reply of a longer thread. `after` is Gateway's position (the `next` of the page before); `offset` 0 for a `generation` that is gone means start over. The phone asks again while `loading`/`refreshing`. Error codes: `x_signed_out`, `x_rate_limited`, `x_not_visible`, `x_tab_missing`, `x_script_unavailable`, `x_timeout`, `x_format`, `x_read_failed`, `x_unavailable`. A post's `avatar_key` and `media[]` (`{kind: photo\|video\|gif, width, height, duration_ms?, thumb, large, video?, video_too_large?}`) are `xm_` keys, never X addresses: `xfeed.media` `{key}` → `{key, state: ready\|loading\|failed, object?: {object_id, size, content_type, sha256}, error?}` fetches one from X's CDN into Gateway's cache (thumbnails and avatars of every answered page are prefetched), and `object.read` reads the `object_id` (the key itself). Media error codes: `x_media_unknown`, `x_media_gone`, `x_media_too_large`, `x_media_failed`. See [X feed media](xfeed-media-design.md). `xfeed.reply` `{request_id, post, to?, text}` → `{request_id, state: sending\|sent\|failed, reply?, index?, error?}` posts a reply to `to` (default `post`) through X's own reply box; the phone asks again with the same arguments until `sent`/`failed`, a `request_id` is never sent twice, and `index` is where the reply was put in the post's replies (-1 unknown). Reply error codes: `x_reply_too_long`, `x_reply_rejected`, `x_reply_unconfirmed`. See [Replying to X posts](xfeed-reply-design.md) |

The settings owner, connector and integration values come as `{revision, value}`; a change carries the `expected_revision` it was made against and a stale one answers `409 revision_conflict`.

A receiving change (`mail.intake.update`) whose reply was lost and whose attempt is unknown is settled with `mail.intake.reconcile` `{idempotency_key, original}`, where `original` is the change's own arguments: the mailbox tells whether it was applied, and that answer becomes the change's receipt (`{state: "completed", idempotency_key, response}`). A login attempt whose provider failed (`mail.providers.login`) stays `outcome_unknown`, since the login window may have opened.

### MCP access (class `service`)

A `service` device reaches SparkClaw's MCP access with one operation. It carries one MCP JSON-RPC message per request, unchanged in both directions.

| Operation | Params → result |
|---|---|
| `mcp.dispatch` | `{message, deadline_ms?, idempotency_key?}` → `{message?}` or `{part}`; `{continue: {response_id, offset}}` → `{part}` |

The request:

- `message` is one JSON-RPC 2.0 object, a request or a notification. A batch, or anything else, answers `invalid_request`.
- `deadline_ms` is how long the backend has for the message, counted from when it receives the request. It is at most 900000 (15 minutes). Absent, the MCP access applies its own default. A relative deadline keeps the two clocks out of it.
- `idempotency_key` names a `tools/call` across retries: the same key returns the original operation and never starts a second one. Absent, the backend derives a key from the link connection and the JSON-RPC id, so a retry on a new connection needs the key.

The result:

- `message` is the JSON-RPC response, unchanged. A notification gets `{}`.
- A response larger than 512 KiB comes in pieces. `part` is `{response_id, size, sha256, offset, data, eof}`: `size` and `sha256` (hex) are those of the whole response, and `data` is base64 of at most 256 KiB. The device asks `{continue: {response_id, offset}}` with the next offset until `eof`, then checks the size and the digest.
- The backend holds a large response for 2 minutes after its last read, at most 4 per device; only the device that received it reads it. An unknown or expired `response_id` answers `not_found`.

MCP's own failures are JSON-RPC errors inside `message`: no binding, an invalid ticket, an unknown method or tool. Link errors are only for the call itself:

- `unsupported_capability` with `reason: class_not_allowed` when the caller is not a `service`;
- `invalid_request` for a message that is not one JSON-RPC object, or a `deadline_ms` out of range;
- `unauthorized` with `reason: mcp_path_disabled` when the Settings switch for the path the call came on is off ("ISCP access" for the Relay, "LAN access" for the LAN);
- `unauthorized` when the device is no longer a trusted `service` in the console directory;
- `backend_unavailable` when the MCP access is not running.

The backend maps the caller to the MCP peer identity:

- domain: the MCP domain that Settings issues tickets for (the console domain when none is configured);
- device: the device ID;
- key thumbprint: the device's fingerprint in the console directory;
- session: the identifier of the link connection.

Tickets, bindings, execution and approvals stay those of the MCP access. A device binds by redeeming a ticket issued in Settings with the JSON-RPC method `sparkclaw/access/redeem` `{ticket}`. Revoking the device in the console closes its connections at once; revoking the binding in Settings refuses its calls at once.

An MCP client does not speak the link protocol. It starts `link-helper` as an ordinary local MCP server over stdio:

- `link-helper -state DIR [-name NAME] mcp-join` joins the domain as a `service`, with the access credential read from stdin;
- `link-helper -state DIR mcp-redeem` binds the device with a ticket read from stdin;
- `link-helper -state DIR [-mcp-deadline D] mcp` serves newline-delimited JSON-RPC on stdin and stdout. Each message goes out with `mcp.dispatch` over the LAN or the ISCP Relay, whichever is up. A notification gets no output. A failed link call becomes a JSON-RPC error with code -32000 (-32600 for an invalid message) and `data: {link_code, reason?, retryable?}`. A retryable failure is sent again with the same idempotency key.

### Projections

`projection.snapshot` and `projection.activity` replace `phone.snapshot.get` and `phone.activity.list`.

### Device projection

For a watch the backend trims the data it returns:
- message text, trimmed to plain text of at most 2000 characters;
- list previews, at most 120 characters;
- attachments, file names only;
- history pages, at most 20 messages.

### Push notifications

When a run in a conversation finishes as `completed`, `failed`, `blocked` or `approval_pending`, the backend pushes to the device that owns the conversation, if it registered with `device.push.register` and is still trusted. Nothing is sent without `SPARKCLAW_APNS_KEY_FILE`, `SPARKCLAW_APNS_KEY_ID` and `SPARKCLAW_APNS_TEAM_ID` (token-based APNs authentication). Delivery is asynchronous and never delays the run.

The alert (`apns-push-type: alert`, the registered topic, priority 10, collapse id the session id) carries no message text, tool arguments or account data:

```json
{"aps": {"alert": {"title-loc-key": "jingsi.push.title", "loc-key": "jingsi.push.completed"}, "sound": "default", "thread-id": "jingsi.run"}, "jingsi_session": "<session id>"}
```

`loc-key` is `jingsi.push.completed`, `jingsi.push.failed` (also for `blocked`) or `jingsi.push.approval`. With `titles: true` the alert has `title` (the conversation title) instead of `title-loc-key`.

If the device registered a Live Activity for the conversation, the backend also ends it (`apns-push-type: liveactivity`, topic `<topic>.push-type.liveactivity`) and then forgets the activity token:

```json
{"aps": {"timestamp": 1800000000, "event": "end", "dismissal-date": 1800000900, "content-state": {"status": "completed", "title": null, "startedAt": 785000000.5}}}
```

`status` is `completed`, `failed` or `approval`; `title` is the conversation title with `titles: true`, else `null`; `startedAt` echoes `started_at`. An approval has no `dismissal-date`. A token APNs answers with 410, `BadDeviceToken` or `Unregistered` is forgotten.

## 5. Events

| Topic | Data |
|---|---|
| `run` | `{session_id, run_id, seq, kind: state\|delta\|progress\|final, text?, status?}`. `seq` increases by one per event of a conversation, across runs; one subscription receives them in order. A gap means events were lost: read `run.status` again |
| `sync` | `{cursor}`: one of this device's conversations changed; call `sync.changes` |
| `approval` | `{pending}`: the set of pending approvals in this device's conversations changed |
| `domain` | `{domains[]}`: a business domain's state changed (for example `settings`, `mail`, `medicine`); read it again |
| `device` | `{state: "revoked"}`: sent right before the backend closes the connection |

## 6. Errors

`error` is `{code, message, retryable, not_sent?, reason?}`. `not_sent` means the request never reached a handler (no path was up, the frame could not be written, or the backend refused it before running it): it had no effect and may be sent again. `reason` is a business domain's own reason, or one of the link's: `class_not_allowed` (section 4, Device classes) and `mcp_path_disabled` (MCP access). The codes are:

- `unsupported_capability`
- `invalid_request`
- `not_found`
- `conflict`
- `unauthorized`
- `revoked`
- `backend_unavailable`
- `too_large`
- `busy`
- `cancelled`
- `internal`
- `quota_exceeded`
- `timeout`
- `outcome_unknown`: a retried mutation whose original attempt started and never finished. It is never run again; the client reconciles the business state

`backend_unavailable` means the backend is unreachable. Clients fail the operation at once and queue nothing (design 3.12). A request that was sent but got no reply is retried with the same idempotency key, only to learn its outcome.

## 7. Reverse calls

A desktop with a built-in browser declares these reverse operations at hello:

- `browser.controller.status`, `.acquire`, `.execute`, `.release` and `.chunk`;
- `mcd.account.ensure`;
- `mcd.checkout.prepare`, `.commit` and `.abort`;
- `mcd.operation.status`;
- `mcd.orders.query`.

The backend sends `request` frames with `s`-prefixed ids, and the client answers with `response` frames. The bodies are unchanged from the previous transport.

## 8. Transports

### 8.1 LAN connector

The LAN connector speaks WebSocket over TLS at `wss://<host>:<port>/link/v1`, with subprotocol `sparkclaw.link.lan.v1`. The client pins the backend's certificate with `tls_pin`, the base64url SHA-256 of the leaf certificate's DER, published by the console as part of the host record.

Before any link frame, the two sides exchange:

1. The server sends `{"type":"challenge","version","host":<backend device id>,"nonce"}`.
2. The client checks `host` and answers `{"type":"auth","device_id","proof"}`. The proof is an ISCP device proof with audience = the backend's device id and challenge = `sparkclaw.link.lan:` + nonce.
3. The server checks the proof against its local copy of the device directory. It answers `{"type":"authenticated","principal"}` or `{"type":"error","code","message"}`.

After that, each WebSocket text message is one link frame.

The server pings every 10 seconds and closes a connection that sent nothing, not even a pong, for 35 seconds. The client closes a connection it heard nothing on for 40 seconds.

### 8.2 ISCP Relay

Each device holds one end-to-end ISCP session with the backend. All payloads are ISCP secure envelopes:

| Payload type | Encryption | Content |
|---|---|---|
| `sparkclaw.link.grant.v1` | Plaintext | The device's current Grant. Sent before Hello on every handshake |
| `iscp.session.hello.v2` / `iscp.session.ready.v2` | Plaintext | Standard ISCP handshake; the device's Hello names the Grant |
| `sparkclaw.link.frame.v1` | Encrypted | One link frame |
| `sparkclaw.link.reset.v1` | Plaintext | `{reason}`; the device must handshake again. Reasons: `unknown_session`, `grant_invalid`, `revoked`, `superseded`, `backend_lost` (the host lost its Gateway stream for the session, and with it the session's subscriptions) |

The backend checks the following on every frame:
- the Grant against the console signer: subject, audience, permission `sparkclaw.link`, the Relay, expiry and revocation epoch;
- the device against the directory.

A device handshakes again after a reset, after its Grant is renewed, and at most every 6 hours.

### 8.3 Connector socket

The ISCP connector opens one Unix-socket connection to the Gateway per device session. Each message on the socket is a length-prefixed frame: a 4-byte big-endian length followed by the payload.

The first exchange is an attach:
1. The connector sends `{"device_id","transport","session_id"}`.
2. The Gateway answers `{"ok","code","message","principal"}`.

Link frames follow. If the Gateway restarts, the connector attaches again and replays the device's hello.
