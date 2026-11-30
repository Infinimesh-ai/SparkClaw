import test from 'node:test';
import assert from 'node:assert/strict';
import {installOutlookFolderScope} from '../src/reader/outlook-native-folders.mjs';
import {outlookChunkArray} from '../src/reader/outlook-runtime.mjs';

function fixture(runtime = 'rspackChunkOwa') {
  const info = {type: 'UserMailbox', sourceId: 'account-1', userIdentity: 'me@outlook.com'};
  const config = {SessionSettings: {UserEmailAddress: info.userIdentity}, defaultFolderNameToIdMap: new Map([['msgfolderroot', 'root'], ['inbox', 'inbox']])};
  const folder = (id, parentFolderId, distinguishedFolderType, childFolderIds = []) => ({id, parentFolderId, distinguishedFolderType,
    childFolderIds, FolderClass: 'IPF.Note', displayName: id, mailboxInfo: {...info}});
  const root = folder('root', 'outside', 'msgfolderroot', ['inbox', 'archive', 'custom', 'sent', 'junk']);
  const folders = [root, folder('inbox', 'root', 'inbox'), folder('archive', 'root', 'archive'), folder('custom', 'root', null),
    folder('sent', 'root', 'sentitems', ['sent-child']), folder('junk', 'root', 'junkemail')];
  const tree = {rootFolder: root, loadingState: 2, hasMoreData: false};
  const store = {folderTable: new Map(folders.map(f => [f.id, f])), mailboxFolderTreeData: new Map([[info.sourceId, {folderTreeTable: new Map([['msgfolderroot', tree]])}]])};
  const mailbox = () => { /* Global settings account lacks MailboxInfo */ return info; };
  const configuration = () => { /* AccountScopeUserSettingsMissing */ return config; };
  const folderStore = () => store;
  const require = id => ({1: {mailbox}, 2: {configuration}, 3: {A: folderStore, K: folderStore}}[id]);
  require.m = {1: mailbox, 2: configuration, 3() { /* "folderStore" folderTable: mailboxFolderTreeData: */ }};
  const chunks = []; chunks.push = entry => entry[2](require);
  globalThis.window = {[runtime]: chunks};
  globalThis.location = {origin: 'https://outlook.live.com'};
  return {scope: installOutlookFolderScope(), info, config, store, tree, root};
}

test('OWA cache-only boot qualifies the native visible hierarchy on both runtimes', () => {
  for (const runtime of ['rspackChunkOwa', 'webpackChunkOwa']) {
    const {scope} = fixture(runtime);
    assert.deepEqual(scope(), {account: 'me@outlook.com', id: 'inbox', folders: [
      {id: 'inbox', name: 'inbox', inbox: true}, {id: 'archive', name: 'archive', inbox: false}, {id: 'custom', name: 'custom', inbox: false},
    ], qualified: true, source: 'native'});
  }
});

test('partial, foreign, malformed or changed native scope cannot advance intake', () => {
  const mutations = [
    f => { f.tree.hasMoreData = true; }, f => { f.tree.loadingState = 1; },
    f => { f.config.SessionSettings.IsExplicitLogon = true; },
    f => { f.store.folderTable.get('custom').mailboxInfo.sourceId = 'another'; },
    f => { f.store.folderTable.get('custom').parentFolderId = 'another'; },
    f => { f.root.childFolderIds.push('missing'); }, f => { f.root.childFolderIds.push('inbox'); },
    f => { f.store.folderTable.get('custom').childFolderIds.push('root'); },
    f => { f.config.defaultFolderNameToIdMap.set('inbox', 'wrong'); },
    f => { f.config.SessionSettings.UserEmailAddress = 'other@outlook.com'; },
    () => { window.rspackChunkOwa = []; },
  ];
  for (const mutate of mutations) {
    const f = fixture(); assert.ok(f.scope()); mutate(f); assert.equal(f.scope(), null);
  }
});

test('two distinct OWA runtimes are ambiguous; aliases to one array are accepted', () => {
  const a = [], b = [];
  assert.equal(outlookChunkArray({rspackChunkOwa: a, webpackChunkOwa: b}), null);
  assert.equal(outlookChunkArray({rspackChunkOwa: a, webpackChunkOwa: a}), a);
});

test('an extension sandbox resolves the native page rather than its window wrapper', () => {
  fixture();
  const page = window;
  globalThis.unsafeWindow = page;
  globalThis.window = {};
  try { assert.equal(installOutlookFolderScope()()?.qualified, true); }
  finally { delete globalThis.unsafeWindow; }
});
