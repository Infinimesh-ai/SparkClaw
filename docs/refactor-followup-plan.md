# Refactoring Follow-up Plan

> Language: English | [简体中文](../zh-cn/docs/refactor-followup-plan.md)

Date: 2026-12-10. Status: plan, not started. Based on local `main` at `347a8670`.

This document lists what is left after the [architecture refactoring plan](architecture-refactor-plan.md) and the order to do it in. The findings behind it are in section 11 of that plan and in the [refactor report](reports/architecture-refactor-report-20261210.md). Execution follows the [refactoring playbook](refactor-playbook.md).

## 1. Where things stand

- Local `main` is `347a8670`, 44 commits ahead of the remote. Nothing after `0097d092` is pushed or deployed; work2 runs `0deb31a0`.
- `go build ./...`, `go vet ./...` and the full suites of the gateway (96 packages) and `services/link` pass on `347a8670`.
- The structure items L1 to L5 of the plan are closed, except one file: `internal/agent/browser_login_block.go`.
- The verification items L6, L7 and L8 are open. None of the 44 commits has run on a device or on work2.

## 2. Work items

| ID | Item | Needs | Done when |
|---|---|---|---|
| F1 | Record a baseline for the browser login handoff on the current code | A Mac with SparkX, a site that asks for sign-in | One handoff runs end to end on a real device, and the audit event sequence of a handoff is recorded by a test (section 4.3) |
| F2 | Push and deploy the 44 commits | Owner's authorization for the push and for the work2 deployment | work2 and the Mac run a build of `347a8670` or later; rollback assets are recorded |
| F3 | L7: watch and LAN path | Watch, phone, Mac on the same network as work2 | Each of desktop, phone and watch has one recorded exchange on Relay and one on LAN |
| F4 | L8: repeat the manual checklist of 2026-12-09 | The deployed build of F2 | Each checklist item is repeated or retired, with the result recorded |
| F5 | L6: LocalMind's MCP access over the link layer. **Deferred by the owner on 2026-12-10; not part of this plan's order.** | The console supports the `service` type; the LocalMind machine can run `link-helper` | On work2, over Relay and LAN: `tools/list`, one ordinary call, one call that needs approval, refusal after revocation |
| F6 | Move `browser_login_block.go` into `agent/browser` | F1; preferably F2 to F4 first | Section 4 |
| F7 | Decide the passive notification inbox | Owner's decision | Either a new link operation for the `service` class writes it, or the inbox is retired |
| F8 | Ask GitHub to remove unreachable objects and cached views | A request to GitHub support | GitHub confirms |
| F9 | Clear the piles that the moves left | — | Section 6 |
| F10 | Rules and ratchets so that a move does not pile code up elsewhere | — | Section 5 |

## 3. Order

1. **F1 first.** The login handoff has never completed on a real device: item 20 of the 2026-12-09 checklist did not reach the handoff entry. Without a baseline, F6 has nothing to compare against.
2. **F2, then F3 and F4.** Verify the 44 commits before more structural work is stacked on them. F3 and F4 run against the build that F2 deploys.
3. **The ratchets of F10** (G1 to G6): they go in before more code moves.
4. **F6**, in the four steps of section 4. Each step is one commit and can be deployed on its own.
5. **Deploy F6 and repeat the handoff of F1** on a real device.
6. **F9**: clear the existing piles. The pass is finished when the ratchet numbers of section 5.3 are lower than at its start and the `agent` tree is no larger.
7. **F7 and F8** have no ordering constraint. **F5 is deferred** until the owner reopens it.

Steps that need the owner: the push and the deployment in F2, the decision in F7, and the request in F8.

## 4. Moving `browser_login_block.go` (F6)

### 4.1 What the file holds

The file is 1562 lines in four parts:

| Part | Lines (about) | Content | Risk |
|---|---|---|---|
| Core code in the wrong file | 20 | `blockPersistedWorkflowResume` (called from three other core files), `clonePlanArgs`, `firstURL` | Low |
| Pure functions | 530 | Field normalization, sign-in observation text, the owner-facing messages, reply intent, tab target, the reset after a handoff | Low |
| Recording a handoff | 140 | `recordBrowserLoginBlockFromToolCall`, called from two places in the stage loop | Medium |
| The resume state machine | 870 | `resumeBrowserLoginBlock` (one function of 430 lines) and 15 Runtime methods | High |

