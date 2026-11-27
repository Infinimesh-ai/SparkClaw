// Send attachments (contract §7). Bytes come once from Gateway's loopback
// endpoint and are verified before any provider effect. The provider upload
// is App-CLI's own path (lib/workspace-attachments.mjs `attachmentDOM`,
// `uploadManagedAttachments`, `verifyManagedAttachments`): a File list set on
// the composer's own file input, then the provider's attachment cards are
// required to show every file with no pending or error state. App-CLI's
// shared-ribbon chooser (Outlook) needs a trusted click and a native file
// chooser, which a page script cannot produce; it is not offered.
import {MailError, host, sha256Hex} from '../common.mjs';
import {visible, waitFor, win} from './page.mjs';

const FETCH_MS = 60000;

function request(url) {
  return new Promise(resolve => {
    let settled = false;
    const done = value => { if (!settled) { settled = true; resolve(value); } };
    try {
      host().GM_xmlhttpRequest({
        method: 'GET', url, responseType: 'arraybuffer', timeout: FETCH_MS, anonymous: true,
        onload: done, onerror: () => done(null), ontimeout: () => done(null), onabort: () => done(null),
      });
    } catch { done(null); }
  });
}

const arrayBuffer = value => value && Object.prototype.toString.call(value) === '[object ArrayBuffer]';

// Fetches and verifies every attachment. Returns [{name, size_bytes, sha256,
// bytes}] in manifest order. Nothing here touches the provider page.
export async function fetchAttachments(attachments) {
  if (!attachments.length) return [];
  if (typeof host().GM_xmlhttpRequest !== 'function') throw new MailError('email_send_configuration_error');
  const files = [];
  try {
    for (const item of attachments) {
      const response = await request(item.url);
      if (!response || response.status !== 200 || response.finalUrl && response.finalUrl !== item.url || !arrayBuffer(response.response)) throw new MailError('email_attachment_invalid');
      const bytes = new Uint8Array(response.response);
      if (bytes.length !== item.size_bytes) { bytes.fill(0); throw new MailError('email_attachment_invalid'); }
      if ('sha256:' + await sha256Hex(bytes) !== item.sha256) { bytes.fill(0); throw new MailError('email_attachment_changed'); }
      files.push({name: item.name, size_bytes: item.size_bytes, sha256: item.sha256, bytes});
    }
    return files;
  } catch (error) {
    wipe(files);
    throw error;
  }
}

export function wipe(files) {
  for (const file of files ?? []) file.bytes?.fill(0);
}

const manifestOf = files => files.map(({name, size_bytes, sha256}) => ({name, size_bytes, sha256}));
const REMOVE = /^(Remove attachment|Remove|Delete attachment|Delete|移除附件|删除附件|移除|删除)(?:$|[ :：])/u;

