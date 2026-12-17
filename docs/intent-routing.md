# Intent Routing

> Language: English | [简体中文](../zh-cn/docs/intent-routing.md)

This document defines the current source routing contract, including the
2026-10-30 integration of [conversation files, request splitting and clarification](designs/conversation-file-context-and-clarification-design.md).
The source now connects validated request splitting, deterministic publication,
and clarification cards. The linked design records final calibration,
paired native acceptance and release status separately; source implementation
does not establish the installed application or deployed service version.

## Runtime Contract

```text
original owner text + admitted conversation/resource snapshot
  -> input guard and full-original-question capacity gate
  -> optional clarification card choice (same run, original request)
  -> one request split call (no repair, no rewriting)
  -> deterministic external-send and deferred checks
      -> deferred: whole original request -> schedule validation
      -> pure delivery: bound object -> Catalog publish route
      -> business: verbatim business_span
          -> source-eligible candidates, excluding publish
              -> Fast decision: business_span + bounded typed context
                 -> route one / clarify between two / no_route
          -> grounding
  -> policy, approval and current-state checks
  -> at most one leaf Workflow, or a terminal clarification/block
```

Textless media bypasses both split and scoring and directly constructs the Catalog
publish route. Typed schedule actions retain their existing validated path.
For a natural-language business request, the decision call receives the exact
`business_span` and bounded typed context from the admitted snapshot. Failed splits without
external evidence use the whole original text; failed splits with external
evidence block. An `explicit_external` split counts as external evidence only
when the owner text contains a word that sends something (发, 传, 给, 转发,
投递, 分享, 告诉, 通知, ..., send, forward, share, email, text, message, ...);
otherwise a page word such as "设置" was read as a channel, and the split
fails as an ordinary invalid split (`intent.request_split.delivery_without_send`)
so the whole request is routed. No canonical rewritten request is created or persisted.

The separate Fast split call sees the original request and admitted context,
without candidates or scores. It may emit only original spans and typed flags.
The Fast decision chooses among candidates; neither call chooses a concrete resource, emits a
`RouteDecision`, or grants authority. Guard, risk assessment, explicit LocalMind
assignment and Workflow goal retain the full original text. Query slots and
business grounding consume the business span; object grounding consumes the
object span. The main design's section 4.5 is the consumer mapping authority.

The semantic graph remains an immutable projection of `capability.Catalog` and
Workflow-owned examples, descriptions, distinctions and eligible sources, not a
second taxonomy or vector database. Invalid calibration or invalid
registration fails startup; startup calls no model. A chosen candidate must
still be executable when the card is answered. Removing
`conversation.answer#publish` from scoring does not remove the Catalog publish
operation, its Workflow, content governance or external-MCP approvals.

## Candidates And The Decision

One leaf may register multiple route variants. Candidate IDs are stable within
the graph and use `<capability>#<variant>`, for example:

```text
conversation.answer#answer
browser.automation#open
browser.page_read#read
browser.interaction#interact
schedule.manage#create
schedule.manage#read
schedule.manage#edit
schedule.manage#delete
```

Variants choose a Catalog-validated operation and fact-scope template; they do
not create extra Workflows. One Fast call (thinking off, as the model profile
declares) sees the projection of every source-eligible candidate (leaf
description, semantic boundary, positive examples, hard negatives and
`not_for` boundaries) plus bounded typed context, and returns exactly one of
three shapes under a strict JSON Schema:

```json
{"decision": "route", "candidate_id": "..."}
{"decision": "clarify", "candidate_ids": ["...", "..."]}
{"decision": "no_route"}
```

The schema lists `decision` first and constrains every candidate ID to the
eligible set. Runtime stays authoritative: it decodes strictly (unknown fields,
mixed shapes and trailing content are rejected), requires two distinct eligible
IDs for `clarify`, and only then builds the decision. The model never scores
candidates, rewrites the request, binds a resource or emits a `RouteDecision`.
There is no repair call, no score, no fusion weight and no threshold:
`internal/semanticrouting/default_calibration.json` carries only the revision
and the three call timeouts.

## Semantic Registration

Workflow-owned semantic registration follows this shape:

