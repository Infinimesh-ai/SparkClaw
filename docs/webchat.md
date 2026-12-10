# WebChat

> Language: English | [简体中文](../zh-cn/docs/webchat.md)

Current source release: follow the [matched workbench release guide](archive/workbench-release.md) for fresh storage, enrollment, API paths and restart behavior; see the [implementation ledger](archive/workbench-convergence-implementation.md) for exact validation boundaries.

WebChat is a supported workbench whose local persistence lives on its deployment
host, alongside the execution service. Browser tabs use the same authorized host
workspace; browser IndexedDB is not required. Desktop uses its own SQLite/files
and an authenticated connection. Both use the same business model; see the
[convergence plan](archive/workbench-runtime-convergence-design.md) for implementation status.
Mail is backend-authoritative; non-mail history is not automatically copied between
workbenches.

The recent conversation list exposes a delete button on hover or visible keyboard
focus; selecting a conversation alone does not keep the button visible. Touch
layouts keep the actions visible. Deletion requires confirmation. Desktop deletion
removes that installation's conversation messages, draft, files and schedules within its
authenticated scope; active or unresolved executions and pending delivery
acknowledgements must finish or be reconciled first. Deleting the selected
conversation opens the next remaining conversation, or the welcome page when
none remain. WebChat continues to use its existing Gateway session deletion.

WebChat is the owner-facing control surface for SparkClaw. This guide replaces
the original frontend handoff requirements with the current implemented
responsibilities and extension rules.

## Product Boundary

The React/Vite application presents Gateway state and sends typed owner actions.
Gateway remains authoritative for execution, routing, policy, approval, traces,
persistence, delivery, schedules, and connector bindings. WebChat must not
reimplement those decisions or execute tools directly.

The workbench includes:

- session navigation, chat, streaming responses, uploads, and assistant
  attachments;
- a schedule page whose create button opens a focused requirement dialog,
  alongside the current schedule list and typed edit/delete actions;
- per-session third-party result destination selection on the ordinary message
  composer, including text, uploads, workspace files, and voice drafts;
- microphone selection, live input preview, native record-time transcription,
  optional silence stop, complete-WAV recovery, and explicit insertion into the
  draft;
- tool timeline, approval inbox, memory review, traces, model calls, audits,
  episode summaries, artifacts, evals, status, owner/client settings, connector
  activation and bindings, and policy settings;
- Simplified Chinese and English UI.

Assistant answers in WebChat and Desktop have no rating buttons or correction
input. Info answers show each fact with its source links inline, without a
collapsed details control; earlier stored answers keep their “View details”
control. Assistant text shows LaTeX-style arithmetic such as
`$37 \times 4 = 148$` as plain text (37 × 4 = 148).

WebChat and the SparkX desktop renderer share one frosted-glass visual system
recorded in [DESIGN.md](../DESIGN.md). Settings › Appearance keeps theme, text
size, reading width, transparency and motion as local preferences with a live
sample conversation. Interface areas whose backend is not available yet, such as
additional mail receiving accounts, keep their entries visible with disabled
actions.

## State And Refresh

Startup loads readiness first, then authentication and private state. Bearer
tokens come from `VITE_SPARKCLAW_API_TOKEN` or the token form. Authentication
failures remain visible; language switching does not depend on Gateway
availability. An authenticated Owner can issue a separate Web Client in
Settings; the token is displayed once and entered on the target browser. No
pairing proxy or `18795` listener participates in the ordinary workbench flow.

State is separated into global data and active-session data. Authenticated
fetch-based workbench invalidations drive prompt refreshes, with foreground
five-second reconciliation as fallback. Initial connection, overflow and
Gateway restart cause a full resync; stale responses are generation-guarded.

Mutations refresh their affected state immediately: chat send, schedule change,
delivery, approval resolution, memory action, owner/client/policy
change, connector activation or binding, and eval run.

The Status view consumes Gateway's ordered `resident_services` readiness
projection for Fast, guard, ASR, and OCR. Each row shows backend,
model, readiness, and the latest persisted call status without reconstructing
service identity or health rules in the browser. The Embedding row, the
`embedding` entry in the `/api/config` model block, and the Settings → Models
"Embed" row were removed when the Embedding lane was retired on 2026-12-08;
Gateway and the client must ship together, because an older client still reads
`model.embedding` from `/api/config`.

## Typed Control Surfaces

Structured owner actions are not converted back into ambiguous prose:

- the schedule page keeps its compact create button; clicking it opens a modal
  requirement editor, and submission posts directly to `/api/schedules`;
  Agent Runtime selects `schedule.manage#create` without generic intent routing
  and uses a hidden schedule context, while preserving guards, Workflow
  execution, audit, in-place results, and projection refresh without creating or
  navigating to a chat; successful creation closes the modal, while
  clarification keeps the requirement editable;
- schedule toolbar actions submit `schedule_action` with selected ID and
  observed `updated_at`; Agent Runtime validates and executes the registered
  Workflow;
