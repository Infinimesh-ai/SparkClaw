// Runs the generated handler scripts (run `node build.mjs` first) with fake
// GM APIs: the bundled send handler registers and sends through the Reader.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import {OPERATION, appCliDigest, fakeReader, gmStore, input} from './send-helpers.mjs';
import {SCRIPT_REVISION} from '../src/providers.mjs';

async function load(file, {reader, store}) {
  const source = await fs.readFile(new URL(`../dist/${file}`, import.meta.url), 'utf8');
  let definitions;
  const GM = {mcp: {register: async value => { definitions = value; }}};
  new Function('GM', 'GM_getValue', 'GM_setValue', 'GM_xmlhttpRequest', 'unsafeWindow', source)(
    GM, store.GM_getValue, store.GM_setValue, () => {}, {SparkClawMailReader: reader});
  for (let i = 0; i < 50 && !definitions; i++) await new Promise(resolve => setTimeout(resolve, 10));
  return definitions;
}

test('the generated QQ handlers send natively and replay from the marker', async () => {
  const store = gmStore();
  const {reader, calls} = fakeReader('qq_mail', {
    nativeSendPreflight: () => ({provider: 'qq_mail', account_address: 'owner@qq.com', ready: true, token: '1:a', template_version: 'qq_sendmail_v1'}),
    nativeSendDispatch: () => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'sent', mailid: 'ZC1', messageid: 'm'}),
  });
  const definitions = await load('qq-mail-handlers.user.js', {reader, store});
  assert.ok(definitions?.send);
  const expected = {envelope: 1, script_revision: SCRIPT_REVISION, provider: 'qq_mail', operation: 'send',
    result: {schema_version: 1, provider: 'qq_mail', recipient_digest: appCliDigest(['Friend@Example.COM'], []), status: 'sent'}};
  assert.deepEqual(await definitions.send.handle({params: input()}), expected);
  assert.deepEqual(await definitions.send.handle({params: input()}), expected);
  assert.equal(calls.filter(([method]) => method === 'nativeSendDispatch').length, 1);
  assert.equal(store.GM_getValue('send:' + OPERATION).state, 'sent');
});

test('the generated Gmail and Outlook handlers register send', async () => {
  for (const [file, provider] of [['gmail-mail-handlers.user.js', 'gmail'], ['outlook-mail-handlers.user.js', 'outlook']]) {
    const definitions = await load(file, {reader: fakeReader(provider).reader, store: gmStore()});
    const envelope = await definitions.send.handle({params: input({provider, mode: 'reconcile'})});
    assert.equal(envelope.provider, provider);
    assert.equal(envelope.result.status, 'unknown');
  }
});
