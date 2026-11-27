import test from 'node:test';
import assert from 'node:assert/strict';
import {OPERATION, appCliDigest, call, fakeReader, gmStore, input, install} from './send-helpers.mjs';
import {MARKER_TTL_MS, pruneSendMarkers, readMarker} from '../src/handlers/send/marker.mjs';
import {pruneSendMarkers as entryPrune} from '../src/handlers/send/index.mjs';

const DIGEST = appCliDigest(['Friend@Example.COM'], []);
const sentReceipt = {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'sent', provider_message_id: 'ZC5'};

// Any page call fails the test: a marked id must not touch the page.
function untouchable(provider = 'qq_mail') {
  const {reader, calls} = fakeReader(provider);
  const document = new Proxy({}, {get() { throw new Error('page touched'); }});
  return {reader, calls, window: {document}};
}

test('a second call returns the stored receipt without page calls', async () => {
  const ticket = {provider: 'qq_mail', account_address: 'owner@qq.com', ready: true, token: '1:a', template_version: 'qq_sendmail_v1'};
  const store = gmStore();
  const first = fakeReader('qq_mail', {nativeSendPreflight: () => ticket,
    nativeSendDispatch: () => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'sent', mailid: 'ZC5', messageid: 'm'})});
  install({reader: first.reader, store});
  const sent = await call(input());
  assert.equal(sent.status, 'sent');
  const page = untouchable();
  install({reader: page.reader, store, window: page.window});
  assert.deepEqual(await call(input()), sent);
  assert.equal(page.calls.length, 0);
});

test('a submitting, rejected or malformed marker replays as unknown without page calls', async () => {
  for (const marker of [{state: 'submitting', at: Date.now()}, {state: 'rejected', at: Date.now()}, {state: 'weird'}, 'x']) {
    const page = untouchable();
    install({reader: page.reader, store: gmStore({['send:' + OPERATION]: marker}), window: page.window});
    const result = await call(input());
    assert.equal(result.status, 'unknown');
    assert.equal(result.recipient_digest, DIGEST);
    assert.equal(page.calls.length, 0);
  }
});

test('a stored receipt for other recipients is not replayed as sent', async () => {
  const page = untouchable();
  install({reader: page.reader, store: gmStore({['send:' + OPERATION]: {state: 'sent', at: Date.now(), receipt: {...sentReceipt, recipient_digest: 'sha256:' + '0'.repeat(64)}}}), window: page.window});
  assert.equal((await call(input())).status, 'unknown');
  assert.equal(page.calls.length, 0);
});

test('markers older than 30 days are pruned through the index', async () => {
  const now = Date.now();
  const store = gmStore({
    'send:old': {state: 'submitting', at: now - MARKER_TTL_MS - 1},
    'send:new': {state: 'sent', at: now - 1000, receipt: sentReceipt},
    'send:index': {schema_version: 1, ids: {old: now - MARKER_TTL_MS - 1, new: now - 1000}},
  });
  install({store});
  assert.equal(await pruneSendMarkers(now), true);
  assert.equal(store.GM_getValue('send:old'), null);
  assert.equal(await readMarker('old'), null);
  assert.equal((await readMarker('new')).state, 'sent');
  assert.deepEqual(store.GM_getValue('send:index').ids, {new: now - 1000});
  assert.equal(await pruneSendMarkers(now), false);
  // The entry point's prune never throws, even without GM storage.
  install({store: {}});
  assert.equal(await entryPrune(), false);
});
