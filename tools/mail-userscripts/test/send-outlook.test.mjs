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
function install(store = gmStore(), runtimeName = 'rspackChunkOwa', runtime = require) {
  page.items = [];
  page.marker = () => store.GM_getValue('send:' + OPERATION, null);
  page.markerAtDispatch = null;
  const chunks = [];
  chunks.push = entry => entry[2](runtime);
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

// The send service is absent until both chunks load on a cold page. On a
// warm page the native SMTP getter can still be split across two modules.
function splitRuntime({warm = false, linked = true, duplicate = false, malformed = false} = {}) {
  const address = {A: info => info.type === 'UserMailbox' ? 'alias@outlook.com' : ''};
  const getSender = () => {
    const a = address;
    return function from(info) {
      return {MailboxType:"Mailbox",RoutingType:"SMTP",EmailAddress:a.A(info),Name:info.SessionSettings?.UserDisplayName};
    };
  };
  const modules = {
    1: {mailbox: exportsOf[1].mailbox, config: exportsOf[1].config},
    2: {}, 3: exportsOf[3], 75: address, 81: {from: getSender()},
  };
  if (duplicate) modules[81].other = getSender();
  const rq = id => modules[id];
  const loader = malformed ? '()=>n.other(4)' : '()=>Promise.all([n.e(17),n.e(42)]).then(()=>n(513))';
  rq.m = {
    1: fn('Global settings account lacks MailboxInfo AccountScopeUserSettingsMissing', '() => 0'),
    2: fn('compose group', `() => '${loader},{name:"MailComposeActions"'`),
    75: fn('SessionSettings?.DefaultFromAddress UserOptions?.SendAddressDefault', '() => 0'),
    81: fn(`var a=n(${linked ? 75 : 1}); ${modules[81].from}`, '() => 0'),
  };
  const loaded = [];
  if (warm) rq.m[3] = require.m[3];
  rq.e = async id => {
    loaded.push(id);
    if (loaded.includes(17) && loaded.includes(42)) rq.m[3] = require.m[3];
  };
  page.reply = success; page.fail = false; page.owner = 'Me@Outlook.com';
  const store = install(gmStore(), 'rspackChunkOwa', rq);
  return {store, loaded};
}

test('cold OWA loads the outer chunk list before resolving the nested .then arrow', async () => {
  const {loaded} = splitRuntime();
  assert.equal((await call(params())).status, 'sent');
  assert.deepEqual(loaded, [17, 42]);
  assert.equal(page.items[0].From.Mailbox.EmailAddress, 'alias@outlook.com');
});

test('warm OWA uses the native SMTP wrapper linked to the address selector', async () => {
  splitRuntime({warm: true});
  assert.equal((await call(params())).status, 'sent');
  assert.equal(page.items[0].From.Mailbox.EmailAddress, 'alias@outlook.com');
});

for (const invalid of ['linked', 'duplicate', 'malformed']) {
  test('unqualified Outlook contract fails before the marker: ' + invalid, async () => {
    const {store} = splitRuntime({warm: true, [invalid]: invalid !== 'linked'});
    assert.equal((await call(params())).code, 'email_page_contract_changed');
    assert.equal(page.items.length, 0);
    assert.equal(store.GM_getValue('send:' + OPERATION, null), null);
  });
}
