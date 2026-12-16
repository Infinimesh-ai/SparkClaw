# Mail: Eager Analysis, Lazy Display and Client Cache

> Language: English | [简体中文](../../zh-cn/docs/designs/email-eager-analysis-and-client-cache.md)

- Status: implemented 2026-12-16 (gateway + WebChat/SparkX), together with a revised classification and event standard for the Qwen4 product profile.
- Related: [analysis v2](email-management-analysis-v2.md) (presentation model), [classification v3](email-management-classification-v3.md).

## 1. Problem

Classification, event assignment and the per-mail source summary already ran after intake. The localized
presentation (title, summary, explanation in the owner's language) did not: the client called
`POST /api/email/presentations/ensure` when a conversation was opened and then polled until the model finished.
Reading mail therefore waited for model work, and nothing the client had already shown survived a restart.

Replaying the recorded production inputs on Qwen4 also showed two standard gaps:

- An automated report that lists several parts (one CI run with several failed jobs) was judged `multiple_events`
  about two thirds of the time, which left it unassigned; a different run was sometimes appended to an earlier one.
- Onboarding mail fell into `unknown`, and the boundary between "the owner must act on their own account" and
  "a counterparty expects the owner's answer" was not stated.

## 2. Design

### 2.1 Backend prepares presentations

- After an assignment job, or a classification job of mail that needs no assignment, succeeds, the service checks
  that the mail's analysis has settled (classification and assignment targets current, a representation exists)
  and ensures the mail presentation in the owner's current UI language (`summaryLanguage`, default `en`).
- A sweep in the plan loop, at most every 10 minutes per owner, ensures presentations for the newest 100 mails.
  It covers a changed UI language, manual reassignment or reclassification, and lost hook calls.
- Ensure stays idempotent: ready, queued and running presentations are untouched; failed ones are not retried
  automatically.

### 2.2 Client only reads

- `useEmailPresentations` never calls ensure while displaying mail. The only client-requested generation is the
  existing refresh button on a failed presentation (`retry=true`).
- Presentations are read only for mail cards that are on or near the screen (`IntersectionObserver`,
  400 px margin); cards that scrolled into view stay subscribed.
- While a presentation is not ready, the card shows the mail's backend source summary when one exists, and the
  progress state otherwise.

### 2.3 Client cache

- `api/emailClientCache.ts` keeps entries in IndexedDB (`sparkclaw-email-cache`), falling back to memory when
  IndexedDB is unavailable. It holds at most 3000 entries; the oldest saves are pruned first.
- Ready presentations are cached by kind, language and target ID; head pages of the conversation, loose-mail and
  message lists are cached by their filter key.
- Cached values render first and are always revalidated: a server response replaces a cached page, and a different
  `analysis_revision` replaces cached presentation text.

## 3. Classification and event standard

Classification decides by what the source expects of the owner, never by sender identity:

1. `interaction`: a counterparty expects the owner's own reply, decision, approval, material or specific action.
2. `notification`: information; any action is optional or self-service on the owner's account.
   - `verification`: a one-time code or link is the main content.
   - `account_security`: account access, security and data, including two-factor or address-verification
     requirements with a deadline.
   - `promotion`: marketing and optional engagement, including onboarding/welcome series.
   - `general`: receipts, shipping, bounces, automated system/CI reports, policy/pricing, digests.
3. `unknown` with uncertainty: the purpose cannot be established from supplied evidence.

Event assignment adds: an automated report about one occurrence (one run, order, shipment, statement, alert or
digest) is `single_event` regardless of how many parts it lists; a different run/commit/order/attempt identifier is
a different event. `multiple_events` is reserved for mail that raises independent matters needing separate handling.

Event analysis input also lists `current_evidence_refs`: the evidence entries that belong to the current mail. Other
evidence entries are earlier related mails (same thread or references) given as context; they never make the current
mail a request and never add matters to its event scope. Before this, bodies of earlier CI runs in the same thread were
mixed into the current mail's evidence unmarked, which is why most CI mails were judged `multiple_events`.

The wording is definitional and applies to any model; machine-read output stays enforced by strict JSON schemas and
runtime validation.

## 4. Evaluation

`TestEmailEventReplayRealModel` (opt-in, `SPARKCLAW_EMAIL_REPLAY_DIR`) replays recorded classification
(subject then body stage) and assignment inputs through the production analyzer and scores them against owner
labels. Replay data is private owner mail and is never committed.

Results on `sparkclaw-product-qwen4-v1` are recorded in section 5.

## 5. Results

278 owner-labeled mails (QQ, Gmail, Outlook), recorded real inputs, `sparkclaw-product-qwen4-v1`. Scope counts mails
that reach assignment; a scope hit is `single_event` with an assignment other than `pending`.

| Group | Mails | Category before | Category after | Scope before | Scope after |
| --- | --- | --- | --- | --- | --- |
| CI run reports | 168 | 167 | 168 | 54/168 | 168/168 |
| Account and security | 34 | 34 | 34 | 25/31 | 31/32 |
| Marketing | 53 | 52 | 52 | 49/53 | 53/53 |
| Information | 8 | 7 | 8 | 8/8 | 8/8 |
| Bounces | 4 | 4 | 4 | 4/4 | 4/4 |
| Verification codes | 10 | 10 | 9 | skipped | skipped |
| Personal request | 1 | 1 | 1 | 1/1 | 1/1 |
| Total | 278 | 275 | 276 | 141/265 | 265/266 |

Remaining misses: one security alert judged `insufficient_context` (pending); one account-recovery code classified
`account_security` instead of `verification`; one invalid model output, which production retries.
