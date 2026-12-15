# Managed browser components

[简体中文](../zh-cn/docs/browser-components.md)

> Architecture decision (2026-09-21): the sole target is Electron's bundled
> Chromium with native browser views and an adapter for the existing Controller /
> Playwright control chain. See the accepted
> [desktop browser design](designs/desktop-client-embedded-browser-design.md).
> This page describes the deployed standalone-browser baseline before cutover;
> it is not an alternative target architecture or a claim that Electron is deployed.

The product browser loads two pinned extensions: the Browser Bridge, which the Controller drives, and the Automation Script extension, a SparkClaw fork of Violentmonkey with a managed MCP mode, which runs every SparkClaw userscript. Tampermonkey is retired (2026-12-15): no deployment downloads, provisions or loads it, and no Chromium policy is written for it. Every Local/Remote installation uses the same pins and shared setup; no user installs these assets or adds extension paths by hand. Account logins remain in each owner's dedicated Chromium profile.

## Userscripts

| Script | Source | Pinned copy in SparkClaw | Caller |
| --- | --- | --- | --- |
| QQ Mail, Gmail, Outlook Readers and handlers | `tools/mail-userscripts` (generated) | `tools/mail-userscripts/dist` | Gateway over MCP |
| AI conversation exporter (RevivalStack fork) | `userscripts/ai-chat-export` in the automation-script repository | `tools/automation-userscripts` | Controller task pages through a hidden DOM bridge |
| X 推荐 feed | `userscripts/x-for-you` in the automation-script repository | `services/gateway/internal/xfeed` | Gateway over MCP |

`scripts/install-automation-userscripts.mjs` writes the six mail scripts and the scripts listed in `tools/automation-userscripts/manifest.json` into the extension through its MCP server, refuses a pinned copy whose SHA-256 differs from that manifest, and reads every installed byte back. With `--check` it only verifies. It reloads granted mail tabs after a mail script changes; the AI exporter needs no reload because each export opens its own task page. The X script is installed by Gateway itself by version.

The AI exporter is the SparkClaw RevivalStack fork described in [timeline batch export](ai-conversation-batch-export.md). It adds no export buttons, outlines or batch controls to provider pages; it exposes only the hidden fixed-command bridge. Automation Script injects it by its `@match` rules; the managed origins in `sparkclaw-managed.json` only decide which tabs may use MCP, so AI provider origins are not added there. The desktop client embeds the same pinned copy (`npm run build:desktop-managed-scripts` reads the same manifest).

To change the exporter, edit it in the automation-script repository, run its build and tests there, then copy `ai-chat-export.user.js` and `timeline-core.mjs` into `tools/automation-userscripts` and record the new SHA-256 values and source commit in its `manifest.json`. `node --test tools/automation-userscripts/test/manifest.test.mjs` checks the copy.

## Automation Script installation

Mail no longer runs through App-CLI. The QQ Mail, Gmail and Outlook Network Readers and their operation handlers are generated in `tools/mail-userscripts` and installed into the Automation Script extension, a SparkClaw fork of Violentmonkey with a managed MCP mode. Gateway calls the handlers over the extension's MCP server; see the [handler contract](mail-userscripts-contract.md) and the [migration record](app-cli-retirement-automation-script-migration.md).

`configs/browser-components.json` pins the fork's extension and MCP server artifacts (`automationScript`, built by `scripts/build-automation-script-artifacts.sh`, verified by SHA-256). `scripts/mail_mcp.py` installs the extension root-owned at `/opt/sparkclaw/automation-script` (path-derived ID `nkbkcnihlnceikdcjefecgbkcaojjped`) with a `sparkclaw-managed.json` that names the local MCP server, its token and the mail origins. The extension then connects without approval, grants mail documents before their MCP channel is created and keeps one tab per mail provider: a one-minute alarm and tab removal or replacement regrant mail tabs and reopen a missing one, and a mail tab whose loaded document never reached the extension's injector (seen on a restored QQ Mail tab, which reloads did not recover) is replaced by a new tab, at most once per origin in ten minutes. Each mail tab is kept as the active tab of a maximized window of its own (in a default-sized window Outlook collapses the folder pane that carries the mailbox address), because a background tab is a hidden document without animation frames (QQ Mail then reverted a reply subject), and the launcher disables background timer throttling and renderer backgrounding. Chrome keeps the registered service worker script of an unpacked extension even across version changes, so the artifact script renames `sw.js` to `sw-<commit>.js` and `install-system` refuses changed worker code under the installed name. The same script installs the MCP server at `/opt/sparkclaw/automation-script-mcp`, the user units `sparkclaw-mail-mcp.service` and `sparkclaw-mail-bridge.service` (the bridge forwards between a containerized Gateway and the host loopback), and enables user scripts for the extension in the profile. Afterwards `scripts/install-automation-userscripts.mjs` installs the userscripts as above.

## Operations

Both `npm run deploy:local` and `npm run deploy:remote` call the shared browser setup, which installs the pinned browser and Bridge. On an existing Remote deployment:

```bash
SPARKCLAW_BROWSER_ENV_FILE="$PWD/.env.remote" bash scripts/setup-browser.sh
node scripts/install-automation-userscripts.mjs --check
```

A host that ran the retired Tampermonkey component still has `/opt/sparkclaw/tampermonkey`, `/opt/sparkclaw/browser-components` and the policy file `sparkclaw-userscripts.json` under `/etc/chromium/policies/managed/` (arm64) or `/etc/opt/chrome_for_testing/policies/managed/` (x64). The launcher no longer loads that extension; remove these paths, and with the browser stopped the extension's entry in the profile's `Default/Preferences` and its `Local Extension Settings/dlgaaenljmglaedeiniphopajnkeakkf` directory.