// attachmentDOM 'prepare' / 'ready' for one owned composer `state`
// ({provider, root, body, send, ownershipChecked, sendAttempted, ...}).
export function attachmentDOM(state, phase, expected) {
  const w = win(), d = w.document, provider = state?.provider;
  if (!state?.ownershipChecked || !state.root?.isConnected || !state.body?.isConnected || !state.root.contains(state.body) || state.sendAttempted) return {error: 'email_draft_fields_unverified'};
  const rowSelector = provider === 'gmail' ? '.aQH .dL' : '.attachment-item,.attach-item';
  const visibleWithinComposer = node => {
    if (!node?.isConnected || !state.root.contains(node)) return false;
    for (let current = node; current; current = current.parentElement) {
      const style = w.getComputedStyle(current), rect = current.getBoundingClientRect();
      if (current.hidden || current.getAttribute('aria-hidden') === 'true' || style.display === 'none' || style.visibility === 'hidden' || style.visibility === 'collapse' ||
          Number.parseFloat(style.opacity || '1') <= 0 || style.display !== 'contents' && (rect.width <= 0 || rect.height <= 0)) return false;
      if (current === state.root) return true;
    }
    return false;
  };
  const qqHiddenMirror = node => node.closest('.draft-body-attaches-float-bar-wrap,.mail-compose-attaches-float-bar') && !visibleWithinComposer(node);
  const qqCards = provider === 'qq_mail' ? [...state.root.querySelectorAll('.mail-compose-attach-card')].filter(node => !qqHiddenMirror(node)) : [];
  const legacyRows = [...state.root.querySelectorAll(rowSelector)];
  const gmailCards = provider === 'gmail' ? [...state.root.querySelectorAll('div.dL')].filter(node => !legacyRows.includes(node)) : [];
  const rows = legacyRows.filter(node => visible(node) && !(provider === 'qq_mail' && qqHiddenMirror(node))).concat(qqCards, gmailCards);
  const label = node => node.getAttribute('aria-label') || node.getAttribute('data-tooltip') || node.textContent.trim();
  const enabled = node => visible(node) && !node.disabled && node.getAttribute('aria-disabled') !== 'true';
  const sameManifest = value => JSON.stringify(value) === JSON.stringify(manifestOf(expected));
  if (phase === 'prepare') {
    if (state.attachmentPrepared) return {error: 'email_attachment_invalid'};
    if (rows.length) return {error: 'email_existing_attachments'};
    const inputs = [...state.root.querySelectorAll('input[type="file"]')].filter(node => !node.disabled && !node.webkitdirectory);
    if (inputs.length !== 1) return {error: 'email_attachment_control_unavailable'};
    state.attachmentInput = inputs[0];
    state.attachmentPrepared = true;
    state.attachmentProof = null;
    state.attachmentVerifiedManifest = null;
    state.attachmentCapturedFiles = null;
    const changed = event => {
      if (event.target !== state.attachmentInput) return;
      d.removeEventListener('change', changed, true);
      const context = {root: state.root, body: state.body, send: state.send, input: event.target};
      const files = [...event.target.files];
      state.attachmentProof = Promise.all(files.map(async file => ({name: file.name, size_bytes: file.size,
        sha256: 'sha256:' + await sha256Hex(new Uint8Array(await file.arrayBuffer()))}))).then(actual => {
        state.attachmentVerifiedManifest = actual;
        state.attachmentCapturedFiles = {...context, manifest: actual};
        return actual;
      });
    };
    d.addEventListener('change', changed, true);
    state.attachmentInputValid = () => {
      const input = state.attachmentInput;
      return Boolean(input?.isConnected) && input.ownerDocument === d && input.type === 'file' && !input.disabled && !input.webkitdirectory && state.root.contains(input);
    };
    state.attachmentCleanup = () => d.removeEventListener('change', changed, true);
    return {ready: true};
  }
  if (phase === 'ready') {
    const root = state.root;
    const unready = check => ({ready: false, check});
    if (!state.send?.isConnected || !visible(state.send) || state.send.disabled || state.send.getAttribute('aria-disabled') === 'true') return unready('send_unready');
    const pending = [...root.querySelectorAll('[role="progressbar"],[aria-busy="true"],.attachment-uploading,.uploading,input[type="file"][aria-invalid="true"]')].some(visible);
    if (pending) return unready('upload_pending');
    if ([...root.querySelectorAll('[role="alert"],.attachment-error,.upload-error')].some(visible)) return {...unready('upload_alert'), error: 'email_attachment_upload_failed'};
    if (rows.length !== expected.length) return unready('row_count');
    const remaining = [...expected];
    for (const row of rows) {
      if (provider === 'gmail' && gmailCards.includes(row)) {
        const proof = state.attachmentCapturedFiles;
        // Gmail replaces its input after upload. Keep the captured File proof
        // bound to the original input and composer.
        if (!visibleWithinComposer(row) || state.body.contains(row) || !state.root.contains(state.send) ||
            !proof || proof.root !== state.root || proof.body !== state.body || proof.send !== state.send || proof.input !== state.attachmentInput ||
            proof.manifest !== state.attachmentVerifiedManifest || !sameManifest(proof.manifest)) return unready('gmail_card_context');
        const links = [...row.querySelectorAll(':scope > a.dO')], remove = [...row.querySelectorAll(':scope > div.vq[role="button"]')];
        const names = links.length === 1 ? [...links[0].querySelectorAll(':scope > div.vI')] : [];
        const sizes = links.length === 1 ? [...links[0].querySelectorAll(':scope > div.vJ')] : [];
        if (row.children.length !== 3 || row.querySelectorAll(':scope > input').length !== 1 || links.length !== 1 ||
            !visibleWithinComposer(links[0]) || links[0].children.length !== 2 || names.length !== 1 || sizes.length !== 1 ||
            !visibleWithinComposer(names[0]) || !visibleWithinComposer(sizes[0]) || !sizes[0].textContent.trim()) return unready('gmail_card_shape');
        const name = names[0].textContent.trim(), index = remaining.findIndex(item => item.name === name);
        if (index < 0 || expected.filter(item => item.name === name).length !== 1) return unready('gmail_name');
        if (remove.length !== 1 || !enabled(remove[0]) || !visibleWithinComposer(remove[0]) || !REMOVE.test(label(remove[0]))) return unready('gmail_remove');
        remaining.splice(index, 1);
        continue;
      }
      if (provider === 'qq_mail' && qqCards.includes(row)) {
        const wrap = row.closest('.mail-compose-attaches-wrap');
        if (!visibleWithinComposer(row) || !row.matches('.mail-compose-attaches-wrap .mail-compose-attaches .attach-cards > .mail-compose-attach-card') || !row.classList.contains('attach-card-success') ||
            row.matches('.attach-card-uploading,.attach-card-error,.attach-card-failed') ||
            !state.attachmentInputValid?.() || state.attachmentInput.closest('.mail-compose-attaches-wrap') !== wrap ||
            !state.root.contains(state.send) || !sameManifest(state.attachmentVerifiedManifest)) return unready('qq_card_context');
        const content = [...row.querySelectorAll(':scope > .attach-card-content')];
        const info = content.length === 1 ? [...content[0].querySelectorAll(':scope > .attach-file-info')] : [];
        const names = info.length === 1 ? [...info[0].querySelectorAll(':scope > .file-name-wrap')] : [];
        if (names.length !== 1 || !visibleWithinComposer(names[0])) return unready('qq_name_shape');
        const index = remaining.findIndex(item => item.name === names[0].textContent.trim());
        if (index < 0) return unready('qq_name');
        remaining.splice(index, 1);
        continue;
      }
      const names = [...row.querySelectorAll('.vI,.vJ,.vK,[data-attachment-name],[title],[aria-label]')]
        .filter(visible).flatMap(node => [node.getAttribute('data-attachment-name'), node.getAttribute('title'), node.getAttribute('aria-label'), node.textContent?.trim()].filter(Boolean));
      const index = remaining.findIndex(item => names.includes(item.name));
      const remove = [...row.querySelectorAll('button,[role="button"],a')].some(node => enabled(node) && REMOVE.test(node.getAttribute('aria-label') || node.getAttribute('data-tooltip') || node.textContent?.trim()));
      if (index < 0 || !remove) return unready(index < 0 ? 'row_name' : 'row_remove');
      remaining.splice(index, 1);
    }
    return remaining.length ? {...unready('remaining'), count: rows.length} : {ready: true, count: rows.length};
  }
  return {error: 'email_attachment_invalid'};
}

