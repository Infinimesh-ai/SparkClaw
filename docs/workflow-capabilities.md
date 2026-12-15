# Workflow Capability Matrix

> Language: English | [简体中文](../zh-cn/docs/workflow-capabilities.md)

This document is the user-visible capability inventory for the Workflow runtime.
It describes only registered Workflow Profiles that can currently be selected
and completed. A ToolHub tool being registered does not by itself make a feature
available.

## Shared Execution Contract

- Every natural-language owner question enters the same semantic graph through
  one direct Fast decision. Fast receives the question plus bounded typed context
  and routes to one eligible candidate, asks to clarify between two, or returns
  `no_route`, without rewriting the request or selecting resources. Grounding
  then admits at most one Catalog-validated leaf.
- Each Workflow profile selects its execution lane. Document read/edit model
  calls currently use Fast; other profiles retain the Deep default.
- Conversation context, attachments, ToolResult messages, observation ordering,
  compaction, grounding, and channel delivery continue to use the shared runtime
  pipeline.
- Workflow plans contain no Skill IDs and Workflow execution loads no Skill text.
  The versioned profile, active capability scope, argument bindings, ToolHub
  metadata, and Policy are the complete execution boundary.
- Model-tool nodes freeze `observation.read` as a generic support requirement.
  It uses normal directory selection and scope validation, is limited to two
  executions per stage, and cannot advance the business workflow. Existing
  persisted revisions resume without gaining this support capability.
- Bound queries, URLs, workspace paths, locations, output paths, and outcome refs
  are materialized from persisted state. A model cannot replace them during a
  later stage.
- A matched Workflow failure is explicit. It never falls back to a generic
  executor or a different capability. Internal diagnostics remain in audit;
  public results expose only stable safe messages and typed failure codes.
- An `unmatched` route terminates as `router.blocked`; it does not expose
  tools or a fallback executor.
- A browser, weather, or document request outside the current profile revision
  is changed from `unmatched` to `blocked`; there is no legacy fallback to
  recover through.

## Current Profiles

