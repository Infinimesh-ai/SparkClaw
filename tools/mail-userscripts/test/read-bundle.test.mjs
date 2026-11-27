// Runs the generated handler scripts (run `node build.mjs` first): the bundled
// receive-side handlers register and reach the Reader through unsafeWindow.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import {ACCOUNT, OWNER_SCOPE, fakeReader} from './read-fixtures.mjs';

async function load(file, unsafeWindow) {
  const source = await fs.readFile(new URL(`../dist/${file}`, import.meta.url), 'utf8');
  let definitions;
  const GM = {mcp: {register: async value => { definitions = value; }}};
  new Function('GM', 'GM_getValue', 'GM_setValue', 'GM_xmlhttpRequest', 'unsafeWindow', source)(GM, () => undefined, () => {}, () => {}, unsafeWindow);
  for (let i = 0; i < 50 && !definitions; i++) await new Promise(resolve => setTimeout(resolve, 10));
  return definitions;
}

test('the generated handlers register every operation and run discover', async () => {
  for (const [file, provider] of [['qq-mail-handlers.user.js', 'qq_mail'], ['gmail-mail-handlers.user.js', 'gmail'], ['outlook-mail-handlers.user.js', 'outlook']]) {
    const reader = fakeReader(provider, {pages: [{rows: []}]});
    const definitions = await load(file, {SparkClawMailReader: reader});
    assert.deepEqual(Object.keys(definitions).sort(), ['capture', 'collect_page', 'discover', 'enumerate_thread', 'mark_read', 'observe', 'probe', 'read', 'send']);
    const envelope = await definitions.discover.handle({params: {schema_version: 1, operation: 'discover', invocation_id: 'inv', provider, account: 'default', owner_scope: OWNER_SCOPE, operation_id: 'op'}});
    assert.equal(envelope.provider, provider);
    assert.equal(envelope.operation, 'discover');
    assert.equal(envelope.result.status, 'partial');
    assert.equal(envelope.result.account_address, ACCOUNT.toLowerCase());
  }
});
