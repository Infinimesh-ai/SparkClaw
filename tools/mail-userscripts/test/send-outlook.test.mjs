import test from 'node:test';
import assert from 'node:assert/strict';
import {OPERATION, appCliDigest, call, gmStore, input} from './send-helpers.mjs';
import {setHost} from '../src/handlers/common.mjs';

// A fake OWA webpack runtime whose functions carry the source literals the
// send module recognizes (mail-collection outlook-compose 0.2.x contract).
const page = {owner: 'Me@Outlook.com', reply: null, items: [], fail: false};
const fn = (literals, body) => new Function('...args', `/* ${literals} */ return (${body})(...args);`);
globalThis.__owa = page;
const exportsOf = {
  1: {mailbox: fn('Global settings account lacks MailboxInfo', '() => ({type: "UserMailbox"})'),
    config: fn('AccountScopeUserSettingsMissing', '() => ({SessionSettings: {UserEmailAddress: globalThis.__owa.owner}})'),
    from: fn('SendAddressDefault DefaultFromAddress MailboxType:"Mailbox" RoutingType:"SMTP"', '() => ({RoutingType: "SMTP", MailboxType: "Mailbox", EmailAddress: "me@outlook.com", Name: "Me"})')},
  2: {},
  3: {service: fn('SendAndSaveCopy "PostItem:#Exchange" ReturnOnlyInternetMessageId', 'async item => { const p = globalThis.__owa; p.markerAtDispatch = p.marker(); p.items.push(item); if (p.fail) throw new Error("network"); return p.reply; }')},
};
const require = id => exportsOf[id];
require.m = {
  1: fn('Global settings account lacks MailboxInfo AccountScopeUserSettingsMissing SendAddressDefault DefaultFromAddress MailboxType:"Mailbox" RoutingType:"SMTP"', '() => 0'),
  2: fn('compose group', `() => 'a=()=>n.e(7),{name:"MailComposeActions"'`),
  3: fn('SendAndSaveCopy "PostItem:#Exchange" ReturnOnlyInternetMessageId', '() => 0'),
};
require.e = async () => {};
function install(store = gmStore(), runtimeName = 'rspackChunkOwa') {
  page.items = [];
  page.marker = () => store.GM_getValue('send:' + OPERATION, null);
  page.markerAtDispatch = null;
  const chunks = [];
  chunks.push = entry => entry[2](require);
  setHost({window: {[runtimeName]: chunks, SparkClawMailReader: {provider: 'outlook', version: '0.2.0', checkAccount: () => true}}, ...store},
    {provider: 'outlook', script_revision: 'mail-userscripts.9'});
  return store;
}
const params = () => input({provider: 'outlook', account_address: 'me@outlook.com'}, {cc: ['c@example.com']});
const DIGEST = appCliDigest(['Friend@Example.COM'], ['c@example.com']);
const success = {ResponseMessages: {Items: [{ResponseClass: 'Success', Items: [{InternetMessageId: '<a@b>'}]}]}};

test('Outlook CreateItem success is sent, with a {Mailbox} From and the marker before the call', async () => {
  page.reply = success; page.fail = false; page.owner = 'Me@Outlook.com';
  const store = install();
  const result = await call(params());
  assert.deepEqual(result, {schema_version: 1, provider: 'outlook', recipient_digest: DIGEST, status: 'sent'});
  assert.equal(page.items.length, 1);
  assert.equal(page.markerAtDispatch.state, 'submitting');
  const item = page.items[0];
  assert.deepEqual(item.From, {Mailbox: {Name: 'Me', EmailAddress: 'me@outlook.com', RoutingType: 'SMTP', MailboxType: 'OneOff'}});
  assert.deepEqual(item.ToRecipients.map(r => r.EmailAddress), ['Friend@Example.COM']);
  assert.deepEqual(item.CcRecipients.map(r => r.EmailAddress), ['c@example.com']);
  assert.deepEqual(item.Body, {__type: 'BodyContentType:#Exchange', BodyType: 'Text', Value: 'Line one\nLine two'});
  assert.equal(store.GM_getValue('send:' + OPERATION).state, 'sent');
});

test('Rspack-only OWA sends once and replay uses the saved receipt', async () => {
  page.reply = success; page.fail = false; page.owner = 'Me@Outlook.com';
  const store = install(gmStore(), 'rspackChunkOwa');
  assert.equal((await call(params())).status, 'sent');
  assert.equal((await call(params())).status, 'sent');
  assert.equal(page.items.length, 1);
  assert.equal(store.GM_getValue('send:' + OPERATION).state, 'sent');
});

test('Outlook uses its native SMTP From when the mailbox identity is an internal address', async () => {
  page.reply = success; page.fail = false; page.owner = 'outlook_internal@outlook.com';
  install();
  try {
    const request = params(); request.account_address = page.owner;
    assert.equal((await call(request)).status, 'sent');
    assert.deepEqual(page.items[0].From, {Mailbox: {Name: 'Me', EmailAddress: 'me@outlook.com', RoutingType: 'SMTP', MailboxType: 'OneOff'}});
  } finally { page.owner = 'Me@Outlook.com'; }
});

test('an Outlook refusal or a lost call after the marker is unknown', async () => {
  for (const [reply, fail, reason] of [[{ResponseMessages: {Items: [{ResponseClass: 'Error', ResponseCode: 'ErrorQuota'}]}}, false, 'provider_rejected'], [success, true, 'request_failed'], [{}, false, 'response_format']]) {
    page.reply = reply; page.fail = fail; page.owner = 'Me@Outlook.com';
    const store = install();
    assert.deepEqual(await call(params()), {schema_version: 1, provider: 'outlook', recipient_digest: DIGEST, status: 'unknown', reason});
    assert.equal(store.GM_getValue('send:' + OPERATION).state, 'submitting');
  }
});

test('an Outlook mailbox identity mismatch is an error before any call', async () => {
  page.reply = success; page.fail = false; page.owner = 'other@outlook.com';
  const store = install();
  assert.deepEqual(await call(params()), {schema_version: 1, status: 'error', provider: 'outlook', code: 'email_account_identity_mismatch'});
  assert.equal(page.items.length, 0);
  assert.equal(store.GM_getValue('send:' + OPERATION, null), null);
  page.owner = 'Me@Outlook.com';
});