The state machine uses these Runtime internals directly: `finishRun`, `saveRun`, `runToolPlan`, `resultForExistingRun`, `resumeMatchedWorkflow`, `blockWorkflowSetup`, `workflowResultForRun`, `bindIntegrationRun`, `completeRetiredLegacyRun`, the audit writer, the runtime instance ID and the Workbench continuation guard. It reaches `agent/browser` through 14 symbols only.

### 4.2 Design: split by responsibility, do not move the pile

An earlier draft of this plan moved the whole state machine into `agent/browser` behind a new `HandoffHost` interface of about ten methods. That is rejected under the rule of section 5: 870 lines that drive the run lifecycle would sit in the browser package and reach back into the core through a wide interface. The code would change address and keep every dependency.

The file mixes two responsibilities, and each goes to its owner:

| Responsibility | Owner | Content |
|---|---|---|
| Pausing and resuming a run for the owner | Core | Claiming a transition, the lease, versioned updates of the block, ending the run, continuing the Workflow, the Workbench guard |
| What a browser sign-in looks like | `agent/browser` | Detecting it from a tool result, the owner-facing messages, reading the owner's reply, matching the page to the target, which stage to reset to, which transitions survive |

The core keeps the lifecycle and asks the Profile for decisions through `LoginHandoffProfile`, which exists already. No Host interface is added.

| Step | Change | Kind | Acceptance |
|---|---|---|---|
| 1 | Move the core code that is in the wrong file: `blockPersistedWorkflowResume` to `workflow_dispatcher.go`; `clonePlanArgs`, `firstURL` and the two `toolResult…FromSummary` helpers to the core files they belong to | Move inside the package | Build and `agent` tests pass |
| 2 | Move the browser knowledge to `agent/browser`: the pure functions (about 530 lines), `browser_auth_assessment.go`, `browser_format.go` and `adaptBrowserSnapshotOutcome`, with their unit tests. A helper they need goes to `workflowprofile` only if a second domain uses it today; otherwise it moves with them or stays in the core and is passed in | Move across packages | Same; `workflowprofile` gains no symbol with a single domain user |
| 3 | `LoginHandoffProfile` returns the decisions the core needs: record a handoff from a tool call, the messages, the reply intent, whether a revision can resume, the reset stage and preserved transitions, and the check that the page matches the target. The core calls these in place of the 14 `agent/browser` symbols | Interface change | The interface has at most 8 methods; the audit sequence of section 4.3 is unchanged |
| 4 | The file becomes `login_handoff.go`: no import of `agent/browser`, no browser tool name. Split the 430-line `resumeBrowserLoginBlock` into one function per handoff status. Delete the exception in `domain_imports_browser_test.go` | Split inside the package | No function over 120 lines; the guard passes with no exception; the audit sequence is unchanged |

Acceptance of F6 as a whole, measured on non-test Go lines against `347a8670`:

- The `agent` tree does not grow.
- The top level of `agent` shrinks by at least 600 lines.
- `agent/browser` grows by no more than what step 2 moves in.
- `workflowprofile` grows by no more than the interface declaration of step 3.
- No new Host interface, no new alias of the form `var x = workflowprofile.X`.

### 4.3 Verification

- **Audit sequence test (part of F1).** Before step 3, add a test that runs one handoff through the Runtime with the memory store: sign-in detected, visible handoff, owner replies, hidden validation, the Workflow resumes and completes. It records the type and fields of every audit event and the status of the login block after each update. Steps 3 and 4 must leave that record identical.
- **Recovery cases.** The state machine recovers from a restart in each of the statuses `reopening_visible`, `validating_visible`, `transferring`, `validating_hidden` and `resuming_workflow`. Whether the existing tests cover all five was not checked; check before step 3 and add the missing ones.
- **Each commit:** `go build ./...`, `go vet ./...` and the `agent` tests. **After step 4:** the full gateway suite.
- **Real device, after deployment:** repeat the handoff of F1, then one cancel and one wrong-page reply.

### 4.4 Risks

- **Crash recovery.** The state machine relies on versioned updates (20 calls to `UpdateBrowserLoginBlock`), a two-minute transition lease and claims by runtime instance ID. The order of store writes must not change in steps 3 and 4.
- **Context scope.** `bindIntegrationRun` is released by a `defer` that covers the whole resume; the Workbench guard replaces the context. Splitting the function in step 4 must keep both scopes.

