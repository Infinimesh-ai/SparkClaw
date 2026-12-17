# SparkClaw Development

> Language: English | [简体中文](../zh-cn/docs/development.md)

Workbench entry points: `internal/workbench` selects bounded context; `internal/execution` controls admitted requests; `internal/browserhost` owns scoped Controller access and browser write receipts; `internal/mailsync` projects authoritative mail. Device runs derive views of the resident runtime (`Runtime.WithBrowser`, `Runtime.WithMCDSelection`) that reuse active providers, registry and policy. Host Store and desktop SQLite/files adapt persistence. Run `npm run check:workbench-contract`, `npm run test:desktop`, `npm run test:webchat` and the applicable Go checks; native coverage includes `test:browser-layout` in the desktop workspace, `qualify:desktop-mac-client` on Mac and the separate `qualify:desktop` Linux fixture. See the [implementation ledger](archive/workbench-convergence-implementation.md).

Desktop conversations created by the original workbench use the first saved
question as their title, with whitespace collapsed and a 42-code-point limit.
ClientStore commits the title with the local message/task and draft consumption,
before network submission; explicit titles and manual renames clear the pending
automatic-title flag. Schema 10 migrates supported versions 6–9 and backfills
visible default labels from their first user message without changing history,
drafts, files or timestamps. Old releases did not record title origin, so a
legacy title manually set to the exact default label cannot be distinguished
during that one-time backfill. Keep paired database backups for rollback to
schema-9 releases. No Gateway or transport protocol update is required.

The workbench's New conversation entry returns to the welcome input without
creating a ClientStore row; the row is created when the first question is sent
(or when a file must be stored in a conversation). If moving the welcome input
into that new row fails, the row is removed and the input stays on the welcome
page, so a later send never targets a missing conversation.

This guide is the contributor entry point. Read [Architecture](architecture.md)
for system ownership, [Workflow capabilities](workflow-capabilities.md) for the
shipped user surface, and the relevant component guide from the
[documentation index](index.md) before changing behavior.

The managed AI conversation userscript must remain non-visual: provider pages
receive no user-clickable export or batch controls. Single and batch export use
the fixed-command hidden bridge documented in
[AI conversation batch export](ai-conversation-batch-export.md); keep Controller,
qualification adapter, bundled script, manifest hash, and browser tests aligned.

Browser email `browser.email` r2 keeps separate human `read` and approval-gated
`send` operations. Background receiving is independently default-off per verified
owner/provider binding. `emailmanagement` now owns durable discovery, capture,
parse, model assignment/summaries, dependency refresh and per-mail viewing; its
lifecycle is assembled in Gateway bootstrap. Memory, File and PostgreSQL implement
the typed EmailRepository; WebChat uses owner-scoped ID APIs and safe downloads.
The default worker limits are one browser worker, one parser and two model workers,
a 60-second discovery tick, three-minute renewable leases, five-minute job deadlines
and at most 1,000 pending jobs admitted through a discovery command. Local model
mock mode leaves semantic work visibly failed instead of inventing successful output.
Provider script changes regenerate the Gateway contract with
`npm run sync:provider-contract --prefix tools/browser-controller`. Review
[email implementation and validation](designs/email-management-implementation.md) for real
provider limitations and pending release gates; fixture tests do not qualify them.

For source capture, set host `SPARKCLAW_BROWSER_EMAIL_WORKSPACE_ROOT` to the
existing directory shared with the Gateway workspace; relative source paths
must identify the same files on both sides. The fixed scripts preserve original
EML; the Gateway parses MIME after verified local capture. `mailparser` is now a
development-only dependency for historical offline qualification tools, not the production
reader. Current provider adapters fail when originals are unavailable. Timeline journals pin retries, immutable manifests verify source
bytes, and mutable read-state records remain separate. A `partial` receipt is
not complete collection, and receipt replay verifies files without consuming a
new message. See [email source data](designs/email-read-design.md) for limits and the
source integrity and historical qualification boundaries.

Focused synthetic checks are `node --test
tools/browser-controller/test/email-capture.test.mjs` and `node --test
tools/browser-controller/test/application-artifacts.test.mjs`. They do not replace live
provider acceptance or establish production deployment.

## Repository Map

```text
apps/webchat/              React/Vite owner workbench
services/gateway/          Go Gateway and runtime packages
configs/                   Runtime and model configuration
docker/                    Compose files, images, and environment templates
scripts/                   Setup, doctor, eval, and model helpers
eval/golden/               Golden cases and fixtures
benchmarks/                Model endpoint evidence
packages/                  Portable protocol/policy/schema notes
tools/document-runtime/    Declared document adapter dependencies
docs/                      Current English documentation
zh-cn/                     Simplified Chinese documentation mirror
```

Inside `services/gateway/internal`, dependency direction is generally:

```text
app contracts
  <- capability / semanticrouting / messagecontrol / delivery / document
  <- modelrouter / toolhub / policy / store / adapters
  <- agent Workflow runtime
  <- gateway HTTP and cmd/sparkclaw assembly
```

Owner packages must not import Gateway handlers or WebChat concerns. Adapters
implement typed interfaces; they do not redefine domain records.

## Setup

The validated host baseline is Ubuntu ARM64 with Go 1.27, Node.js 26, npm 11,
Python 3.12, and Docker. `.nvmrc`, CI, and Docker builds use Node 26 so host and
container validation stay on the same major version.

Install Go, Node.js, npm, Python, and pip as host tools available on `PATH`.
The root npm workspace owns all Node dependencies, while
`setup:document-tools` installs Python document libraries into the host user's
standard site-packages directory. The repository does not use a `.tools`
runtime or platform-specific toolchain directory.

```bash
npm run setup:host
```

Use the explicit product runtime that matches the models being exercised:

```bash
npm run start:local
npm run start:remote
```

Both commands first load `docker/env/sparkclaw.product.env`, then the selected
`docker/env/sparkclaw.local.env` plus `.env.local`, or
`docker/env/sparkclaw.remote.env` plus `.env.remote`. There is no mixed
hosted-chat/local-auxiliary mode and no partial product rebuild command that can
bypass profile validation.

Direct host processes are retained only for isolated mock/file and Vite
debugging as `npm run dev:gateway:host` and `npm run dev:webchat:host`.
See [Deployment](deployment.md) for Compose, auth, state backends, DGX Spark
models, and operational environment variables.

## Standard Verification

Run checks proportional to the change. The normal full local gate is:

```bash
cd services/gateway && go test ./...
cd services/gateway && go vet ./...
npm --workspace @sparkclaw/webchat test
npm --workspace @sparkclaw/webchat run build
bash scripts/doctor.sh
```

Also run:

- `bash scripts/run-eval.sh` for routing, Workflow, model, tool, policy,
  delivery, or user-flow changes;
- both versioned Compose expansions for Compose/config changes:

  ```bash
  docker compose --env-file docker/env/sparkclaw.product.env \
    --env-file docker/env/sparkclaw.local.env \
    -f docker/compose.yaml -f docker/compose.models.local.yaml \
    --profile product --profile models-local config --quiet
  docker compose --env-file docker/env/sparkclaw.product.env \
    --env-file docker/env/sparkclaw.remote.env \
    -f docker/compose.yaml --profile product config --quiet
  ```
- `npm run setup:browser` plus browser-focused tests/eval for browser transport
  or profile changes;
- the CI `docs` job rules locally or in CI for Markdown changes: every English
  document needs a `zh-cn/` mirror and all local links must resolve.

Use credential-gated live services only as additional evidence. Deterministic
tests must still cover unavailable, timeout, malformed, and authorization
failure paths.

## Change Workflow

1. Establish a clean behavioral baseline for the touched area.
2. Read the owning package, tests, config, and current component guide.
3. Identify one source of truth for every new fact or registry entry.
4. Change the smallest coherent owner boundary; avoid parallel compatibility
   paths unless persisted data explicitly requires one.
5. Add focused tests for success, failure, and contract boundaries.
6. Run the proportional verification matrix.
7. Update English and Chinese docs in the same change.
8. Inspect `git diff` for unrelated edits, generated churn, secrets, and stale
   names before handoff.

Follow the [Engineering baseline](engineering-baseline.md) for all work and the
[Refactoring playbook](refactor-playbook.md) for architecture cleanup.

## Capability And Workflow Changes

The current natural-language path is semantic graph -> one direct Fast decision
over the eligible candidates (route / clarify / no_route) -> grounding ->
deterministic route assembly. Do not add keyword fallback, a second capability
map, or a model-owned `RouteDecision`. See [Intent routing](intent-routing.md).

To add a user-facing capability:

1. Register its branch/leaf, route contract, operation, targets, and Workflow
   reference in `internal/capability`.
2. Implement exactly one versioned Workflow Profile for the leaf.
3. Register semantic variants with realistic examples, Tree distinctions, hard
   negatives, and source eligibility.
4. Add candidate-neutral deterministic grounding for required resources.
5. Register exact ToolHub capabilities with schemas, risk/effects, and outcome
   adapters.
6. Define Workflow nodes, transitions, argument bindings, completion evidence,
   retry bounds, and final projection.
7. Verify Catalog/profile/graph consistency, tool exposure, Policy/Approval,
   terminal failures, semantic confusion cases, and end-to-end delivery.
8. Update [Workflow capabilities](workflow-capabilities.md).

Only the active Workflow node exposes tools. A matched Workflow does not fall
back to a generic loop; the workflow step loop (see
[Workflow execution](workflow-execution.md)) is the only execution primitive.
Tools outside the matrix may remain registered for
future migration but are not advertised as current user features.

## Message, Schedule, And Delivery Changes