```go
type ClarifyLabel struct {
    ZH string `json:"zh-CN"`
    EN string `json:"en"`
}

type IntentVariant struct {
    Key             string
    Route           RouteTemplate
    EmbedTexts      []string
    TreeDescription string
    HardNegatives   []string
    Boundaries      []Boundary // {To: candidate ID, Rule: one sentence}
    SourceKinds     []app.MessageSourceKind
    ClarifyLabel    ClarifyLabel
}
```

Each layer has one job:

- The Catalog leaf `Description` says in one sentence what the leaf does and to
  what. It carries no routing rules.
- `TreeDescription` says what the variant does and what it needs (for example
  a URL or an explicit target), in at most 400 runes. It never names another
  candidate; graph compilation rejects a description that contains a registered
  capability ID.
- `Boundaries` are the only place a variant names another candidate. They are
  declared once per confusion pair in `internal/agent/routing_boundaries.go`,
  with one rule for each direction, and attached to both variants when the graph
  is built. Compilation rejects unknown, self, duplicate, over-long (240 runes)
  and one-sided boundaries. The decision projection shows a variant's boundaries
  toward candidates in the same eligible set.
- `EmbedTexts` are 6 to 10 independent realistic utterances in the owner's own
  words, mostly Chinese with one or two English, and with varied names, files and
  places. They are projected to the decision as positive examples; the count band
  keeps one variant from crowding the projection. Do not combine a synonym list
  into one comma-separated corpus item.
- `HardNegatives` are 4 to 10 real utterances of the nearest neighbours, such
  as quoted intent words, troubleshooting statements, negation, and future-tense
  statements. Each should belong to a candidate the variant has a boundary with
  or to no capability.
- The global decision system prompt keeps only rules that apply to every candidate:
  context resolution, governed documents, public versus private evidence, and
  that ordinary conversation cannot search after routing. Medicine is the one
  recorded exception: its rule spans the medicine, search and conversation
  domains, and real-model runs on 2026-12-01 were less stable for medicine edge
  cases when it lived only in boundaries.
- `SourceKinds` limits candidates by Web, third-party, or Timer source.
- `ClarifyLabel` supplies nonempty `zh-CN` and `en` labels. Graph compilation rejects invalid UTF-8, controls and labels over 160 runes; provider-specific variants name their provider. Labels explain a candidate and never grant authority.
- The Catalog registers operation-level `OperationSourceKinds`; `SupportsSource(operation, source)` remains authoritative for deterministic publication after its scoring candidate is removed.
- Tool names, approval policy, model lanes, delivery endpoints, and Workflow
  steps do not belong in semantic registration.

Graph compilation rejects duplicate IDs or examples, unreachable candidates,
invalid operations or fact scopes, missing Workflow ownership, and unresolved
multi-valued route fields.

## Grounding And Route Assembly

Routing decides meaning; deterministic grounding decides resources. URLs,
workspace paths, attachments, locations, schedule IDs, endpoint IDs, and typed
toolbar values are extracted before or after semantic ranking by bounded,
candidate-neutral projectors. The model cannot invent them.

Document grounding uses one recent-document resolver. Explicit file names first
match admitted current resources, then all admitted conversation handles;
different IDs with the same name remain distinct. The latest message with files
or `files_unavailable` is the history boundary: an incomplete group cannot fall
back to an older file, and selecting a file does not itself authorize a Workflow.
Handle ID, SHA-256 and size remain in Runtime binding state, without pre-reading
bytes. Structured block locators such as `document.p[25]` are operation qualifiers,
not file paths. Otherwise, durable
`DocumentRecord` activity is the primary source; successful document tool calls
and attachment messages remain migration fallbacks for historical state.
Records expose only bounded metadata to Fast: document ID, governed path, name,
content type, format, source/source ID, and recent activity. All outputs from
the latest shared activity remain ambiguous rather than being collapsed to one.
A unique recent document can satisfy a follow-up without being attached again,
but it still has to pass workspace, regular-file, symlink, extension, and
signature preflight.

Requests such as "extract the text in this image verbatim" remain the
`document.read` candidate for the bound image. OCR availability never creates a
candidate, changes semantic scores, or selects a model lane: the frozen image
format selects `images.inspect`, which may add classified OCR evidence inside
the already selected Workflow. Channel images use this same path only when the
owner asks to inspect or transcribe them; ingestion itself does not run OCR.

