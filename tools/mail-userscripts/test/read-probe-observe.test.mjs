import test from 'node:test';
import assert from 'node:assert/strict';

import {register} from '../src/handlers/common.mjs';
import {readHandlers} from '../src/handlers/read.mjs';
import {validAccountHint, qqAccountHint, gmailAccountHint, outlookAccountHint} from '../src/handlers/probe.mjs';
import {observation, resetForwarder, OVERFLOW_REASON} from '../src/handlers/observe.mjs';
import {ACCOUNT, fakeReader, install, element} from './read-fixtures.mjs';

async function call(operation, params) {
  const definitions = await register(readHandlers());
  return (await definitions[operation].handle({params})).result;
}
const probeInput = provider => ({schema_version: 1, operation: 'probe', invocation_id: 'inv_probe', provider, account: 'default', operation_id: 'op_probe'});

test('account hints are masked as App-CLI masked them and satisfy Gateway', () => {
  assert.equal(qqAccountHint(' 12345@QQ.com '), '12***@qq.com');
  assert.equal(qqAccountHint('a@qq.com'), 'a***@qq.com');
  assert.throws(() => qqAccountHint('user@localhost'), {code: 'page_contract_changed'});
  assert.throws(() => qqAccountHint('not an address'), {code: 'page_contract_changed'});
  assert.equal(gmailAccountHint('Google Account: Jane Doe  (Jane.Doe@Gmail.COM)'), 'Ja***@gmail.com');
  assert.equal(gmailAccountHint('Compte Google : x (j@gmail.com)'), undefined);
  assert.equal(gmailAccountHint('Google Account: (.j@gmail.com)'), undefined);
  assert.equal(outlookAccountHint({source: 'account_control', label: 'Account manager for Jane ＪＡ@Outlook.com'}), 'JA***@outlook.com');
  assert.equal(outlookAccountHint({source: 'account_control', label: 'a@x.com b@y.com'}), null);
  assert.equal(outlookAccountHint(null), null);
  for (const value of ['ab***@x.com', 'a***@x.co']) assert.equal(validAccountHint(value), true, value);
  for (const value of ['***@x.com', 'abc***@x.com', 'ab***@X.com', 'ab***@xcom', 'ab***@x.com***@y.com', ' a***@x.com', `ab***@${'x'.repeat(60)}.com`]) assert.equal(validAccountHint(value), false, value);
});

test('probe reads login evidence in the page', async () => {
  const marker = '.frame-header .xmail-cmp-profile-btn .profile-user-info .user-email';
  install('qq_mail', {elements: [element({selectors: [marker], text: 'Owner@QQ.com'})]});
  assert.deepEqual(await call('probe', probeInput('qq_mail')), {schema_version: 1, status: 'ready', provider: 'qq_mail', account_hint: 'Ow***@qq.com'});
  install('qq_mail', {elements: [element({selectors: [marker], text: 'Owner@QQ.com'}), element({selectors: ['.login-page']})]});
  assert.equal((await call('probe', probeInput('qq_mail'))).code, 'email_login_required');
  install('qq_mail', {href: 'https://evil.example/home/index'});
  assert.equal((await call('probe', probeInput('qq_mail'))).code, 'email_provider_origin_invalid');
  install('qq_mail', {href: 'https://wx.mail.qq.com/list/1', elements: [element({selectors: [marker], text: 'Owner@QQ.com'})]});
  assert.equal((await call('probe', probeInput('qq_mail'))).code, 'page_contract_changed');

  install('gmail', {elements: [element({selectors: ['[role="button"][gh="cm"]']}), element({selectors: ['[aria-label^="Google Account:"]'], attributes: {'aria-label': 'Google Account: O (owner@gmail.com)'}})]});
  assert.deepEqual(await call('probe', probeInput('gmail')), {schema_version: 1, status: 'ready', provider: 'gmail', account_hint: 'ow***@gmail.com'});
  install('gmail', {href: 'https://accounts.google.com/signin'});
  assert.equal((await call('probe', probeInput('gmail'))).code, 'email_login_required');

  install('outlook', {elements: [element({selectors: ['button[aria-label="New mail"]']}), element({selectors: ['#OwaTitleBar button#O365_MainLink_MePhoto'], attributes: {'aria-label': 'Account manager for Owner owner@outlook.com'}})]});
  assert.deepEqual(await call('probe', probeInput('outlook')), {schema_version: 1, status: 'ready', provider: 'outlook', account_hint: 'ow***@outlook.com'});
  install('outlook', {href: 'https://outlook.live.com/owa/', elements: [element({selectors: ['button[aria-label="New mail"]']})]});
  assert.equal((await call('probe', probeInput('outlook'))).code, 'outlook_page_contract_changed');
  install('outlook', {href: 'https://example.com/mail/', elements: [element({selectors: ['button[aria-label="New mail"]']})]});
  assert.equal((await call('probe', probeInput('outlook'))).code, 'email_provider_origin_invalid');
});