| Capability / profile | What it can do | Fixed execution path | Current boundary |
|---|---|---|---|
| `conversation.answer` r3 | The `answer` variant answers greetings, stable common knowledge, simple explanations, creative writing, and reasoning over owner-supplied content. It cannot search after routing, so facts that may have changed since model training and owner-specific medication, legal, labor, tax, or financial decisions route to search instead. The `publish` variant returns ordinary ordered image, audio, and file parts. An inbound MCP conversation can identify existing workspace media by relative path, exact basename, or an incomplete filename description. | `detect_response_media` first freezes the unverified locator and pauses for owner approval before any workspace lookup. After approval it resolves and freezes `none`, `selected`, `clarify`, or `blocked`; then `answer` either performs one no-tool model answer or deterministically publishes the frozen content. Exact basename lookup is case-sensitive; a miss or incomplete name uses the shared bounded filename-only search and selects its stable Top-1. The result can combine answer text with the frozen media. | The external MCP surface exposes only `sparkclaw.conversation.send`, not `files.search` or Catalog leaves. One workspace-data approval binds the MCP identity, owner authorization, locator, Workflow, output class, and return route; delivery adds no second approval. Inbound MCP runs do not inherit prior session context or cached derivatives. Pre-approval processing performs no file/index lookup and accepts no absolute path. The answer node cannot search or substitute a resource, and hash/size changes block the whole multipart result. Human-explicit text or media sends gain no destination-only approval. |
| `browser.internet_search` r2 | Search public information that needs external evidence from a frozen query: current Internet state, facts that may have changed since model training even without a time word (officeholders, software and API support or versions), owner-specific medication, legal, labor, tax, or financial decisions, and explicit verification, citation, or original-source requests, including historical ones. Weather warnings, news, official-source discovery, comparison, and air-quality research also use this general search path. The frozen query appends the client date only for the owner's own non-negated present-time wording, never for topic words, an explicit calendar date, a historical scope, or a different calendar year. | One `web.search` call, currently backed by Infinimesh Info when enabled, followed by deterministic rendering of the validated aggregate. Info-returned fact, conflict, viewpoint, and source order is preserved; no second ranker, synthesis pass, page read, or model finalizer runs after the result. | It does not open result pages, read a known URL, operate a signed-in browser, or turn a direct weather request into a card. Every rendered claim keeps its own valid source-ID edges. Freshness, uncertainty, linkless citations, and projection omissions remain explicit; upstream next-action advice cannot control the Workflow or answer. |
| `browser.weather` r2 | Produce one weather PNG for an explicit location. The card uses normalized current conditions and temperature, the matching daily low/high range, and up to five available future hourly entries. | `weather.lookup` -> `media.render_weather_card`. The frozen route location is bound to a typed `POST /v1/info/weather` request; the render stage receives only the completed lookup ref. | Infinimesh Info is the only weather source and fixed metric units are mandatory. Malformed, incomplete, unsupported-unit, or unauthorized responses fail without generic query/search or parsing fallback. Coordinates, AQI, and alerts are not projected into the card payload. Text-only weather, missing location, warnings/news/source comparison, and air-quality research are outside this profile. |
| `browser.automation` r3 | Acquire exactly one explicit HTTP(S) URL, runtime-registered destination, or named public website in a Bridge-allowlisted task tab, prove it with background and handed-off snapshots, and leave the verified handed-off result open. The existing destination registry remains the first lookup path; a named registry miss uses the first safety-valid URL in Info's ordered structured results. | Optional background `web.search` -> `browser.identify_public_target` for a named miss, then passive `browser.status` -> `browser.list_tabs` -> navigate/open -> settle -> background snapshot and route validation -> optional owner-requested visual inspection -> explicit owner handoff -> settle -> handed-off snapshot and route validation. | Info relevance ordering is trusted, but every selected URL and redirect must remain public HTTPS. Owner and unrelated tabs are never reused. Background work does not change browser focus; only explicit handoff may foreground the task tab. The run cannot succeed before handed-off validation, and production never closes the result tab. Clicks, typing, forms, arbitrary page reads, and multi-URL work remain outside this profile. Browser r1 is retired. |
| `browser.page_read` r1 | Read, summarize, or extract bounded content from exactly one explicit URL or named public page in a background Browser Bridge task tab. | Optional Info target identification -> `browser.status` -> background `browser.open` for the frozen URL -> background `browser.read` with `require_browser_session=true` and active task-page reuse -> final URL and content validation. | The fixed health/open/read chain cannot skip browser acquisition, focus an owner tab, or fall back to direct HTTP. Login or human verification pauses in the shared owner handoff. Open-ended research remains `browser.internet_search`; page mutation and multi-URL work are outside this profile. If final model generation is unavailable after a successful read, Runtime returns bounded extracted page content as untrusted evidence. |
| `browser.interaction` r5 | Inspect one managed task tab, explicit HTTP(S) URL, registered destination, or Info-identified public site with one page goal, then click, type exact owner-supplied values into ordinary fields (optionally pressing Enter), and select options, in any order and combination, and leave the result open. Steps the owner must do (sign-in, captcha, password/code/payment fields, actions that cannot be undone, choices the request does not settle) are handed to the owner through the approval box instead of failing the run. | Target identification when needed -> automation r3 acquisition -> fresh hidden snapshot -> one `act` step per snapshot: the model chooses exactly one of `browser.click`, `browser.type` (`submit=true` presses Enter), `browser.select`, `browser.request_user`, or `browser.finish` on the latest complete snapshot (`all_controls`) -> settle (no visible change is a normal result, `allow_no_change`) -> fresh snapshot -> next `act`. `browser.finish` hands the page back as it is: `browser.focus` on the finished page (no navigation, no reload, so client-side state stays) -> settle -> visible snapshot of that page, and the run ends without a second goal assessment. A question is answered in `browser.finish` (`answer` plus `evidence_refs` citing controls of the latest snapshot with text); the reply shows only a grounded answer. When the action cap is used up, one `act_at_limit` step may only call `browser.finish` or `browser.request_user`. Screenshot fallback (on by default; the Fast lane profile's `vision_point_space` states the point space, image pixels when omitted, `{"kind":"none"}` turns it off; Qwen4 uses normalized 0–1000): loop snapshots then carry control boxes and the page areas the snapshot cannot describe (canvas, standalone SVG, embed/object, `role=application`) plus unnamed widgets (button, link, tab, image, ...). A snapshot with any of these leads to an `act_visual` step, which is `act` plus `browser.visual_locate` for a target the snapshot does not list; every other snapshot leads to the unchanged `act` step. It takes a viewport screenshot (a full-page one when the target is not in view and the page is at most 6 viewports tall), asks the Fast lane for one point, and hit-tests the point against the snapshot's control boxes. A hit goes to `click_located_control` (`browser.click` on that ref with every ref check), a point on no control goes to `click_located_point` (`browser.click_point`), and a target that is not found (or a point whose text is not the target's) leads to one `act_after_locate` step that may only call `browser.finish` or `browser.request_user`. Ordinary steps take no screenshot. | The action cap is frozen into the plan (11 on the Qwen4 profile); the budget is `min(128, 3 × cap + 22)`. The step grammar has no final variant, and the control ref (`uid`) is constrained to the latest snapshot's refs at decoding time only, while the prompt keeps the plain schema. Runtime keeps the guards as a fallback: a click on a control whose label is irreversible (send, delete, pay, ...), a fill of a password/code/payment field, or a typed value that is not exactly in the owner request never touches the page and becomes a `needs_owner` result, the same as `browser.request_user`. A `needs_owner` result pauses the run as a browser handoff (reason `login`, `captcha`, `sensitive_field`, `irreversible_action`, or `owner_decision`) behind one `notify.ask_approval` box whose buttons read 已完成 / 取消; 已完成 relocks the page, takes a fresh snapshot and continues from what the page shows, 取消 cancels the run. Steps the owner did are recorded and named to later steps so they are not repeated. Values stay hidden in replies and action records; Policy still evaluates every call. The located target's description and the label the model reads on the screenshot go through the same irreversible and sensitive checks before anything is clicked, so such a target becomes `needs_owner`; a point whose text does not match the target is not clicked. One locate per snapshot; `browser.click_point` counts against the action cap, uses only the recorded locate point, requires the current snapshot, session/page generation and URL, refuses points inside frames, on disabled elements, outside the page or after the viewport changed, and dispatches synthetic pointer events. Every ref click is mouse input first: synthetic pointer, mouse and click events at the center of the element's visible box when a hit test there lands on the element, and the element's own click action only when the point is covered or out of view (`click_method` `pointer` or `element`). A locate the model fails completes as not found. Earlier interaction revisions and `browser.form_draft` are removed; a persisted run of them fails closed on resume. |
| `browser.email` r2 | Send one new plain-text email through a configured QQ Mail, Outlook, or Gmail account. The human read entry returns a source manifest; the separate default-off [management service](designs/email-management-implementation.md) owns Store intake and analysis. | Deterministic explicit/default account selection and fresh login admission bind fixed background provider scripts. Sending accepts recipient, optional single-line subject and body. Current receiving enumerates provider network responses in the interval after the last completed fetch, includes read and unread mail, and captures in-scope originals/attachments into workspace files. Reading takes no model parameters. | `email.send` retains exact-content approval, fresh validation and one-attempt/unknown-outcome handling. Reading has no send authority; durable complete capture precedes an independent mark-read operation. QQ automatic intake enables its live-qualified exact-target mark-read by default and records `read` only after a fresh provider-list confirmation; Gmail and Outlook remain fail-closed. `script_capture` is not a Store-committed message or model summary. Limits and missing material are explicit; see [source design](designs/email-read-design.md). Reply, draft management and general mailbox search remain unavailable. |
| `document.read` r4 | Read, summarize, or extract verbatim in-image text from one exact governed workspace file resolved from the current request or recent document records. Supported detection covers text, DOCX, XLSX, PPTX, PDF, and images. A question about an image, photo, or screenshot attached in the current turn (for example "这张图里是什么", "图片里写了什么", "Describe this picture") routes here; a question about images in general, with no attached or named image, stays with `conversation.answer`. | Recent-document resolution and deterministic path/type preflight -> persisted `confirm_document_target` evidence -> one Runtime-invoked `files.read`, `pdf.extract_text`, or `images.inspect` call according to the frozen format -> Fast finalization over completed evidence. For an external MCP invocation, only its current explicit relative path is lexically classified first; one workspace-data approval precedes recent-record lookup, path preflight, symlink checks, format detection, and reading. | The single format-qualified reader is `direct_once`; the model does not decide whether to call it. The approved external-MCP contract covers only the exact bound reader and frozen return route, so another path cannot reuse it. OCR remains untrusted evidence, not a model lane or separate Workflow. PDF partial reads name exact missing pages and cannot claim complete coverage. A unique recent document may satisfy a human follow-up without another attachment, but is not disclosed to an external MCP caller before approval. The path must resolve inside the workspace to one regular non-symlink file. File search, multiple-file comparison, mutation, and arbitrary external paths are outside this profile. |
| `document.edit` r7 | Apply one supported bounded edit to one governed text, DOCX, XLSX, PPTX, or PDF file and write one or more traceable output copies. XLSX supports typed cell/row evidence, prefix-only row updates, and verified OOXML package preservation; PPTX supports exact text, one-slide, bounded whole-deck, and structural scopes. | Deterministic path/type and format-specific scope preflight -> `confirm_document_target` -> one Runtime-invoked format-qualified read in `document_locate_evidence` -> explicit retry-bounded `select_edit_operation` decision -> `document_edit` with only the persisted format/operation entry materialized. XLSX selection and execution share bounded `xlsx_sheet_evidence_v1`; Runtime binds workbook and target hashes before approval. PPTX binds current-read slide, shape, layout, and template evidence. PDF transforms receive a strict schema containing only the selected operation's fields. The default output is `<name>-2.<ext>` and subsequent copies advance to `-3`, `-4`, and so on. | All model-driven document stages use Fast. Localization never asks a model whether to call the reader or repeats the read. Missing, invalid, unsupported, stale, or ambiguous operation/target evidence blocks before mutation. XLSX packages with unverified features block before approval and undeclared part drift deletes the output. PPTX ambiguous scopes clarify; SmartArt, animation, chart-data, master, and macro targets block. PDF page arrays are unique positive one-based integers, rotation is a six-value enum, and `merge` is unavailable. Reversible writes require approval, every output is linked to its parent and activity, and unrelated turns do not inherit the latest document. |
| `localmind.read` r1 | Explicitly delegate the current text as a non-mutating answer, reading, research, comparison, or summary task. | One `localmind.task.delegate_read` call -> internal `query_current_task` long polls with the newest state version until terminal. | LocalMind must be named explicitly. Only current-message text is sent; history, media, files, tool output, and `documentIds` are excluded. No approval is required. Only `completed` is success; polling is bounded to 10 minutes. |
| `localmind.write` r1 | Explicitly delegate current-text work that creates, updates, renames, converts, exports, deletes, or otherwise mutates LocalMind workspace content. | Approval -> one `localmind.task.delegate` call -> the same bounded internal `query_current_task` path. | It uses the same remote delegation operation as read but has an approval-gated SparkClaw route. Endpoint and contract snapshot, task ID, return route, and evolving state version remain frozen. |
| `localmind.query` r1 | Read one exact or same-session recent LocalMind task's current state or result. | One immediate `localmind.task.get` call with `wait_ms=0`. | It does not poll, mutate, resume, or discover tasks. A missing or ambiguous task reference clarifies before MCP invocation. No approval is required. |
| `localmind.cancel` r1 | Request cancellation of one exact or same-session recent LocalMind task. | Approval -> one `localmind.task.cancel` call. | It does not query first or poll afterward. The validated cancellation-request state is returned as reported by LocalMind. |
| `schedule.manage` r3 | Create, list, update, or cancel scheduled tasks from conversation or typed WebChat toolbar actions. | Create/read are single-stage. Edit/delete run `reminders.list` -> unique pending target + frozen version -> `reminders.update` or `reminders.cancel`; all writes use `ScheduleRegistry` compare-and-swap. | Toolbar IDs are hints that must be found in a fresh owner-scoped list. Due content re-enters ordinary Message Runtime; the Timer does not select capabilities or send directly. The reminder endpoint is preserved during edit. |
| `coding.agent_manage` r2 | Read and manage coding-agent tasks and sessions through configured Happy Team and personal bridge MCP endpoints. | One active stage exposes only discovered `mcp.external` tools. Read requests can call task/session listing, detail, plan, machine, and transcript tools; create, spawn, message, stop, and cancel tools use the normal approval path. | MCP observations are untrusted and summarized before use. The personal bridge may be offline without disabling Team task tools. Plan approval/rejection is excluded from chat and belongs only to the human approval inbox. |

## Search Routing Validation

Search need and requested time scope are separate. Implicitly changing facts and
personal decisions requiring authoritative public evidence route to search before
the no-tool conversation workflow is frozen. Settled concepts, creative writing,
owner-supplied text/data transformations and explicit refusals to search remain
conversation. Private orders, balances, bills and local configuration are outside
public search. This does not give the conversation workflow a tool fallback.

Search queries never acquire synthetic “latest/current” terms from topic words.
Current-time wording can anchor the client date; explicit dates (including earlier
months of the same year), other calendar years and historical/negated wording keep
the owner's time scope. Decimal amounts, product or standard numbers such as
RTX 4090 or ISO 9001, full-width digits, “最近” meaning nearest, “过去” after a
motion verb, and electrical “current” are not read as time scope. The frozen query
is passed to Info without a model rewrite.

`TestCanonicalizeWebSearchQueryKeepsRequestedTimeScope` covers query normalization.
`TestBrowserSearchWorkflowUsesCanonicalQueryInsteadOfModelRewrite` checks the
persisted route, tool arguments, test Info HTTP request and file-store cold reopen.
For opt-in real Fast acceptance, supply the model configuration through
the normal environment and run from `services/gateway`:

```sh
SPARKCLAW_RUN_REAL_SEARCH_ACCEPTANCE=1 go test ./internal/agent \
  -run '^TestRealSearchRoutingAcceptance$' -count=1 -v -timeout=25m
```

The real test checks positive, negative, repeated and held-out requests using
isolated file storage. A wrong route, unavailable routing model or changed query
fails the test. It calls no live Info search or business tools; route acceptance
does not establish final-answer quality or deployment status.

## Document Edit Operations

| Format | Supported edit operations |
|---|---|
| Text | `replace_text` |
| DOCX | `replace_text`, `replace_paragraph`, `insert_paragraph`, `delete_paragraph`, `set_text_style` |
| XLSX | `replace_text`, `update_cell`, `insert_row`, `delete_row`, `update_row`, `append_row` |
| PPTX | `replace_text`, `add_slide`, `update_slide`, `update_deck`, `duplicate_slide`, `delete_slide` |
| PDF | `extract_pages`, `delete_pages`, `rotate_pages`, `split` |

PPTX text edits preserve supported paragraph, run, bullet, and hyperlink
structure and fail on field-bearing targets. Whole-deck updates are atomic and
bounded to 12 slides, 64 shapes, and 32 KiB of replacement text. Slide insertion
uses a current-read layout or template-slide reference and an evidence-bound
position; note-bearing clone sources are rejected. Every PPTX edit shares a
125,000 ms end-to-end deadline and returns `document_operation_timeout` after
cleaning a partial output. Exact shared-Pipeline `reread`/`preserve` timeout
stage classification is not yet available.

## Unmigrated Features

Code/command assistance, image inspection, memory, and other domains without a
registered Workflow terminate as `unmatched`. The legacy generic loop has been
removed; resuming a persisted pre-workflow run now terminates with an explicit
retired-runtime message. Registered tools outside the
current Workflow matrix remain in ToolHub for later migration but are not
advertised as available features.