PDF page-language stays inside the same two document candidates. Asking what a
page says, extracting page text, or recognizing a scan selects
`document.read#read`; exporting, deleting, rotating, or splitting pages selects
`document.edit#transform`. Negated transforms, quoted instructions, completed
actions, and troubleshooting statements do not authorize an edit. A phrase
that does not distinguish page text from a page-file export remains ambiguous
and asks for clarification. Merge remains unmatched/blocked because no current
Workflow owns ordered multi-document grounding. These distinctions are semantic
examples and hard negatives, not a keyword fallback.

Managed-browser routing keeps meaning selection separate from public target
identification. An explicit URL or current managed tab is grounded directly,
while the unchanged destination registry is checked during candidate-independent
grounding. On a registry miss, Runtime may freeze the owner's named target as
`public_named_target`; once a browser leaf is selected, one model read resolves
the site's address and Runtime applies public-HTTPS, DNS/IP, redirect, and
final-URL safety checks (an unknown site asks the owner for the address).
Dispatch accepts only a resolved address, so no browser Workflow carries a
named target or searches for one. This resource-resolution step does not create
or rescore semantic candidates, so adding registry entries does not increase
decision cost.

Only Agent Runtime turns one clear candidate into `RouteDecision`:

1. Resolve the candidate against the frozen graph revision.
2. Derive the full capability path from the Catalog.
3. Copy operation and fact scope from the registered variant.
4. Bind the query from the verbatim business span (whole text on allowed fallback), and resources from deterministic grounding.
5. Validate the complete route against the Catalog.
6. Resolve and persist exactly one Workflow Profile revision.

The decision model never emits `RouteDecision`, and no routing stage selects a tool.
Tool Exposure is derived after leaf selection from the active Workflow node,
registered capability descriptors, argument bindings, and Policy.

There is no post-decision browser keyword veto. Search, page read, open, and
interaction (click, type, select) meaning is distinguished by Profile semantics and hard negatives;
after a clear route, the selected Profile and concrete ToolHub control checks
enforce effect boundaries. Unsupported or forbidden effects block within that
route instead of being reclassified as `unmatched`.

## Decision States

| State | Meaning | Behavior |
|---|---|---|
| `clear` | The model routed to one eligible candidate | Run deterministic eligibility checks and dispatch at most one leaf |
| `ambiguous` | The model asked to clarify between two eligible candidates | Return `clarify` with options built from those two; execute neither |
| `low` | The model returned `no_route`: no capability serves the request | Return `unmatched` with reason `model_no_route`; say plainly that the request is not supported, with no options |
| infrastructure failure | The graph projection, prompt admission or the decision call failed, or the output was invalid | Return `blocked` and reply "模型暂时不可用"; there is no fallback channel |

Mutation is not gated by routing thresholds. Owner approval per operation
covers a wrong route where an effect needs it: document edits, file delete,
mail send and McDonald's ordering already ask; a medicine-box batch that
deletes records, and `reminders.cancel` reached through the semantic route
`schedule.manage#delete`, now ask too, with a summary of the whole batch or the
reminder. Creating and editing reminders, goals and medicine records, and
browser clicks, do not ask. Typed schedule-page actions keep their existing
interaction without approval. A missing resource after a clear result is
`clarify` or `blocked`, not `unmatched`.

`reason_code` records which rule produced the terminal state. It is for audit,
evaluation, metrics, and stable UI handling.

The persisted `intent_decision` (schema version 4) holds the graph and
calibration revisions, the model fingerprint, the candidates the model named,
the verdict, the reason code and any failure code. The candidates support
clarification and diagnostics; they never authorize two Workflows.

Filter only the two candidates the model named against current source, grounding and policy; do not backfill other choices. Where the owner can fill in forms, the question is an owner form (`notify.ask_approval` with `input_context.question` `clarification`) on the same run, which waits in `approval_pending`. The card stores the source message ID and the offered choices; the owner answers with the card's approval ID and option number, and the run handles the original message again with that candidate or file. An answer is accepted only while the card is the conversation's latest question (a newer owner message withdraws it as `resolved_elsewhere` and cancels the run) and within 24 hours; the approval's own pending state makes it single-use. Third-party sources use plain restatement prompts, external MCP returns its existing clarify result, and timers terminate without interaction.

## Scheduling And Delivery Semantics

