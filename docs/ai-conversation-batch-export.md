# RevivalStack timeline batch export

> Language: English | [简体中文](../zh-cn/docs/ai-conversation-batch-export.md)

The SparkClaw fork (`3.1.0-sparkclaw.1`) adds batch orchestration for ChatGPT, Claude, Gemini, and Grok. The retired pionxzh ChatGPT Exporter is removed from the repository and managed-script manifest. Original RevivalStack MIT notices remain. Upstream automatic updates are disabled so they cannot overwrite the fork.

## Browser behavior

The script now lives in the automation-script repository (`userscripts/ai-chat-export`); SparkClaw keeps a pinned copy in `tools/automation-userscripts/ai-chat-export.user.js`, which the Automation Script extension runs (see [managed browser components](browser-components.md)). It no longer adds user-clickable controls to ChatGPT, Claude, Gemini, or Grok pages. The Markdown/JSON/settings buttons, conversation outline, account input, directory picker, and batch start/stop buttons are not rendered. Export is started through SparkClaw's authorized single-conversation workflow or batch callable/CLI below.

The script scans lazy-loaded and virtualized visible history, follows observed same-provider project/archive/history collection links, and deduplicates conversation IDs. It processes timestamped conversations oldest first. Exact update timestamps take precedence where the UI provides them; otherwise the reverse of the displayed newest-first list is used. Pinned/grouped lists can therefore affect order. Order across collections without timestamps is discovery order. Failed collections remain in the report and prevent a successful batch status. SparkClaw performs capture in its own hidden task page; existing owner tabs stay on their URLs.

Each JSON file retains the fork's original serialized conversation output. SHA-256 read-back verification precedes the account-scoped ledger update. A failed save/checkpoint is retried on the next run. Existing records are skipped only if their saved file still verifies; missing/corrupt files are recaptured. If history exposes no update timestamp, the conversation is revisited and title/message content hashes decide whether another file is needed. Changes only to export timestamps do not create duplicate files. Files use provider/conversation/content-hash names to prevent title collisions. Batch reports list exports, skips and failures.

Account labels identify **local checkpoints**, not verified platform identities. Use a different label after changing accounts or platform workspaces, and do not switch login during a run. No account password, token or cookie is copied.

## SparkClaw automation

A bounded entry point accepts an authorized Playwright BrowserContext and the current session's workspace:

```js
import { exportTimeline } from './scripts/ai-chat/batch-export.mjs';
const receipt = await exportTimeline({
  context, provider: 'claude', workspaceRoot: sessionWorkspace,
  accountScope: 'my-account-workspace', signal,
});
```

The callable creates/closes only its own task page. It uses the userscript's hidden `sparkclaw-ai-export-bridge` endpoint and saves original JSON, ledger and per-run manifest under `ai-chat-exports/<provider>-<account-hash>/`. Each file is atomically published and verified before checkpointing. A per-directory lock prevents concurrent exporters; a stale lock after a process crash must be removed only after verifying no exporter owns it. Other browser tabs and email files are untouched. Cancellation/timeout closes the owned page; already saved receipts survive.

For the running dedicated browser, use its configured native Bridge (the default transport):

```sh
node scripts/ai-chat/export-batch.mjs --provider chatgpt \
  --workspace /absolute/session/workspace --account my-account-workspace \
  --bridge
```

Run separately for each provider (or call the function sequentially). This command does not install/update the script, start a browser, change a browser profile, or restart services. It requires the browser-controller Playwright dependency. The hidden bridge accepts only `timeline.scan`, `conversation.capture`, and `conversation.export-json`; it is not clickable and does not expose arbitrary code execution.

The production Bridge entry uses the installed script without injection or a sample limit. Supply `PLAYWRIGHT_MCP_EXTENSION_TOKEN`, `PLAYWRIGHT_MCP_EXECUTABLE_PATH` and `PLAYWRIGHT_MCP_USER_DATA_DIR` through existing local runtime configuration. `SPARKCLAW_PLAYWRIGHT_CLI_ENTRY` can select the installed CLI. An explicitly supplied local `--cdp http://127.0.0.1:PORT` remains supported for other authorized contexts.

For candidate-only qualification, use `scripts/ai-chat/qualify-bridge.mjs --help`. This qualification entry temporarily loads the candidate into owned pages, samples at most two conversations per provider, and uses the existing background-rendering marker. Supply its browser-control credential through the configured environment, never a command argument. It does not update the installed userscript.

The existing `ai_chat.export` Gateway workflow remains the single-conversation native-download workflow and now triggers that download through the same non-visual bridge. This batch runner is an additional callable/CLI, **not yet routed from the Gateway's natural-language capability**. Integrating that workflow is separate from the userscript and must retain session workspace and task ownership.

## Coverage and qualification

**This implements visible-history batch export; it does not yet establish retrieval of every conversation in an account.** Scrolling to a stable end is not proof that archived, project-only or hidden conversations were included. Reports retain `complete:false`, `coverage:unknown` and `saved_visible_history`/`partial`, never a claim of account-wide completeness. Empty/blocked lists and scan limits fail explicitly. The UI selectors must be qualified against the current signed-in websites; a collapsed sidebar, changed DOM or login redirect can prevent enumeration. Conversation-body stability likewise does not prove full historical body coverage.

Offline tests cover four-provider URL isolation, virtualized enumeration, chronological ordering, failed-save/checkpoint recovery, unchanged/updated content, missing files and cancellation. Isolated Chromium fixtures exercise the full bundled userscript, filesystem runner, rerun and preservation of an unrelated existing tab. These fixtures remain synthetic. Additional [real dedicated-browser evaluation on 2026-09-10](reports/ai-conversation-live-eval-20260910.md) exported seven existing conversations across all four platforms and verified saved hashes and source role counts. Account-wide and long-history coverage remain unqualified. No shared-browser deployment was performed.

## Maintenance

Edit `userscripts/ai-chat-export/src/timeline-batch.js` in the automation-script repository, then run there:

```sh
node userscripts/ai-chat-export/build.mjs
node userscripts/ai-chat-export/build.mjs --check
node --test userscripts/ai-chat-export/test/timeline-batch.test.mjs
```

The build embeds the source into the self-contained userscript and generates `timeline-core.mjs`. Copy both files into SparkClaw's `tools/automation-userscripts`, record their SHA-256 and the source commit in its `manifest.json`, and run:

```sh
node --test tools/automation-userscripts/test/*.test.mjs
npm run build:desktop-managed-scripts
node scripts/install-automation-userscripts.mjs   # on the browser host
```

The browser integration test requires `SPARKCLAW_TEST_PLAYWRIGHT` (absolute Playwright module path) and `SPARKCLAW_TEST_CHROMIUM`. Retain the RevivalStack UUID `80700eb2-0fe8-46ea-902f-f4463134057d`: the desktop client keys its script storage by it.