## 5. Moving is not decoupling (F10)

The owner's requirement (2026-12-10): the refactoring must not take what was changed and pile it up in another place. A dependency that changes address is still there.

### 5.1 What the last pass did

Measured on non-test Go lines, from the first pass (`0097d092`) to now (`347a8670`):

| Place | Before | Now | Change |
|---|---|---|---|
| Top level of `agent` | 31.5k | 27.7k | −3.8k |
| `agent/documents` | 4.6k | 6.8k | +2.2k |
| `agent/workflowprofile` | 1.1k | 2.4k | +1.3k |
| `agent/browser` | 2.3k | 3.3k | +1.0k |
| `agent` tree in total | 46.6k | 48.6k | +2.0k |

The core lost 3.8k lines and the tree gained 2.0k. The difference is glue: interfaces, extension points and aliases.

Three piles formed:

- **`workflowprofile` is mostly single-domain code.** Of the 187 symbols of it that the `agent` tree references, 36 are used by two or more domains, 103 by exactly one (documents 49, browser 35, medicine 8), and 48 by the core only. A shared layer should be the 36.
- **58 aliases** of the form `var x = workflowprofile.X` remain in the core. The code moved and the old names stayed, so the callers were never changed.
- **15 `hooks_*.go` files** (675 lines) are the core's extension points. Some are generic; some carry a domain name (`hooks_document_context.go`, `hooks_document_evidence.go`) and serve one domain.

Single-domain use is legitimate for a contract that the core calls and one domain implements. The count is a signal to review, not a verdict; section 6 does the review.

### 5.2 Rules for a move

| ID | Rule |
|---|---|
| M1 | Code goes to its only user. A symbol enters a shared layer only when two domains use it today, or when the core calls it and a domain implements it. "Might be shared later" is not a reason. |
| M2 | A move states what became simpler: an import removed, an interface narrowed, lines deleted. A move that only changes the path is not done. |
| M3 | The total does not grow. Glue counts. A pass ends with the tree no larger than it began. |
| M4 | No alias stays behind. Callers change to the new name in the commit that moves the code. |
| M5 | A wide Host interface means the moved code still drives its old owner. Split the responsibilities instead: the owner keeps the mechanism and asks the domain for decisions. An interface over 8 methods needs a written reason. |
| M6 | A file over 800 lines is not moved whole. Split it by responsibility first; each part goes to its owner. |
| M7 | A core file or type named after a domain is a pile waiting to form. It is either generic and renamed, or domain code and moved. |

### 5.3 Guards

> Removed on 2026-12-11 at the owner's decision: the ratchet tests (`internal/ratchet`, G1 to G6) and the rule that a rise needs approval. The dependency-direction tests named below stay, and rules M1 to M7 are checked in review. The rest of this section records the mechanism as it was.

The dependency-direction rules already hold in tests (`agent/domain_imports_*_test.go`, `toolhub/core/imports_test.go`, `app/leaf_test.go`, `toolspec/literals_test.go`). They check where imports point; they cannot see a pile. These ratchets can. Each records today's number in a checked-in file and fails when the number rises:

| Step | Ratchet | Today |
|---|---|---|
| G1 | Non-test lines: the `agent` tree, the top level of `agent`, `workflowprofile`, the top level of `toolhub`, each domain subpackage | 48.6k, 27.7k, 2.4k, 4.1k |
| G2 | Symbols of `workflowprofile` used by exactly one domain | 103 |
| G3 | Aliases to `workflowprofile` in the core | 58 |
| G4 | Methods of the largest interface in the `agent` and `toolhub` trees; files over 1000 lines | 13 (`StageRuntime`); 16 files |
| G5 | Domain-named files at the top level of `agent` and `toolhub` | `agent`: 9; `toolhub`: 9 |
| G6 | `workflowprofile` and `toolhub/core` import no domain package. One violation today: `workflowprofile/browser_payload.go` imports `toolhub/browser` | 1 |

Raising a number needs the owner's approval and a line in the commit message. Lowering it is part of the commit that earns it.

G1 to G6 go in before F6. They add tests and change no production code.

### 5.4 Process

- **Before a move**, write one sentence: what depends on what today, and which dependency is gone afterwards. If no dependency goes, do not move.
- **After a pass**, the report gives the table of 5.1 for that pass and the ratchet numbers before and after.
- **"Done"** means the numbers went down, not that the files are in new folders.
- The playbook and the engineering baseline take M1 to M7 and this definition of done.