Use the shared contracts in `internal/app`, registries in
`internal/messagecontrol`, and Provider/Gateway code in `internal/delivery`.
Web is a registered delivery port, not a separate result path. Timer republishes
due content through Message Runtime and does not send directly.

Schedule edits/deletes must list pending owner-scoped records, resolve one
target, bind its current version, and mutate with compare-and-swap. Typed UI IDs
are hints, not permission to skip the fresh lookup. See
[Messaging and scheduling](messaging-and-scheduling.md).

A new connector must register its binding, delivery provider, optional inbound
runtime, capabilities, and shutdown. Gateway/Agent code must not branch on the
provider name.

## Browser Changes

The only execution backend is the checksum-pinned SparkClaw Browser Bridge and
owner-scoped Playwright Controller attached to the persistent SparkClaw
Chromium profile. Keep ToolHub contracts provider-neutral, Controller/session/
page ownership bounded, page evidence untrusted, and action refs tied to fresh
snapshots. Do not restore container Chromium, another browser profile, cookie
export, CDP, arbitrary Playwright code, or a second DOM collector. See
[Browser runtime](browser-runtime.md).

## Document Changes

Keep format inspection, high-level parsing, normalized evidence, context
projection, exact editor registration, approval, output-copy writes, and
post-edit preservation in one staged pipeline. New editors require exact
format/operation schemas and delta verification. See
[Document workflows](document-workflows.md).

Register each format or operation in the package that owns the fact:

1. Add ToolHub parser/editor execution, validation, locator construction,
   directory boundaries, and output projection to that format provider.
2. Add normalization, lifecycle, package verification, and preservation deltas
   to the `document` format policy.
3. Add route grounding, decision evidence/rules, argument binding/validation,
   schema materialization, and result evidence projection to the Agent format
   policy when orchestration differs.
4. Keep signature inspection centralized and use frozen capability `format` and
   `operation` qualifiers as the join. Do not import ToolHub implementation
   types into Agent or create a shared mega-registry.

Registration constructors must reject duplicate formats and operations. Add a
synthetic registration test and a shared-dispatch source guard when extending
the abstraction; prompt moves require an exact ordered snapshot before any
separate calibration change.

## WebChat Changes

Keep API transport in `apps/webchat/src/api/client.ts` and shared response/action
types in `apps/webchat/src/api/types.ts`. Gateway owns validation and public
projections. Add focused component/library tests for state logic and build the
full app. Inspect changed views at desktop and mobile sizes against a running
Gateway. See [WebChat](webchat.md).

## Store Changes

Use the typed interfaces in `internal/store/store.go`; do not recreate a broad
Store dependency. Runtime is limited to `cmd/sparkclaw` assembly and lifecycle.
Consumers receive only their required repositories.

Keep shared normalization, command, replay, and reconciliation semantics in
`<repository>_contract.go`. Implement storage in matching
`<repository>_memory.go`, `<repository>_file.go`, and
`<repository>_postgres.go` files. Update the File `Snapshot` for every new
snapshot-backed record. Backend construction and generic durability primitives
stay in the small root backend files.

Classify each operation P0, P1, or P2 before choosing verification. Every change
needs three-backend parity and explicit context/error behavior. Add transaction,
idempotency, unknown-outcome reconciliation, deterministic failure injection,
real PostgreSQL, and race evidence only when the operation's risk or aggregate
invariant requires it. The exact policy, lifecycle, and test commands are in
[Store](store.md).

## Models And Prompts

- Gateway selects model lanes; prompts do not self-route.
- Semantic routing has no weights or thresholds; its calibration artifact carries
  only the revision and call timeouts. Change routing prompts or variants only
  with labeled routing-corpus evidence.
- Prompt changes need malformed-output, repair, injection, multilingual, and
  ambiguity coverage appropriate to their contract.
- Do not claim model quality from a smoke call. Record repeatable measurements
  in [Model baseline](../benchmarks/model_baseline.md).
- Loading/capacity changes follow [Model loading](model-loading.md).

## Configuration And Data Hygiene

- Add every setting to the typed config, defaults, environment override if
  needed, example env, public redacted projection, and tests.
- Never expose credentials, native recipient IDs, raw audio, sensitive file
  contents, or unredacted provider payloads in public config/logs/traces.
- Keep all subprocess and outbound calls bounded by timeout, size, concurrency,
  and owned cleanup.
- Preserve file and PostgreSQL Store parity for durable records.
- Use governed workspace/artifact refs instead of arbitrary host paths.

## Documentation Maintenance

Write current-state documentation, not a new permanent plan for every feature.
During implementation a design record may exist, but when work completes:

1. merge durable architecture decisions into `architecture.md` or the owning
   component guide;
2. merge commands into `deployment.md` and contributor steps here;
3. update the capability matrix and changelog where appropriate;
4. delete the completed plan and its Chinese mirror;
5. repair all inbound links and run the docs check.

This keeps the active docs small enough to be authoritative.
