import test from 'node:test';
import assert from 'node:assert/strict';
import {OPERATION, appCliDigest, call, fakeReader, gmStore, input, install} from './send-helpers.mjs';

const DIGEST = appCliDigest(['Friend@Example.COM'], []);
const reconcile = (overrides = {}, message = {}) => input({mode: 'reconcile', ...overrides}, message);
const statuses = new Set(['sent', 'unknown']);

test('reconcile without a marker is unknown and never touches the page', async () => {
  const {reader, calls} = fakeReader('qq_mail');
  install({reader});
  const result = await call(reconcile());
  assert.deepEqual(result, {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'unknown', reason: 'not_marked'});
  assert.equal(calls.length, 0);
});

test('reconcile of a submitted QQ send looks up Sent once, read-only', async () => {
  const at = Date.now() - 5000;
  for (const [lookup, expected] of [
    [() => ({provider: 'qq_mail', outcome: 'sent', provider_message_id: 'ZC9', proof: {source: 'qq_sent_list_v1', provider_message_id: 'ZC9', folder: 'sent', fresh: true}}), 'sent'],
    [() => ({provider: 'qq_mail', outcome: 'unknown', reason: 'not_found'}), 'unknown'],
    [() => ({provider: 'qq_mail', outcome: 'unknown', reason: 'ambiguous'}), 'unknown'],
    [() => { throw Object.assign(new Error('x'), {code: 'email_account_identity_mismatch'}); }, 'unknown'],
  ]) {
    const store = gmStore({['send:' + OPERATION]: {state: 'submitting', at}, 'send:index': {schema_version: 1, ids: {[OPERATION]: at}}});
    const {reader, calls} = fakeReader('qq_mail', {nativeSendLookup: lookup});
    install({reader, store});
    const result = await call(reconcile());
    assert.equal(result.status, expected);
    assert.ok(statuses.has(result.status));
    assert.deepEqual(calls.map(([method]) => method), ['nativeSendLookup']);
    assert.equal(calls[0][1].dispatched_at_ms, at);
    if (expected === 'sent') {
      assert.deepEqual(result, {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'sent', provider_message_id: 'ZC9'});
      assert.equal(store.GM_getValue('send:' + OPERATION).state, 'sent');
    }
  }
});

test('reconcile returns a stored receipt and never not_sent for a rejected marker', async () => {
  const receipt = {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'sent'};
  const {reader, calls} = fakeReader('qq_mail');
  install({reader, store: gmStore({['send:' + OPERATION]: {state: 'sent', at: 1, receipt}})});
  assert.deepEqual(await call(reconcile()), receipt);
  install({reader, store: gmStore({['send:' + OPERATION]: {state: 'rejected', at: 1}})});
  assert.equal((await call(reconcile())).status, 'unknown');
  assert.equal(calls.length, 0);
});

test('reconcile with several recipients cannot use the QQ lookup and stays unknown', async () => {
  const {reader, calls} = fakeReader('qq_mail');
  install({reader, store: gmStore({['send:' + OPERATION]: {state: 'submitting', at: 1}})});
  const result = await call(reconcile({}, {cc: ['c@d.io']}));
  assert.equal(result.status, 'unknown');
  assert.equal(result.recipient_digest, appCliDigest(['Friend@Example.COM'], ['c@d.io']));
  assert.equal(calls.length, 0);
});

test('Gmail and Outlook reconcile return only stored receipts, else unknown', async () => {
  for (const provider of ['gmail', 'outlook']) {
    const {reader, calls} = fakeReader(provider);
    install({provider, reader, store: gmStore({['send:' + OPERATION]: {state: 'submitting', at: 1}})});
    const result = await call(reconcile({provider}));
    assert.equal(result.status, 'unknown');
    assert.equal(result.provider, provider);
    assert.equal(calls.length, 0);
  }
});