### 5.5 What the ratchets do not catch

- A generic interface with one domain's fields in it.
- The same logic written in two domains.
- Coupling outside Go: the desktop, WebChat and the phone and watch repositories.

The periodic review of the playbook stays for these.

## 6. Clearing the piles that exist (F9)

Each item is a review first. The numbers are signals from the 2026-12-10 check, not confirmed defects.

| Item | Work | Done when |
|---|---|---|
| P1 | Go through the 103 single-domain symbols of `workflowprofile`, documents and browser first. A contract the core calls stays. Anything else moves into its domain. | The G2 number is down to the contracts, each listed with its core caller |
| P2 | Remove the 58 aliases: callers use the real name | G3 is 0 |
| P3 | `DocumentPolicyHost` (8 methods), `DocumentRecordHost`, `hooks_document_*.go`, `stage_runtime_document_policy.go`: decide generic or document. Generic ones lose the domain name; the rest move | No document-named symbol in the shared layer or the core without a recorded reason |
| P4 | `workflowprofile/browser_payload.go` stops importing `toolhub/browser` | G6 is 0 |
| P5 | Nine domain-named files at the top level of `toolhub`: `mcd_purchase.go`, `managed_browser.go` (511 lines), `medicine_repository.go`, `reminders.go`, `documents_api.go` and four `email_*.go`. Find out why each was left, then move it or record the reason | G5 for `toolhub` is down or explained |
| P6 | Files over 1000 lines inside domain packages (`goals/execution.go` 1702, `weather/card.go` 1169, `documents/xlsx_patch.go` 1081, `browser/workflow_r2.go` 1074): split by responsibility when the file is next changed | G4 goes down over time; no deadline |

Progress on 2026-12-11:

- P5, mail: the four `email_*.go` files became the `toolhub/mail` domain (`b77bcb28`). The hub keeps only the three backends behind `mail.Backends` (3 methods). Domain-named files at the top level of `toolhub` went from 8 to 4; the top level from 4071 to 3708 lines; the `toolhub` tree from 21512 to 21492. Still open in P5: `documents_api.go`, `managed_browser.go`, `mcd_purchase.go`, `reminders.go`.
- P5, the other four files (2026-12-11, second pass). Domain-named files at the top level of `toolhub` went from 4 to 2; the top level from 3708 to 3174 lines; the `toolhub` tree from 21546 to 21545; interfaces over 8 methods from 12 to 11. The moves raised `toolhub/browser` by 481 lines and `toolhub/mcd` by 52, which needs the owner's approval.
  - `managed_browser.go` became `browser.ManagedWindows` in `toolhub/browser/managed_window.go`. It was left because its functions were `ToolHub` methods; they only used the browser adapter and one configuration flag, so the type now takes those two and no longer depends on the hub. The gateway receives `hub.ManagedBrowserWindows()` and calls `Open` and `Close`.
  - `mcd_purchase.go` became `toolhub/mcd/ordering.go`: functions over `mcd.OrderingHost` (2 methods: the bound selection and the generic `ToolResourceAvailable`). `OrderTools` in `agent/mcd` went from 10 methods to 6.
  - `reminders.go` and `documents_api.go` stay, each with the reason in its header. Their `Host` implementations moved to the composition file `domains.go`, where the other domains' already are. What stays are the entry points the Runtime calls on the hub: two for reminders (policy context, cancel summary) and the sealed PPTX and document entry points. Removing them means moving the Runtime's sealed PPTX flow (`tool_plan_pptx.go`, approval, manual calls) behind a Profile in `agent/documents`, and giving the two reminder questions a generic per-tool hook; until then a direct call would make the core import a domain package.
- P6: the four files were split inside their packages by responsibility (`26fa340e`); no code line changed. Files over 1000 lines went from 14 to 10. The package and import headers of the new files raised the line ratchets by 66 in `agent` and 54 in `toolhub`, approved by the owner.

Profiles outside the plan's scope (AI chat, LocalMind, coding agent, conversation answer, internet search) stay at the top level of `agent`.

## 7. Reporting

When F6 and F10 are done, update section 11 of the [architecture refactoring plan](architecture-refactor-plan.md) and add the result to the report, in the playbook's format: completed, behavior changes, leftovers.
