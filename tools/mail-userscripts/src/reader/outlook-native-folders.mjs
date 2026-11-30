import {outlookChunkArray, findOutlookFunction} from './outlook-runtime.mjs';

// Read the same normalized, visible hierarchy OWA installs from either its
// startup response or offline cache. A loaded terminal primary tree proves the
// scope; a DOM folder list, favorites, or a partially loaded tree does not.
export function installOutlookFolderScope(page = typeof unsafeWindow === 'undefined' ? window : unsafeWindow) {
  let cached = null;
  const idPattern = /^[A-Za-z0-9_+=:.\/~\-]{1,1024}$/;
  const address = value => typeof value === 'string' && value.length <= 320 && /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/.test(value) ? value.toLowerCase() : '';
  const excluded = new Set(['junkemail', 'drafts', 'sentitems', 'deleteditems', 'outbox', 'conversationhistory']);
  function modules() {
    const chunks = outlookChunkArray(page);
    if (!chunks) return null;
    if (cached?.chunks === chunks && cached.factories.every(([id, fn]) => cached.require.m[id] === fn)) return cached;
    let require;
    chunks.push([['sparkclaw_folders_' + crypto.randomUUID()], {}, value => { require = value; }]);
    if (typeof require !== 'function' || !require.m) return null;
    const mailbox = findOutlookFunction(require, 'Global settings account lacks MailboxInfo', 'No account is selected');
    const configuration = findOutlookFunction(require, 'AccountScopeUserSettingsMissing');
    const folderStore = findOutlookFunction(require, ['"folderStore"', 'folderTable:', 'mailboxFolderTreeData:'], '', true);
    // Discovery is cheap once per native build; changed factories invalidate it.
    const factories = Object.entries(require.m);
    return (cached = {chunks, require, mailbox, configuration, folderStore, factories});
  }
  return () => {
    try {
      if (location.origin !== 'https://outlook.live.com') return null;
      const native = modules();
      if (!native) return null;
      const info = native.mailbox(), config = native.configuration(info), session = config?.SessionSettings;
      const owner = address(session?.UserEmailAddress);
      if (info?.type !== 'UserMailbox' || info.isExplicitLogon || session?.IsExplicitLogon || !owner || !info.sourceId || address(info.userIdentity) !== owner) return null;
      const sameMailbox = other => other?.type === 'UserMailbox' && !other.isExplicitLogon && other.sourceId === info.sourceId && address(other.userIdentity) === owner;
      const store = native.folderStore(), table = store?.folderTable;
      const tree = store?.mailboxFolderTreeData?.get(info.sourceId)?.folderTreeTable?.get('msgfolderroot');
      const root = tree?.rootFolder, rootID = config.defaultFolderNameToIdMap?.get('msgfolderroot');
      const inboxID = config.defaultFolderNameToIdMap?.get('inbox');
      if (tree?.loadingState !== 2 || tree.hasMoreData !== false || !idPattern.test(rootID || '') || !idPattern.test(inboxID || '') ||
          root?.id !== rootID || root.distinguishedFolderType !== 'msgfolderroot' || !sameMailbox(root.mailboxInfo) || table?.get(rootID) !== root) return null;
      const folders = [], seen = new Set([rootID]);
      const children = node => {
        const ids = node.childFolderIds;
        // MobX observable arrays need not pass Array.isArray.
        if (!ids || typeof ids !== 'object' || !Number.isSafeInteger(ids.length) || ids.length < 0 || ids.length > 2000) throw Error('children');
        for (let i = 0; i < ids.length; i++) {
          const id = ids[i], child = table.get(id);
          if (!idPattern.test(id || '') || seen.has(id) || seen.size >= 2000 || child?.id !== id || child.parentFolderId !== node.id || !sameMailbox(child.mailboxInfo)) throw Error('hierarchy');
          seen.add(id);
          if (excluded.has(child.distinguishedFolderType)) continue;
          if (child.FolderClass === 'IPF.Note') {
            if (child.distinguishedFolderType && !['inbox', 'archive'].includes(child.distinguishedFolderType)) throw Error('folder type');
            if (typeof child.displayName !== 'string' || !child.displayName || child.displayName.length > 256) throw Error('name');
            folders.push({id, name: child.displayName, inbox: child.distinguishedFolderType === 'inbox'});
            if (folders.length > 100) throw Error('scope');
          }
          children(child);
        }
      };
      children(root);
      if (folders.filter(folder => folder.inbox).length !== 1 || !folders.some(folder => folder.inbox && folder.id === inboxID) || native.mailbox() !== info || native.configuration(info) !== config || address(session.UserEmailAddress) !== owner) return null;
      folders.sort((a, b) => Number(b.inbox) - Number(a.inbox) || a.id.localeCompare(b.id));
      return {account: owner, id: inboxID, folders, qualified: true, source: 'native'};
    } catch { return null; }
  };
}
