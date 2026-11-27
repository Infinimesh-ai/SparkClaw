# Managed browser components

[简体中文](../zh-cn/docs/browser-components.md)

> Architecture decision (2026-09-21): the sole target is Electron's bundled
> Chromium with native browser views and an adapter for the existing Controller /
> Playwright control chain. See the accepted
> [desktop browser design](desktop-client-embedded-browser-design.md).
> This page describes the deployed standalone-browser baseline before cutover;
> it is not an alternative target architecture or a claim that Electron is deployed.

Tampermonkey and the userscripts listed in `configs/browser-components.json` are maintained SparkClaw product components. AI conversation export uses the SparkClaw RevivalStack fork, including its [timeline batch export](ai-conversation-batch-export.md). The fork exposes only a hidden fixed-command automation bridge and does not add export buttons, outlines, or batch controls to provider pages. Every Local/Remote installation uses the same component manifest and shared setup; no user must manually install these assets or add extension paths. Account logins remain in each owner's dedicated Chromium profile.

## Release ownership

`configs/browser-components.json` pins Tampermonkey upstream/product versions, the official CRX checksum, exact userscript source bytes, and bundled dependencies. `tools/browser-userscripts/` retains source and license notices. The official proprietary extension is downloaded at installation, not copied into this repository. A changed official download fails checksum verification; refresh the reviewed pin instead of accepting unverified latest bytes. Verified downloads are cached under the owner's XDG cache.

The product extension has the stable path `/opt/sparkclaw/tampermonkey` and path-derived ID `dlgaaenljmglaedeiniphopajnkeakkf`. Updates retain this identity. The original owner's earlier unpacked extension and database are preserved for rollback; its private path is not used for other deployments. Deployment backs up profile preferences and the legacy manager database. The product database starts with native system imports; copying ordinary scripts into it would cause duplicate injection. Legacy manager data remains at its original identity.

## Native managed provisioning

The installer supplies a narrowly scoped Chromium third-party policy for this product extension ID under `/etc/chromium/policies/managed/sparkclaw-userscripts.json`. Its `jsonImport` references an embedded public script bundle with Tampermonkey's versioned structural digest. There is no provisioning HTTP service and no file-access grant. The import generation is a SHA-256 digest of the canonical public manifest, verified script/dependency bundle, import policy options, retired managed UUIDs and a versioned generation schema. Time, staging/cache locations and private profile state are excluded. Identical release inputs produce identical extension, policy and receipt bytes; restaging, reinstalling and ordinary restarts reuse the native consumed generation. Each script has a stable UUID in the product manifest. A narrowly matched provisioning patch uses that UUID instead of generating another copy, so a new release updates the same script and retains its storage. The product reconciliation path also allows reinstalling that same managed UUID at the same source version; upstream normally rejects this case. This exception is limited to the explicit managed provisioning path. Tampermonkey installs/replaces scripts as enabled system scripts and keeps unrelated profile data. Per-script automatic updates are disabled so all deployments use the product's exact release. Required JavaScript libraries are imported from pinned bundled bytes.

An explicit repair that needs native reimport must increment the Tampermonkey product version and patch revision, even when script source versions remain unchanged. Do not delete consumed-generation records or native script storage to force a retry. Reinstalling the same artifact can repair public files but deliberately does not re-run an already consumed native import; profile readiness still checks the actual imported script bytes and flags. A release with changed script, dependency, policy or component version inputs gets a different generation. The installer rejects a changed worker filename or content at the same product version before any public installation write. A deliberate paired rollback to a different product version remains supported.

Chromium 148 can defer managed-storage callbacks until policy initialization (observed around five seconds). Upstream Tampermonkey 5.5.0 gives up after one second. The product applies an exact-match compatibility patch extending the bounded wait to twenty seconds and waiting for the current deployment hash instead of accepting an empty object or an older cached policy. An unmatched patch aborts the build. The patched service worker uses a filename bound to the product version and deployment hash. When managed script bytes change, also increment the Tampermonkey product version and patch revision: an existing Chromium 148 profile can retain the old worker registration when only its filename changes at the same extension version. The r10 release forces the normal extension update for the App-CLI .13 Readers.  Its product version is distinct from upstream; full installed file hashes are recorded. This patch is source-controlled deployment logic, not a local launcher modification.

