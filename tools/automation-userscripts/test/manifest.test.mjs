import test from 'node:test';
import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import fs from 'node:fs/promises';

const read = file => fs.readFile(new URL('../' + file, import.meta.url), 'utf8');
const manifest = JSON.parse(await read('manifest.json'));
const sha256 = text => crypto.createHash('sha256').update(text).digest('hex');

test('pinned copies match the manifest', async () => {
  assert.match(manifest.source_commit, /^[0-9a-f]{40}$/);
  for (const entry of [...manifest.scripts, ...manifest.modules]) {
    assert.equal(sha256(await read(entry.file)), entry.sha256, entry.file);
  }
});

test('every script names itself, its version and only grants the extension provides', async () => {
  for (const entry of manifest.scripts) {
    const code = await read(entry.file);
    const meta = key => [...code.matchAll(new RegExp(`^// @${key}\\s+(.+)$`, 'gm'))].map(m => m[1].trim());
    assert.equal(meta('version')[0], entry.version);
    assert.ok(meta('name')[0] && meta('namespace')[0]);
    assert.deepEqual(meta('require'), []);
    for (const grant of meta('grant')) assert.ok(['GM_getValue', 'GM_setValue', 'GM_registerMenuCommand'].includes(grant), grant);
  }
});

test('the userscript embeds the timeline module source', async () => {
  const code = await read('ai-chat-export.user.js');
  const core = await read('timeline-core.mjs');
  const body = core.slice(core.indexOf('\n') + 1, core.lastIndexOf('\nexport {'));
  assert.ok(code.includes(body.trim().slice(0, 2000)));
});