// The Reader script's observer block (build.mjs) with a scriptable observer.
function fakeObserver(capacity = 256) {
  const queue = []; let dropped = 0; const listeners = new Set();
  const doc = 'doc-1'; let sequence = 0, active = false;
  const options = {provider: 'gmail', account: '', dormant: true};
  const push = value => {
    if (queue.length >= capacity) { queue.shift(); dropped++; }
    queue.push(JSON.parse(JSON.stringify(value)));
    for (const listener of listeners) listener();
  };
  const emit = (kind, details = {}) => { if (active) push({document: doc, sequence: ++sequence, kind, account_ok: options.account === ACCOUNT, ...details}); };
  return {
    emit, options,
    feed: Object.freeze({options, take() { return {events: queue.splice(0, queue.length), dropped}; }, listen(listener) { listeners.add(listener); return () => listeners.delete(listener); }}),
    observer: Object.freeze({activate() { if (active) return true; active = true; emit('document'); return true; }, suspend() { active = false; }}),
  };
}

const observeInput = (fields = {}) => ({schema_version: 1, operation: 'observe', invocation_id: 'inv_obs', provider: 'gmail', account: 'default', account_address: ACCOUNT, operation_id: 'op_obs', observer_id: 'obs_1', ...fields});
const tick = () => new Promise(resolve => setTimeout(resolve, 5));

test('observe activates the page observer once and forwards bounded observations', async () => {
  resetForwarder();
  const page = fakeObserver();
  const reader = fakeReader('gmail');
  const {reports} = install('gmail', {reader, window: {__sparkclawMailObserverFeed: page.feed, __sparkclawMailObserver: page.observer}});
  assert.deepEqual(await call('observe', observeInput()), {schema_version: 1, status: 'watching', provider: 'gmail', document: 'doc-1', sequence: 1});
  assert.equal(page.options.account, ACCOUNT);
  assert.ok(reader.calls.some(([name]) => name === 'resetRound'));
  assert.deepEqual(reports, [{observer_id: 'obs_1', document: 'doc-1', sequence: 1, kind: 'document', account_ok: true}]);
  page.emit('liveness');
  page.emit('channel_open', {channel: 'gmail'});
  page.emit('mailbox_changed', {reason: 'gmail_topic_invalidation', targets: [{provider_message_id: 'abc'}]});
  page.emit('mailbox_changed', {reason: 'qq_inbound_envelope', targets: [{provider_message_id: 'bad id'}]});
  page.emit('mailbox_changed', {reason: 'made_up'});
  page.emit('degraded', {reason: 'framing'});
  await tick();
  assert.deepEqual(reports.slice(1), [
    {observer_id: 'obs_1', document: 'doc-1', sequence: 2, kind: 'liveness', account_ok: true},
    {observer_id: 'obs_1', document: 'doc-1', sequence: 3, kind: 'channel_open', account_ok: true},
    {observer_id: 'obs_1', document: 'doc-1', sequence: 4, kind: 'mailbox_changed', account_ok: true, reason: 'gmail_topic_invalidation', targets: [{provider_message_id: 'abc'}]},
    {observer_id: 'obs_1', document: 'doc-1', sequence: 5, kind: 'mailbox_changed', account_ok: true, reason: 'qq_inbound_envelope'},
    {observer_id: 'obs_1', document: 'doc-1', sequence: 6, kind: 'degraded', account_ok: true, reason: 'unclassified_notification'},
    {observer_id: 'obs_1', document: 'doc-1', sequence: 7, kind: 'degraded', account_ok: true, reason: 'framing'},
  ]);
  // A second observe keeps the document and reports the current sequence.
  assert.deepEqual(await call('observe', observeInput({observer_id: 'obs_2'})), {schema_version: 1, status: 'watching', provider: 'gmail', document: 'doc-1', sequence: 7});
  assert.equal(reports.length, 7);
  page.emit('liveness');
  await tick();
  assert.equal(reports.at(-1).observer_id, 'obs_2');
  assert.equal((await call('observe', observeInput({account_address: 'someone@example.com'}))).code, 'email_account_identity_mismatch');
});

test('observe signals queue overflow before the surviving events', async () => {
  resetForwarder();
  const page = fakeObserver(2);
  const {reports} = install('gmail', {reader: fakeReader('gmail'), window: {__sparkclawMailObserverFeed: page.feed, __sparkclawMailObserver: page.observer}});
  await call('observe', observeInput());
  for (let index = 0; index < 5; index++) page.emit('liveness');
  await tick();
  assert.deepEqual(reports.slice(1).map(({sequence, kind, reason, dropped}) => ({sequence, kind, reason, dropped})), [
    {sequence: 4, kind: 'degraded', reason: OVERFLOW_REASON, dropped: 3},
    {sequence: 5, kind: 'liveness', reason: undefined, dropped: undefined},
    {sequence: 6, kind: 'liveness', reason: undefined, dropped: undefined},
  ]);
  assert.equal(observation('o', {document: 'd', sequence: 0, kind: 'document', account_ok: true}), null);
  assert.equal(observation('o', {document: 'd', sequence: 1, kind: 'document'}), null);
  install('gmail', {reader: fakeReader('gmail')});
  resetForwarder();
  assert.equal(await call('observe', observeInput()).then(value => value.code), 'email_network_capability_unavailable');
});