Scheduling classifies future message publication, not the future payload's
business capability. For example, `半小时后查一下上海天气` selects
`schedule.manage#create`; at due time the stored weather request re-enters this
same router. A Timer payload containing plain `吃饭` can therefore select
`conversation.answer` instead of becoming a second reminder operation.

Delivery selection is independent from business intent. An explicit third-party
destination is projected and resolved through Message Control; it does not
change semantic candidate scores. The selected Workflow always returns one
channel-neutral `WorkflowResult`, which then enters the Delivery Gateway.
For example, `发送文件` with a uniquely bound attachment is pure delivery and
constructs the Catalog publish route without scoring. The target changes only
delivery: external pure-media results contain governed media parts and have no
source-WebChat assistant projection. A question such as `为什么文件发送失败`
remains a business question, never a resend command. The split names the
channel and recipient, and Message Control must resolve a unique registered
endpoint. A text-requested external send then waits for owner approval of the
exact result and endpoint before delivery; returning to the current
conversation needs no approval
([conversation file context design](designs/conversation-file-context-and-clarification-design.md#46-external-send-approval)).

Deferred requests retain the whole text, must ground to supported schedule
creation, and cannot execute immediately. Due-time work is split again without
recursively creating the same schedule. Historical local-file handles are not
implicitly persisted as schedule inputs; see [Desktop scheduling](desktop-scheduling.md).

Typed WebChat schedule edit/delete actions and persisted resumes already carry
validated route identity. They bypass natural-language classification but still
pass Catalog validation, owner checks, fresh target lookup, and Workflow
execution.

An attachment-only Web message is also typed input rather than natural
language. When it has no owner text and every part is image, audio, or file,
Runtime constructs the Catalog `conversation.answer` publish route directly, without a semantic candidate.
The Catalog permits an empty query only for that `publish` operation; ordinary
conversation `answer` still requires the untouched owner query.

## Failure And Degradation

- The split call has `split_timeout_ms` (15000 ms) and the decision call
  `decision_timeout_ms` (10000 ms), both inside `routing_timeout_ms` (45000 ms)
  and the execution deadline. The split verbatim check treats Chinese curly
  quotes and ASCII `"` as the same character and takes the span from the
  original text.
- A failed or invalid decision blocks routing and replies "模型暂时不可用".
  There is no Embedding fallback; the Embedding lane was retired on 2026-12-08.
- `clarify`, `blocked`, and `unmatched` are terminal. They do not fall through to
  keyword routing or a generic fallback loop. A card choice continues the same run with fresh routing checks; typed replies are ordinary new requests.
- Pure delivery does not depend on the decision call, but still requires readable resources, source eligibility, governance, delivery health and permission. Unknown upload, claim or delivery outcomes never authorize a new ID or replay.

## Extending Routing

1. Add or change the leaf and route contract in `internal/capability`.
2. Register exactly one versioned Workflow Profile for the leaf.
3. Add realistic multilingual examples, a semantic boundary, hard negatives, and
   source eligibility to that Profile, and add a boundary pair to
   `routing_boundaries.go` for each neighbour it can be confused with.
4. Add deterministic grounding for any new resource kind.
5. Add direct, paraphrased, sibling-confusion, negation, quotation,
   troubleshooting, compound, source-specific, and out-of-domain cases.
6. Add at least three cases to `eval/golden/intent-routing-heldout.json`. They
   must not repeat any example or hard negative; `TestRoutingSemanticsStyle`
   and `TestIntentRoutingHeldoutIsValidAndDisjoint` enforce the bands and the
   separation. Run `TestRealIntentDecisionCorpus` (held-out, McDonald's, image
   and multi-turn context corpora) before and after the change and compare the
   per-query outcomes; it gates accuracy at 97%, misroutes at 1%, timeouts at
   1% and single-stream p90 at 5 s.
7. Do not tune the decision prompt for one model; the corpus is model-agnostic.
8. Update [Workflow capabilities](workflow-capabilities.md) and
   [Architecture](architecture.md) when the user-visible boundary changes.

The implementation lives in `internal/semanticrouting`,
`internal/agent/intent_router.go`, Workflow Profile registration, and the
Catalog. Focused tests cover graph validation, decision parsing, clarification options,
source eligibility, schedule paraphrases, and one-leaf dispatch.
