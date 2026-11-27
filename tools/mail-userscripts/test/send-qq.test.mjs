import test from 'node:test';
import assert from 'node:assert/strict';
import {OPERATION, appCliDigest, call, fakeReader, gmStore, input, install} from './send-helpers.mjs';
import {QQ_REJECTIONS} from '../src/handlers/send/qq.mjs';

const DIGEST = appCliDigest(['Friend@Example.COM'], []);
const ticket = {provider: 'qq_mail', account_address: 'owner@qq.com', ready: true, token: '1:abc', template_version: 'qq_sendmail_v1'};

function qq(dispatch, lookup) {
  const store = gmStore();
  const seen = {};
  const {reader, calls} = fakeReader('qq_mail', {
    nativeSendPreflight: () => ticket,
    nativeSendDispatch: request => { seen.markerAtDispatch = store.GM_getValue('send:' + OPERATION, null); seen.request = request; return dispatch(request); },
    ...(lookup ? {nativeSendLookup: lookup} : {}),
  });
  install({reader, store});
  return {store, calls, seen};
}

test('native send: a QQ receipt is sent, after the submitting marker', async () => {
  const {store, calls, seen} = qq(() => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'sent', mailid: 'ZC0001', messageid: 'm1'}));
  const result = await call(input());
  assert.deepEqual(result, {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'sent'});
  assert.equal(seen.markerAtDispatch.state, 'submitting');
  assert.ok(Number.isSafeInteger(seen.markerAtDispatch.at));
  assert.deepEqual(seen.request, {account_address: 'Owner@qq.com', to: ['Friend@Example.COM'], cc: [], subject: 'Hello', text: 'Line one\nLine two', token: '1:abc'});
  assert.deepEqual(calls.map(([method]) => method), ['nativeSendPreflight', 'nativeSendDispatch']);
  const marker = store.GM_getValue('send:' + OPERATION);
  assert.equal(marker.state, 'sent');
  assert.deepEqual(marker.receipt, result);
  assert.deepEqual(Object.keys(store.GM_getValue('send:index').ids), [OPERATION]);
});

test('native send: every listed rejection code is not_sent with its category', async () => {
  const reasons = {login: 'PROVIDER_LOGIN_REJECTED', parameter: 'PROVIDER_PARAMETER_REJECTED', temporary: 'PROVIDER_TEMPORARILY_REJECTED'};
  for (const [category, codes] of Object.entries(QQ_REJECTIONS)) {
    for (const code of codes) {
      const {calls, store} = qq(() => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'provider_code', provider_code: code}));
      const result = await call(input());
      assert.deepEqual(result, {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'not_sent', rejection: {reason: reasons[category], provider_code: code}});
      assert.ok(!calls.some(([method]) => method === 'nativeSendLookup'));
      assert.equal(store.GM_getValue('send:' + OPERATION).state, 'rejected');
    }
  }
});

test('native send: the rejection list equals Gateway emailProviderRejections', () => {
  assert.deepEqual(Object.values(QQ_REJECTIONS).flat().sort((a, b) => a - b),
    [-21519, -21501, -21132, -21101, -21021, -20071, -20062, -20011, -20003, -20002, -5151, -5012]);
});

test('native send: an unlisted code, a lost response or a thrown dispatch is unknown after one lookup', async () => {
  for (const dispatch of [
    () => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'provider_code', provider_code: -1}),
    () => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'unknown', reason: 'timeout'}),
    () => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'sent', mailid: 'ZC1'}),
    () => { throw Object.assign(new Error('x'), {code: 'boom'}); },
  ]) {
    const lookups = [];
    const {store} = qq(dispatch, request => { lookups.push(request); return {provider: 'qq_mail', outcome: 'unknown', reason: 'not_found'}; });
    const result = await call(input());
    assert.equal(result.status, 'unknown');
    assert.equal(result.recipient_digest, DIGEST);
    assert.equal(lookups.length, 1);
    assert.equal(lookups[0].dispatched_at_ms, store.GM_getValue('send:' + OPERATION).at);
    assert.equal(store.GM_getValue('send:' + OPERATION).state, 'submitting');
  }
});

test('native send: a pending dispatch found in Sent by the lookup is sent with its id', async () => {
  qq(() => ({provider: 'qq_mail', template_version: 'qq_sendmail_v1', outcome: 'unknown', reason: 'timeout', messageid: 'm9'}),
    request => ({provider: 'qq_mail', outcome: 'sent', provider_message_id: 'ZC77',
      proof: {source: 'qq_sent_list_v1', provider_message_id: 'ZC77', response_message_id: request.messageid, folder: 'sent', fresh: true}}));
  assert.deepEqual(await call(input()), {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'sent', provider_message_id: 'ZC77'});
});

test('native send: a lookup proof without freshness does not count', async () => {
  qq(() => ({outcome: 'unknown'}), () => ({provider: 'qq_mail', outcome: 'sent', provider_message_id: 'ZC77',
    proof: {source: 'qq_sent_list_v1', provider_message_id: 'ZC77', folder: 'sent', fresh: false}}));
  assert.equal((await call(input())).status, 'unknown');
});

test('native preflight failures are error results and leave no marker', async () => {
  for (const [preflight, code] of [
    [() => { throw Object.assign(new Error('x'), {code: 'email_login_required'}); }, 'email_login_required'],
    [() => { throw Object.assign(new Error('x'), {code: 'email_account_identity_mismatch'}); }, 'email_account_identity_mismatch'],
    [() => ({provider: 'qq_mail', ready: false, reason: 'page_unavailable'}), 'email_provider_unavailable'],
    [() => ({...ticket, template_version: 'qq_sendmail_v2'}), 'email_provider_unavailable'],
  ]) {
    const store = gmStore();
    const {reader, calls} = fakeReader('qq_mail', {nativeSendPreflight: preflight});
    install({reader, store});
    assert.deepEqual(await call(input()), {schema_version: 1, status: 'error', provider: 'qq_mail', code});
    assert.equal(store.GM_getValue('send:' + OPERATION, null), null);
    assert.ok(!calls.some(([method]) => method === 'nativeSendDispatch'));
  }
});

test('a failing marker write never dispatches', async () => {
  const store = gmStore();
  store.GM_setValue = () => { throw new Error('quota'); };
  const {reader, calls} = fakeReader('qq_mail', {nativeSendPreflight: () => ticket});
  install({reader, store});
  const result = await call(input());
  assert.equal(result.status, 'error');
  assert.equal(result.code, 'email_send_journal_unavailable');
  assert.ok(!calls.some(([method]) => method === 'nativeSendDispatch'));
});

test('missing GM storage is a pre-dispatch not_sent', async () => {
  const {reader, calls} = fakeReader('qq_mail', {nativeSendPreflight: () => ticket});
  install({reader, store: {}});
  assert.deepEqual(await call(input()), {schema_version: 1, provider: 'qq_mail', recipient_digest: DIGEST, status: 'not_sent', pre_dispatch: {reason: 'BROWSER_EXTENSION_UNAVAILABLE'}});
  assert.equal(calls.length, 0);
});
