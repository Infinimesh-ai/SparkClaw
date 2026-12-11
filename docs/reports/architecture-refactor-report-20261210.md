# Architecture refactor report — 2026-12-10

Language: English | [简体中文](../../zh-cn/docs/reports/architecture-refactor-report-20261210.md)

The [architecture refactoring plan](../architecture-refactor-plan.md) is implemented in code through `1de1d318`, except one file of L1/L2 and the verification items that need devices, LocalMind or a deployment. work2 runs the earlier `0deb31a0`; nothing after it is pushed or deployed. The gateway and `services/link` suites, the WebChat and desktop suites, and the contract and build checks pass.

## Completed

Phases 0 to 5 of the plan were written on 2026-12-09/10 (see section 11 of the plan). This pass closed the items section 11 had left open:

- **Domain packages in `agent` (L1, L2).** Domain subpackages join the core through `workflowprofile` interfaces (for example `ApprovalComposerProfile`, `ApprovedFinalAnswerProfile`, `LoginHandoffProfile`, `DocumentPolicyHost`) and core extension points in `internal/agent/hooks_*.go` (grounded summaries with ordered phases, intent targets, outcome refinements, approval composers, document context, scoped reads, route admission). Only the composition files `internal/agent/domains*.go` import a domain subpackage; three `domain_imports_*_test.go` guards enforce it. Documents, browser, weather and goal code moved into their subpackages; mail and schedule have new packages `agent/mail` and `agent/schedule`.
- **`toolhub` (L3, L5).** `core.Host` carries no domain types; McDonald's, medicine, browser and weather declare their own `Host`. Schedule tools moved to `toolhub/schedule`; `core.Registration` gained `Resource` for execution-scope requirements.
- **Tool names (L4).** No tool-name literal remains in production code outside `toolhub`/`toolspec`; `toolspec/literals_test.go` keeps it so.
- **Small items of section 4.2.** Typed OCR outcomes; `/readyz` without side effects; throttled `TouchClient`; `app` a pure-types leaf again; a WebChat/Gateway contract reconciliation test; a desktop diagnostics log for ignored errors.
- **Documentation.** `CHANGELOG.md` lists the removals and behavior changes of the whole refactor; the playbook's quick reference describes the current layout.

## Behavior changes

The whole refactor's changes are listed in `CHANGELOG.md`. This pass added:

- `GET /readyz` returns 503 when a runtime directory is missing instead of creating it; startup creates the directories.
- Bearer authentication records a client's last-seen time at most once a minute.
- The desktop writes `<userData>/logs/desktop-diagnostics.log` (scope, error name and code, a bounded message; at most one line per scope every 5 s; rotated at 1 MiB).
- The WebChat type `ModelCall` no longer declares `fallback`, which the Gateway never sent.

The `agent` and `toolhub` moves are meant to change no behavior; ordered checks keep their order and every commit passed the agent, gateway and cmd suites.

## Leftovers

- **`browser_login_block.go`** (1562 lines) still imports `agent/browser`. It drives the run lifecycle directly (about 25 Runtime methods), so it needs a lifecycle Host interface, `Result` and the stream handler in `workflowprofile`, and the browser outcome adapters moved first. Not done here to avoid behavior risk.
- **Profiles out of scope** (AI chat, LocalMind, coding agent, conversation answer, internet search) stay at the top level of `agent`.
- **Verification on devices** (L6, L7, L8): LocalMind over the link layer on work2, the watch and the LAN path of each client, and the manual checklist against a deployed build containing this pass.
- **Passive notification inbox** has no writer since the Bridge was deleted; restoring it needs a new link operation for the `service` class and a LocalMind change, or the inbox is retired. This needs the owner's decision.
- **GitHub cache purge** (step 7 of the plan's section 8) needs a request to GitHub support.
- **Frontend types** are still hand-written; the reconciliation test covers 27 of them.
