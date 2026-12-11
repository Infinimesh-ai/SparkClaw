# Architecture Refactoring Plan

> Language: English | [简体中文](../zh-cn/docs/architecture-refactor-plan.md)

Date: 2026-12-09. Status: implemented in code through `1de1d318` (work2 runs `0deb31a0`), with the open items listed in [section 11](#11-execution-status-and-open-items). The code survey is based on `5ab98e09`; after the history purge of section 8 that commit is `2211855c`.

This document records the findings of the whole-project review of 2026-12-09 and the refactoring plan that follows from them. Execution follows the [refactoring playbook](refactor-playbook.md); the standard is the [engineering baseline](engineering-baseline.md).

## 1. Conclusion

The core architecture has converged and does not need to be rebuilt: intent routing has one decision point, workflow execution has one stage loop, and the old browser path and Embedding are gone.

The problems are in four places:

1. The same business rule has several implementations, and they have diverged.
2. Domain code sits inside shared packages.
3. Retired components are still compiled, built and deployed.
4. There is more than one transport: beside the link layer there are the old Bridge, a LAN-direct MCP entry and three pairing flows.

## 2. Decisions

Confirmed by the project owner on 2026-12-09:

| ID | Decision |
|---|---|
| D1 | Every transport entry goes through the link layer. LocalMind's MCP access moves to the link layer, the same as the three clients. |
| D2 | `data/qualifications` is removed from the repository and purged from git history. |
| D3 | The file store backend is no longer supported. The default backend becomes Postgres. |
| D4 | The JingSi runtime and `happyapproval` stay. |
| D5 | The phone and watch repositories do not use the old HTTP routes, so those routes can be deleted. |
| D6 | There are no unfinished runs on old revisions, so the old workflow revisions can be deleted outright. |
| D7 | Devices pair through the console only. Local ISCP pairing and `/api/pairing/*` are deleted. |
| D8 | The client list in the host WebChat's Settings is not kept; it goes together with `/api/clients`. |
| D9 | Connecting JingSi to the link layer is out of scope for now. The runtime code stays; once the old Bridge is deleted it has no transport entry until a separate design. |
| D10 | The Gateway's own calls to LocalMind's MCP service (outbound) stay on HTTP. |
| D11 | The self-hosted console gains a `service` device type. |
| D12 | The git history purge runs right after phase 0 is finished and pushed. |

## 3. Method and confidence

- The gateway passes `go build ./...` and `go vet ./...`. The full test suite was not run.
- The review covered six areas: orchestration core, transport and HTTP, store and configuration, mail and browser, tools and business modules, clients and documentation.
- "Verified" below means the main review checked the code line by line. "To verify" means only the area review reported it; confirm it before implementing that item.
- "No production reference" comes from a repository-wide search, not from compiler-level analysis.

## 4. Errors

### 4.1 High

| ID | Problem | Location | Confidence |
|---|---|---|---|
| E1 | Approval resolution has four implementations. HTTP and link share the complete one; Bridge, Telegram and WeChat call `store.ResolveApproval` directly, with no input-form check and no MCP approval check. | `gateway/approvals_endpoints.go`, `iscpbridge/adapter.go:611`, `telegram/dispatcher.go:301`, `weixin/approval.go:49` | Verified |
| E2 | Run state is decided from the reply text: an answer that starts with "无法完成" or contains "pending approval" is recorded as blocked. | `agent/answer_status.go:24`, `agent/agent.go:738` | Verified |
| E3 | Operator controls match tool-name prefixes. The "workspace files" control does not cover `pdf.`, `text.`, `document.`, `images.` or dynamic MCP tools. | `policy/operator_controls.go:28` | Prefix list verified |
| E4 | For the same conversation operation, HTTP does less than link. HTTP delete does not check for a running message, does not close out a goal conversation and does not delete uploads; HTTP rename accepts an empty title. | `gateway/sessions_endpoints.go:128,157`, `gateway/link_handlers.go:214,269` | Verified |
| E5 | The run-finishing sequence exists in about 8 copies that have diverged. The resume-after-approval path knows three states only, so a run that is cancelled or blocked on login again is recorded as blocked. | `agent/agent.go:571-663`, `agent/workflow_dispatcher.go:117-193` and others | To verify |
| E6 | CI calls a script that does not exist, `qualify:desktop-host`; `services/link` is a separate module with no CI job. | `.github/workflows/ci.yml:185,270` | Verified |
| E7 | The repository contains real mailbox captures: 186 files including 15 `.eml` messages, already pushed. | `data/qualifications` | Count verified |
| E8 | Shared authorization logic branches on the `mcd.` application name, against baseline rule 11. | `gateway/execution_authorization.go:58-76`, `toolhub/execution_scope.go:107` | Verified |

### 4.2 Medium and low (all to verify)

- `domain.call` has no device-class restriction, so the watch and phone can call credential and mail methods (`services/link/contract/ops.go:137`).
- Mail send admission reads `store.(mailboxSignalReader)` and returns "usable" when the assertion misses (`emailautomation/send_admission_cache.go:185`).
- Mail admission is bound to the Playwright bridge credential generation, although mail no longer goes through that Controller (`emailautomation/mcp_runner.go:257`).
- Seven Postgres tables have no retention: `message_receive_records`, `message_delivery_records`, `channel_inbox_updates`, `medicine_operation_receipts`, `iscp_onboardings`, `pairing_codes`, `eval_runs`.
- APNs falls back to `http.DefaultClient`, which has no timeout (`apns/apns.go:280`).
- The background model call for goal reviews has no timeout (`gateway/link_domain_goals.go:622`).
- `GET /readyz` creates directories; every request with a token writes `TouchClient` once.
- OCR status is decided by whether `err.Error()` contains "busy" or "timed out" (`toolhub/document_ocr_runtime.go:302`).
- Two `text[:512]` byte truncations can split Chinese characters (`xfeed/mcp.go`, `emailautomation/mcp_host.go`).
- The desktop main process has 95 empty catch blocks and no diagnostic log.
- The shared routing prompt hard-codes medicine and document rules (`agent/intent_direct_decision.go:28`).
- `app` imports `clarification`, so it is no longer a pure-types leaf (`app/types.go:9`, verified).

## 5. Redundancy

### 5.1 Retired but still compiled

| Item | Size |
|---|---|
| Old Bridge stack: most of `iscpbridge`, plus `iscpcontrol`, `iscpduplex`, `iscpauth`, `iscplocalissuer`, `iscplocalenroll`, and `cmd/iscp-bridge`, `cmd/iscp-local-issuer`, `cmd/iscp-local-enroll`, `cmd/iscp-relay-origin-migrate` | About 12k lines, about 7k lines of tests |
| `tools/browser-surface-host` | About 2.6k lines |
| `internal/evaluator`, `cmd/evaluator`, two unreferenced yaml files under `eval/golden` | About 1.1k lines |
| 54 unreferenced declarations in `agent` from the rule-routing and ReAct generations | About 535 lines |
| 9 uncalled methods in the desktop `client-store.mjs`, and IPC channels the renderer does not use | Not counted |
| `packages/tool-schema`, `packages/policy-engine` | 4 files |
| The mail `EnumerateThread` chain, `CaptureForOwner`, the wake branch | About 200 lines |
| Configuration nobody reads: `Gateway.RemoteAccess`, `Memory.WritePolicy`, `Sandbox.WorkspaceAccess`, `Sandbox.HostAccess`, `JingSiLANConfig`, `configs/sandbox.policy.json`, `configs/logging.json` | — |
| Old WeChat tables `weixin_chat_sessions`, `weixin_chat_messages`: no writers | — |

`iscpduplex` differs from `services/link/relay/duplex` by one line across all files.

### 5.2 One fact defined in several places

- Tool names are restated about 367 times outside `toolhub`. Adding a tool touches `registry.go`, `definitions.go`, the `app` constants and the `capability` catalog.
- About 11 mail provider string branches; 3 string tables for login-state detection; 3 language checks.
- The desktop has 3 route tables: `workbench-proxy-policy.mjs`, `link-domain-routes.mjs`, `api/client.ts`.
- Frontend contract types are all hand-written (73 types in `api/types.ts`), with no generation and no reconciliation test against Go.
- Configuration defaults exist in both `config/defaults.go` and `configs/sparkclaw.default.json`.
- `store/operation.go` holds 245 operation constants and 245 specs that repeat them.
- There are two mail script contracts, `provider_scripts.json` and `mail_userscripts.json`; the generator of the first no longer exists.

### 5.3 One mechanism implemented several times

- Six idempotent-operation ledgers: MCP operations, mail send operations, mail command receipts, medicine operation receipts, delivery reconciliation, and the file backend's unknown-outcome fence.
- Telegram and WeChat each have a dispatcher: conversation creation, inbound dedupe, outbound records and approval text parsing are written twice.
- LocalMind and the generic MCP manager each have a discovery loop and dynamic tool registration.
- Two Relay clients; three pairing flows.
- 27 workflow revisions kept only to resume old runs.
- The settings domain is written once for HTTP and once for link, with different validation and error codes.

### 5.4 Domain code in the wrong place

- `agent` is 46k lines, of which about 22k are domain code: documents 6.6k, browser 5.6k, McDonald's 2.9k, goals 2.5k, medicine 1.3k.
- `toolhub` is 20k lines, imports 23 internal packages, and holds documents, browser, PPT visual checks, weather cards and spreadsheet patching together.
- Goal and medicine business logic lives in the HTTP package (`gateway/link_domain_goals.go`, 1319 lines).
- One business domain is spread over several packages: McDonald's touches 17 files in `agent`, 9 in `toolhub`, 7 in `gateway` and 4 in `config`.

### 5.5 Documentation and repository

- `docs/` holds 139 documents; about 35 describe retired components.
- `architecture.md` still opens with a Workbench section; `README.md` and others still say the desktop stores history locally.
- The repository root holds one-off design check records from September: `design-qa.md`, `design-qa-workbench.md`, `design-qa-artifacts/`.
- Six test scripts under `scripts/` are not in CI; deployment scripts still generate `local-workbench.json` and similar files that nothing reads.

## 6. Target architecture

### 6.1 Transport: the link layer only (D1)

```
Desktop / phone / watch ─┐
LocalMind MCP peer ──────┴─ link contract ─┬─ LAN connector ───┐
                                           └─ ISCP connector ──┴─ Gateway internal/link
```

- Every peer first joins the domain through the console and receives a device identity. The Gateway sees only a `Principal` (owner, device ID, device class).
- The JingSi runtime code stays (D4), but this plan does not design a link entry for it (D9). Once the old Bridge is deleted, JingSi has no transport entry; it is already disabled in the product configuration. Enabling it later needs a separate design that connects it to link.
- The operation table supports restrictions by device class; each `domain.call` method declares the classes allowed to call it.

LocalMind's MCP access to SparkClaw (details in 6.1.1):

| Part | Today | New |
|---|---|---|
| Device identity | The old Bridge supplies an ISCP identity; LAN-direct uses a random session secret | The console gains a device type `service`; LocalMind joins the domain with an access credential and receives a device identity |
| LocalMind side | Implements an ISCP session itself, or sends HTTP directly | Runs `link-helper` in a local MCP endpoint mode (stdio), which turns JSON-RPC into `mcp.dispatch` |
| Contract | None | A new operation `mcp.dispatch` carries the MCP JSON-RPC unchanged plus a deadline, allowed for the `service` class only |
| Gateway entry | `/api/bridge/v1/mcp/dispatch` and `POST /mcp` | A link handler turns the `Principal` into an `MCPPeerIdentity` and calls the existing `mcpAccess.Dispatch` |
| Tickets and bindings | A one-time ticket is redeemed for a binding | Unchanged |
| Execution and approval | Creates an MCP conversation message, runs a run, records the operation | Unchanged |

Deleted as a result:

- `POST /api/bridge/v1/dispatch` and `POST /api/bridge/v1/mcp/dispatch`.
- The LAN-direct entry `POST /mcp` and its own session secret.
- The old Bridge stack listed in 5.1. The projection and activity code that `gateway` still uses moves to `internal/projection` first.
- `iscppairing`, `/api/iscp-pairing/*`, `settings.mcp.pairing.*` and `/api/pairing/*`. Joining through the console is the only pairing path (D7).
- Issue, list, revoke and delete under `/api/clients`, and the client list in the host WebChat's Settings (D8).
- The second Relay client outside `services/link/relay`.

Done when `internal/gateway` imports no `iscp*` package and the repository has one Relay client and one pairing flow. Reached in 2.5 (2026-12-10).

Scope:

- The host WebChat is the local management surface on the same machine as the Gateway and keeps loopback HTTP. It is not a device transport. Its own sign-in does not change. Checked for 2.7: it presents a bearer credential (`SPARKCLAW_API_TOKEN`, the provisioned Desktop Client or an already issued Client token) and never calls `/api/clients`. Checked for 2.5: it never calls `/api/pairing/*` either, and the pairing start already refused anything but loopback or a proxy header Nginx no longer sets. `gateway.pairing_required` stays as the switch that makes protected HTTP routes need a per-client credential; only the pairing bootstrap handling was removed.
- Telegram, WeChat and APNs are protocol adapters for external platforms and are outside the link layer.
- The Gateway's own calls to LocalMind's MCP service (outbound) stay on HTTP (D10). They are calls to an external service, not device access.

#### 6.1.1 Design points of MCP access

- LocalMind does not implement the link protocol. It configures SparkClaw as an ordinary local MCP server; the handshake, credential renewal and automatic switching between LAN and Relay all live in `link-helper`. Other third-party MCP clients connect through the same endpoint.
- The `service` class may call `ping`, `device.describe` and `mcp.dispatch` only. Conversation, approval and `domain.call` operations are refused.
- Identity mapping: the domain ID and device ID come from the `Principal`, the key thumbprint is the device fingerprint in the console directory, and the session ID is the link connection's identifier. The binding table keeps its fields; `ISCPSessionID` is renamed later.
- Both authorization layers stay. Joining through the console decides whether the device can connect; the ticket binding decides what it may do and which conversation it is bound to. Revoking the device in the console drops its connection at once; revoking the binding in Settings refuses its calls at once.
- Settings: ticket issuance, the binding list, and the "ISCP access" and "LAN access" switches keep their places. The switches now correspond to the link path (`iscp` or `lan`). The former ISCP pairing entry keeps its place; it now shows how to join through the console and no longer starts a local pairing (D7).
- The existing "submit an operation, then query its result" pattern is request and response, so it applies directly and needs no subscription.
- Old bindings are recorded under the old device identity and cannot be carried over. At the switch, issue one new ticket and bind again; the old bindings are voided.

Dependencies and unverified points:

- The machine that runs LocalMind must be able to run `link-helper`. If it cannot start a child process, embed the `linkclient` library from `services/link` instead.
- The self-hosted console (`services/link/devconsole`) accepts four types today: `sparkclaw`, `desktop`, `phone`, `watch`. Adding `service` (D11) changes issuance and the directory; the size of that change has not been assessed.
- LocalMind's configuration is released as a pair with SparkClaw.

### 6.2 Store: Memory and Postgres (D3)

- Delete `FileStore`, `Snapshot` and the file durability layer (about 3.3k lines and about 10 test files).
- The default backend becomes `postgres`: `config/defaults.go`, `configs/sparkclaw.default.json`, `docker/compose.yaml`, `store/runtime.go`.
- A configuration that names `file` fails at startup with an explicit error; there is no silent fallback.
- `MemoryStore` stays, for the transient execution store, evaluations, `link-qualification-backend` and tests.
- `cmd/ezmcd-session-probe` moves to Memory or is deleted.
- There is no migration from file data to Postgres: production has always been Postgres.
- A new repository touches two implementations. Wiring collapses to one `Repositories` value in place of the 23-positional-argument `newRepositorySet`.

### 6.3 Business rules: one implementation, several entries

- Approval resolution becomes an `internal/approval` service. HTTP, link, Telegram and WeChat only map their protocol.
- Conversation, settings, goal and medicine logic moves into their own service packages. Entries return typed errors and no longer use HTTP status codes as the business contract.
- A run result carries a typed outcome; finishing a run goes through one `finishRun`.

### 6.4 Tools and domains: the registry is the single source of truth

- Tool name, risk, required authorization, result adapter and approval wording all derive from the registry entry.
- Operator controls and execution authorization read the entry's metadata and stop matching name prefixes.
- `toolhub` splits into `toolhub/core` and per-domain subpackages (documents, browser, weather, McDonald's, medicine, schedule). Each domain registers itself with core; core imports no domain package.
- The domain code in `agent` moves into subpackages along the same lines and joins the stage loop through the Profile interfaces.
- Mail provider differences become capability fields on `Provider`.

## 7. Phases

Each phase is delivered on its own. Behavior fixes and mechanical moves never share a commit.

### Phase 0: fix errors

| Item | Content | Acceptance |
|---|---|---|
| 0.1 | One approval resolution service (E1) | All four entries apply the same checks to the same approval; channel tests pass after migration |
| 0.2 | Typed run outcome; delete text matching (E2) | A normal answer that starts with "无法完成" is recorded as completed |
| 0.3 | Operator controls and `mcd.` authorization read registry metadata (E3, E8) | A table-driven test covers every registered tool |
| 0.4 | Conversation delete and rename become shared functions (E4) | HTTP and link behave the same |
| 0.5 | Fix CI: remove the missing script, add vet and tests for `services/link` (E6) | CI passes |
| 0.6 | The small items of 4.2: timeouts, byte truncation, the silent assertion | One test each |

Items 0.1, 0.2 and 0.3 change externally visible behavior. Following the playbook, they are committed separately and listed in the report.

### Phase 1: purge history and delete

| Item | Content |
|---|---|
| 1.1 | Purge `data/qualifications` from git history (D2); steps in section 8. It runs right after phase 0 is finished and pushed (D12), so history is rewritten once. |
| 1.2 | Delete the file backend and change the default to Postgres (D3, see 6.2). |
| 1.3 | Delete the 27 old workflow revisions and the `legacyWorkflowProfile` wrapper (D6). Keep `completeRetiredLegacyRun` as the fallback. |
| 1.4 | Delete HTTP routes that have no client (D5): `/api/v1/executions*`, `/api/v1/installations`, `/chat`, `/api/tools/{name}/invoke`, `/api/profiles*`, `/api/message-history`, `/api/deliveries*`. Update `scripts/run-eval.sh` and `gateway/evals.go` first. |
| 1.5 | Delete everything in 5.1 except the old Bridge stack. |
| 1.6 | Archive documentation: `docs/` keeps current references only; implemented designs move to `docs/designs/`, retired material to `docs/archive/`, dated reports to `docs/reports/`. The `zh-cn` mirrors move with them. Rewrite the opening of `architecture.md` and the stale statements in `README.md`. |

### Phase 2: one transport (D1)

| Item | Content |
|---|---|
| 2.1 | Contract and console: add the `service` device type and the `mcp.dispatch` operation; the operation table restricts by device class and `domain.call` methods declare their allowed classes. Update the [link contract](link-contract.md) and its test vectors. |
| 2.2 | Gateway: add the `mcp.dispatch` handler; `link-helper` gains the local MCP endpoint mode. |
| 2.3 | The LocalMind machine joins the domain, switches to the local endpoint, and binds with a newly issued ticket. Verify the Relay and LAN paths on work2: `tools/list`, one ordinary call, one call that needs approval, and refusal after revocation. |
| 2.4 | Move projection and activity to `internal/projection`. |
| 2.5 | Delete the old Bridge stack (including the JingSi entry inside it, D9), `POST /mcp`, `iscppairing` and its routes, `/api/pairing/*`, the second Relay client, and their entries in the Dockerfile and deployment scripts. |
| 2.6 | The ISCP pairing entry in Settings keeps its place and shows how to join through the console (D7). |
| 2.7 | Delete `/api/clients` and the client list in the host WebChat's Settings (D8). First confirm that the host WebChat's own sign-in does not depend on it. |

Item 2.5 was to run only after 2.3 is verified. On 2026-12-10 the owner decided not to wait for 2.3; 2.5 and 2.6 are implemented, and 2.3 remains to be verified on work2.

### Phase 3: single source of truth

- Tool names, result adapters and approval wording derive from the registry; delete tool-name literals outside `toolhub`.
- Mail `Provider` capabilities; login-state detection becomes one typed result; one language check.
- The desktop allow-list derives from `TYPED_ROUTES`; add a test that reconciles domain method names with the Go side.
- One set of configuration defaults; generate `store/operation.go`.
- The mail script contracts merge into a single product of `build.mjs`. The script revision takes part in admission binding, so this needs a paired release.

### Phase 4: service layer and domain packages

- Goal, medicine and settings logic moves from `gateway` to service packages shared by HTTP and link.
- One `finishRun` (E5).
- Split `toolhub` and `agent` by domain. Weather and PPT checks go first, then documents, browser, McDonald's, medicine and goals.
- Domain rules in the shared routing prompt move to their Profiles.

Package splits are pure moves, one domain at a time, one commit per domain.

### Phase 5: store and channel convergence

- Add one retention task covering the tables in 4.2. The retention window of an idempotency ledger must exceed its longest reconciliation period.
- Extract a shared idempotent-receipt primitive and replace the ledgers of 5.3 one by one.
- Telegram and WeChat share one channel-neutral dispatcher.
- LocalMind joins the generic MCP manager as a profile with contract validation.
- Move the older store domains to the "engine over a records interface" pattern that mail already uses.

This phase touches the core tables for runs, delivery and MCP and carries the highest risk; change one domain at a time.

### Separate project

Merging the two shells `App.tsx` and `LocalWorkbench.tsx`, and moving about 190 inline strings into i18n. Both touch the interface; under the project's UI change boundary, each needs a regression of the original interactions.

## 8. Purging git history (D2)

This cannot be undone and rewrites every commit hash. The owner confirms again before it runs. Timing: after every phase 0 commit is pushed (D12).

1. Copy `data/qualifications` to a private directory outside the repository.
2. Confirm that every commit to keep is merged into local `main`; list the worktrees and branches still in use.
3. Rewrite history with `git filter-repo --path data/qualifications --invert-paths`.
4. Add `data/qualifications/` to `.gitignore` and rewrite the two design documents that reference it.
5. Force-push `main` and every branch and tag that is kept.
6. Re-clone every checkout: this machine, work2 and each worktree.
7. Ask GitHub to remove unreachable objects and cached views.

Consequences:

- Old commit hashes in historical documents, release records and image tags no longer resolve. Image tags stay as historical names.
- Content that was pushed should be treated as already exposed. Purging history only stops further spread.

## 9. Open questions

| ID | Question | Default |
|---|---|---|
| Q2 | Can the machine that runs LocalMind run `link-helper`? | Yes; if not, embed `linkclient` |
| Q3 | Confirmed (2026-12-09): the old Bridge is no longer enabled. | Confirm on work2 that no process remains before deleting |
| Q4 | Confirmed (2026-12-09): `emaildiagnostics` and its command stay as an offline tool. | — |
| Q5 | Confirmed (2026-12-09): once evaluation code leaves the production binary, the WebChat evaluation page entry stays and is disabled. | — |
| Q6 | How JingSi connects to link later (D9). | Write a separate design before JingSi is enabled |

## 10. Verification

- Before each phase, record the test baseline as in step 0 of the playbook.
- After each commit, run `go build ./...`, `go vet ./...` and the tests of the affected packages; at the end of a phase, run the full gateway and `services/link` suites.
- Frontend changes run `tsc -b` and `npm run build`; for pure moves, a bundle-size comparison is the evidence of unchanged behavior.
- Phase 2 needs real devices: the LAN and Relay paths of the desktop, phone and watch, and LocalMind's MCP calls.
- For changes that touch the interface, verification covers the original interactions, not only the new function.

## 11. Execution status and open items

Checked on 2026-12-10 against `1de1d318`. `go build ./...`, `go vet ./...` and the full test suites of the gateway and `services/link` pass; the WebChat suite (608 tests) and build, the desktop suite (389 pass, 2 skipped), the workbench-contract and managed-script checks and the local preview build pass on Node 26. work2 still runs the deployed `0deb31a0`; nothing after it is pushed or deployed. The [refactoring report](reports/architecture-refactor-report-20261210.md) lists what changed in this pass.

### 11.1 Structure

| ID | Item | Status |
|---|---|---|
| L1 | Dependency direction in `agent` | Done. Domain subpackages join the core through `workflowprofile` interfaces and core extension points (`hooks_*.go`); only the composition files `domains*.go` import them, enforced by the `domain_imports_*_test.go` guards, which have no exception since the follow-up pass (11.6). |
| L2 | Domain code at the top level of `agent` | Done. Documents, browser, weather and goal files moved into their subpackages; mail and schedule have new subpackages `agent/mail` and `agent/schedule`; the browser login handoff became the generic `login_handoff.go` (11.6). The profiles that were not in scope (AI chat, LocalMind, coding agent, conversation answer, internet search) stay at the top level. |
| L3 | `toolhub/core` imports domain packages | Done. Domain host methods moved to a `Host` interface in each domain package; `core/imports_test.go` guards it. |
| L4 | Tool-name literals | Done. Classified: production code outside `toolhub`/`toolspec` has no tool-name literal; the remaining equal strings are typed capability, workflow and outcome-adapter IDs in `app` and a store operation ID. `toolspec/literals_test.go` guards it. |
| L5 | Schedule tools at the top level of `toolhub` | Done: `toolhub/schedule`. |

### 11.2 Verification

| ID | Open item | Done when |
|---|---|---|
| L6 | Item 2.3 is not verified. LocalMind's MCP access over the link layer has not run on work2, and the old entries were deleted in 2.5, so this path has neither evidence nor a fallback. | On work2, over both Relay and LAN: `tools/list`, one ordinary call, one call that needs approval, and refusal after revocation. Needs the LocalMind machine joined through the console. |
| L7 | Real-device verification of phase 2 is incomplete. Recorded: the Mac and the phone exchange messages over Relay. Not recorded: the watch, and the LAN path of any client. | Each of desktop, phone and watch has one recorded exchange on each path. |
| L8 | The manual checklist of 2026-12-09 ran against the Gateway before the refactoring and was not repeated afterwards. | The checklist is repeated against a deployed build that contains this pass, or its items are retired one by one. |

L9 (desktop and WebChat suites) is done; see the first paragraph.

### 11.3 Small items of section 4.2

All done: OCR outcomes are typed errors (`documentocr.Classify`); `GET /readyz` only checks the runtime directories, which startup creates; bearer authentication writes `TouchClient` at most once a minute; `app` is a pure-types leaf again (`app/leaf_test.go`); a test reconciles 27 WebChat contract types with the Gateway's JSON fields (it found and removed `ModelCall.fallback`); the desktop main process records its 76 ignored promise rejections in a bounded diagnostics log, and the 12 empty `try`/`catch` blocks left are expected failures. The frontend types are still written by hand; generating them remains a possible later step.

### 11.4 Documentation and follow-ups

- Done: the [refactoring report](reports/architecture-refactor-report-20261210.md), `CHANGELOG.md`, and the quick reference of the [refactoring playbook](refactor-playbook.md).
- Decision needed: the passive notification inbox has no writer. Its only writer was LocalMind's document and comment mention push over the old Bridge. Restoring it means a new link operation for the `service` class (6.1.1 allows only `ping`, `device.describe` and `mcp.dispatch`) and a LocalMind change; the alternative is to retire the inbox and its WebChat entry.
- Step 7 of section 8 is open: ask GitHub to remove unreachable objects and cached views.

### 11.5 Process

Section 7 asks for each phase to be delivered on its own. The code was written in one pass (about 150 commits after the survey base) and deployed once, taking the schema from 27 to 31; rollback depends on the cold dump taken at deployment. Commits did keep one topic each and kept behavior fixes apart from mechanical moves.

### 11.6 Follow-up pass (2026-12-10)

The code items of the [refactoring follow-up plan](refactor-followup-plan.md) (F1, G1 to G6, F6, F9) are on local `main`, `43ac6452` to `ef8fb238`, not pushed or deployed; `go build ./...`, `go vet ./...` and the full gateway and `services/link` suites pass. The [refactoring report](reports/architecture-refactor-report-20261210.md) has the commits, the review of each pile and the full tables. In short:

| Measure | Before (`347a8670`) | After (`ef8fb238`) |
|---|---|---|
| Non-test lines: `agent` tree / top level / `agent/browser` / `workflowprofile` | 48,575 / 27,733 / 3,269 / 2,404 | 48,320 / 26,218 / 4,651 / 2,282 |
| Non-test lines: `toolhub` tree / top level | 21,526 / 4,085 | 21,512 / 4,071 |
| G2 single-domain symbols of `workflowprofile` | 97 | 89 (74 called by the core, 15 with a recorded reason) |
| G3 core aliases of `workflowprofile` | 128 | 0 |
| G4 largest interface / interfaces over 8 methods / files over 1000 lines | 16 / 12 / 16 | 16 / 12 / 14 |
| G5 domain-named files: `agent` / `toolhub` | 9 / 9 | 7 / 8 |
| G6 domain imports of the shared layer | 1 | 0 |

`browser_login_block.go` became `login_handoff.go`: the core keeps the pause and resume lifecycle and asks `workflowprofile.LoginHandoffProfile` (8 methods) for every sign-in decision, which `agent/browser` supplies. A golden test records the handoff's audit sequence; it did not change. The ratchets in `internal/ratchet` fail when a number rises.