The retired ChatGPT Exporter is removed through Tampermonkey's native import queue only when its exact retired UUID is a system script. Ordinary user copies remain intact. The r8 compatibility patch also handles native first-install inspection occurring after managed import: only scripts matching the manifest UUID, system flag and UTF-8 source SHA-256 are recognized as product-provisioned. Unknown identities and changed source bytes retain native rejection. Upgrades reconcile previously blocked pinned scripts.

Only the dedicated profile's product extension is granted the existing userScripts capability. Profile writes happen with its browser stopped. Readiness reads a temporary private snapshot of the extension's LevelDB, never edits its database, and checks the consumed generation, exact script UUIDs, versions, enabled/system flags, zero native `evilness`, retired system-script absence, disabled independent updates, source/dependency hashes and permission. Snapshot races fail/retry within a bounded window. Installed execution is verified separately; the [acceptance report](ai-conversation-live-eval-20260910.md) distinguishes native installation and Bridge fixtures from live provider coverage.

## Operations

Both `npm run deploy:local` and `npm run deploy:remote` call shared browser setup. To reconcile only the browser components on an existing Remote deployment:

```bash
SPARKCLAW_BROWSER_ENV_FILE="$PWD/.env.remote" bash scripts/setup-browser.sh
npm run start:remote -- --check
```

A start/preflight validates the installed version; a deployment installs/reconciles it. Upgrade the manifest, reviewed compatibility patch and bundled sources together, then run component tests, a fresh-profile real install, a repeated install, and actual readiness. Never bypass a mismatched script receipt. The old per-user `browser-extensions.json` mechanism is not part of this product contract.

## Mail userscripts and Automation Script

Mail no longer runs through Tampermonkey or App-CLI. The QQ Mail, Gmail and Outlook Network Readers and their operation handlers are generated in `tools/mail-userscripts` and installed into the Automation Script extension, a SparkClaw fork of Violentmonkey with a managed MCP mode. Gateway calls the handlers over the extension's MCP server; see the [handler contract](mail-userscripts-contract.md) and the [migration record](app-cli-retirement-automation-script-migration.md).

`configs/browser-components.json` pins the fork's extension and MCP server artifacts (`automationScript`, built by `scripts/build-automation-script-artifacts.sh`, verified by SHA-256). `scripts/mail_mcp.py` installs the extension root-owned at `/opt/sparkclaw/automation-script` (path-derived ID `nkbkcnihlnceikdcjefecgbkcaojjped`) with a `sparkclaw-managed.json` that names the local MCP server, its token and the mail origins. The extension then connects without approval, grants mail documents before their MCP channel is created and keeps one tab per mail provider: a one-minute alarm and tab removal or replacement regrant mail tabs and reopen a missing one, and a mail tab whose loaded document never reached the extension's injector (seen on a restored QQ Mail tab, which reloads did not recover) is replaced by a new tab, at most once per origin in ten minutes. Chrome keeps the registered service worker script of an unpacked extension even across version changes, so the artifact script renames `sw.js` to `sw-<commit>.js` and `install-system` refuses changed worker code under the installed name. The same script installs the MCP server at `/opt/sparkclaw/automation-script-mcp`, the user units `sparkclaw-mail-mcp.service` and `sparkclaw-mail-bridge.service` (the bridge forwards between a containerized Gateway and the host loopback), and enables user scripts for the extension in the profile. `scripts/install-mail-userscripts.mjs` writes and verifies the six generated scripts through MCP.

Tampermonkey remains the manager for the AI conversation exporter only. Its pinned release is 5.5.1; the three App-CLI Reader UUIDs are retired from its managed set.