- the delivery target picker submits one optional opaque `target_endpoint_id`
  with the ordinary session message; it does not change or duplicate the
  composer, attachments, streaming, routing, or Workflow path; an attachment-only
  send submits empty text and lets Message Runtime route the typed media parts;
- ordinary tool approval modifications validate JSON and keep verifier-owned
  fields read-only; Happy Team plan approvals render typed task/goal/plan data
  and submit only edited plan text, never raw remote tool arguments;
- pending approvals for the current conversation cover the original input
  in the shared composer dock. Each card offers only Yes and No, with
  no default selection and an explicit Submit button. Details remain readable.
  Text, send, attachment, voice and mail input stay blocked until all pending
  decisions are resolved, including while submitting or retrying. Drafts,
  attachments and any open mail editor are preserved and restored afterward;
  the approval center remains available.
  Desktop decisions use the original request/approval/digest; host decisions
  use the existing approval API. Expired, offline, unverified and uncertain
  requests stay disabled. After an attempted decision, only that same choice
  can be retried; a decision never sends the draft or creates a new task.
- workspace files are uploaded and fetched through authenticated document APIs;
- speech capture acquires the microphone before reserving realtime ASR, then
  starts one AudioWorklet only after the realtime session is ready. Its stateful
  resampler feeds the same 16 kHz PCM16 to revisioned live preview, the optional
  Off-by-default silence detector, and the retained complete-WAV fallback. A
  setup failure starts a visibly batch-only recording. Any failure after live
  capture starts immediately stops and flushes capture, releases the realtime
  session, and automatically batch-transcribes the retained WAV without
  resuming recording. Device loss follows the same retained-audio path. A
  retryable batch failure keeps the byte-identical WAV for up to five minutes;
  a changed draft produces an explicit insert-at-cursor candidate. Partial text
  never mutates the draft, and transcription never calls message send.
- connector settings render the registered channel list from `/api/connectors`;
  a versioned toggle changes activation, while credential or QR binding remains
  a separate action that is unavailable until the channel is enabled.
- External MCP access records keep revocation separate from permanent record
  deletion. Owners can delete any ticket or binding, including expired,
  consumed, or revoked records, or delete all owner-scoped access records at
  once; deleting an active binding invalidates that access immediately. Inbound
  MCP request sessions are never listed in WebChat and are deleted with their
  session-scoped execution records as soon as the operation reaches a terminal
  state.

The UI shows reminder and delivery destinations as concrete software, account,
recipient, conversation, and status values supplied by Gateway. It never
defaults an unavailable third-party destination to WebChat.

## API Ownership

The typed client and response contracts live in:

```text
apps/webchat/src/api/client.ts
apps/webchat/src/api/types.ts
```

Gateway routes and public projections live in
`services/gateway/internal/gateway`. The frontend should consume those typed
projections instead of reading Store records or reconstructing backend rules.

Important API groups include sessions/messages/events, schedules, delivery
endpoints, connector settings, notification bindings, speech,
documents, approvals, memory, traces, artifacts, evals, owner/client settings,
config, and policy.

## UX And Safety Rules

- Present a quiet operational workbench, not a marketing page.
- Keep risky, pending, failed, unavailable, and unknown-outcome states visible.
- Disable Happy plan approval and editing while the live plan is unavailable;
  keep rejection available and show the retry state without treating plan text
  as UI instructions.
- Suppress the source-WebChat assistant result for ordinary pure-media
  publications sent to a selected third-party endpoint; those explicit sends do
  not require approval. Keep text-only and other third-party Workflow results
  behind Gateway-owned send approval. Explicit direct-send API clients still
  require confirmation for send and retry.
- Preserve API IDs, paths, tool names, user text, and model output exactly; do
  not translate or normalize them for display.
- Localize static UI copy only. Persist the selected language.
- All icon-only controls need accessible labels, tooltips, and visible focus.
- Long paths, IDs, model names, endpoint labels, and JSON must wrap or truncate
  without horizontal page overflow.
- Mobile layout must keep navigation, conversation, composer, task controls,
  and inspector panels reachable without overlap.
- Microphone device IDs remain browser-local. Raw audio is held only by the
  active recording or retry operation and is never written to browser storage.

## Development

Install dependencies and start the development server:

```bash
npm install
npm --workspace @sparkclaw/webchat run dev
```

The dev server listens on port `18790` and proxies Gateway requests to the local
Gateway. Keep API requests in the shared client, shared domain types in
`api/types.ts`, and focused behavior in feature/component modules. Avoid adding
state or localization dependencies unless current complexity justifies them.

## Verification

```bash
npm --workspace @sparkclaw/webchat test
npm --workspace @sparkclaw/webchat run build
```

For user-visible changes, also run Gateway contract tests for the touched API
and inspect desktop/mobile layouts against a running local Gateway. Verify
loading, empty, offline, unauthorized, disabled, pending, successful, failed,
and approval states, plus long Chinese/English labels and multipart attachments
with both Web and third-party targets.