// Before any provider effect: prove the composer's own file input.
export function prepareAttachmentUpload(state, files) {
  if (!files.length) return;
  const result = attachmentDOM(state, 'prepare', manifestOf(files));
  if (result.error) throw new MailError(result.error);
}

// The provider draft changes from here on: failures use App-CLI's upload codes.
export async function uploadAttachments(state, files) {
  if (!files.length) return;
  const w = win(), expected = manifestOf(files), input = state.attachmentInput;
  try {
    if (!state.attachmentInputValid?.() || files.length > 1 && !input.multiple) throw new MailError('email_attachment_control_unavailable');
    for (const file of files) {
      if (file.bytes.length !== file.size_bytes || 'sha256:' + await sha256Hex(file.bytes) !== file.sha256) throw new MailError('email_attachment_changed');
    }
    // Digests yield to the page; recheck ownership right before the effect.
    if (!state.attachmentInputValid?.() || state.sendAttempted) throw new MailError('email_attachment_control_unavailable');
    const transfer = new w.DataTransfer();
    for (const file of files) transfer.items.add(new w.File([file.bytes], file.name, {type: 'application/octet-stream'}));
    input.files = transfer.files;
    input.dispatchEvent(new w.Event('input', {bubbles: true, composed: true}));
    input.dispatchEvent(new w.Event('change', {bubbles: true}));
    if (!state.attachmentProof) throw new MailError('email_attachment_unverified');
    const transferred = await state.attachmentProof;
    if (JSON.stringify(transferred) !== JSON.stringify(expected)) throw new MailError('email_attachment_changed');
    const result = await waitFor(() => {
      const status = attachmentDOM(state, 'ready', expected);
      return status.error || status.ready ? status : null;
    }, 20000) ?? {ready: false};
    if (result.ready !== true || result.count !== files.length) throw new MailError(result.error || 'email_attachment_upload_unverified');
  } finally {
    state.attachmentCleanup?.();
  }
}

// App-CLI verifyManagedAttachments: re-prove cards and any File still held.
export async function verifyAttachments(state, files) {
  if (!files.length) return;
  const expected = manifestOf(files);
  let result = attachmentDOM(state, 'ready', expected);
  if (result.ready) {
    const input = state.attachmentInput;
    if (input?.isConnected) {
      if (!state.attachmentInputValid?.()) throw new MailError('email_attachment_control_unavailable');
      const held = [...input.files];
      if (held.length) {
        const actual = await Promise.all(held.map(async file => ({name: file.name, size_bytes: file.size,
          sha256: 'sha256:' + await sha256Hex(new Uint8Array(await file.arrayBuffer()))})));
        if (JSON.stringify(actual) !== JSON.stringify(expected)) throw new MailError('email_attachment_changed');
      }
    }
    result = attachmentDOM(state, 'ready', expected);
  }
  if (result.ready !== true || result.count !== files.length) throw new MailError(result.error || 'email_attachment_upload_unverified');
}
