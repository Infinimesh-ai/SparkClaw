// DOM-managed draft for QQ Mail (outside the native template) and Gmail,
// ported from App-CLI lib/managed-send-dom.mjs `managedSendDOM` and
// lib/managed-send.mjs `prepareManagedDraft` / `verifyManagedDraft` /
// `discardManagedDraft` / `sentDOM` (bcc5550). App-CLI ran these through
// Playwright with trusted input; here the same element proofs select the
// controls and page.mjs drives them with synthetic events. Every field is read
// back from the provider's own state and compared by digest before Send.
import {MailError, delay, sha256Hex} from '../common.mjs';
import {click, fill, focus, press, typeValue, verifySendAccount, visible as shown, waitFor, win} from './page.mjs';
import {canonicalAddress} from './validate.mjs';

export const createSession = provider => ({provider, state: null});

const REPLY_ALL = /^(Reply all|Reply All|回复全部|全部回复|全部答复)$/u;
const REPLY = /^(Reply|回复|答复)$/u;
const SEND = /^(Send|发送)(?:$|[ \u202a(（])/u;
const reactKey = node => Object.keys(node).find(key => /^__react(?:Fiber|InternalInstance)\$/u.test(key));
const qqProps = node => { const key = node && reactKey(node); return key ? node[key]?.return?.memoizedProps?.value ?? null : null; };

// QQ sends the subject held in its draft state, not the input's value. In a
// mail window without system focus a typed subject stays in the input while
// the state keeps '', and QQ then sends the first attachment's name as the
// subject (seen live 2026-11-30). Write the state through QQ's own updateData;
// readback takes the state, and only when the input shows the same text.
export function setQQSubject(root, value) {
  const props = qqProps(root);
  if (typeof props?.updateData !== 'function') throw new MailError('email_draft_fields_unverified');
  if (props.subject !== value) props.updateData({subject: value});
}
export function qqSubject(root, field) {
  const state = qqProps(root)?.subject;
  if (typeof state !== 'string') return null;
  return !field || field.type === 'hidden' || field.value === state ? state : null;
}

// An identity matrix draws exactly like no transform.
export const identityTransform = value => value === 'none' || /^matrix\(1, 0, 0, 1, 0, 0\)$/u.test(value);
// A pseudo-element adds no visible text when it has no content, or when it is
// an absolutely positioned, fully transparent, non-interactive glyph (QQ's
// editor root carries `::before {content: "n"; color: transparent}`).
export const inertPseudo = style => style.content === 'none' || style.content === 'normal' ||
  style.position === 'absolute' && style.pointerEvents === 'none' && /^(transparent|rgba\(\d+, \d+, \d+, 0\))$/u.test(style.color);

// Chromium's native plaintext insertion uses one DIV per following line;
// innerText double-counts a DIV holding only its empty-line BR. Read that
// exact shape (QQ adds a style attribute to its line DIVs); other markup keeps
// rendered-text readback. The expected bytes are never normalized.
function bodyText(node) {
  const w = win();
  const nodes = [...node.childNodes ?? []];
  let prefix = '', blocks = false;
  const lines = [];
  const fallback = () => node.innerText ?? node.textContent;
  const styledLines = nodes.some(n => n.nodeType === 1 && n.tagName === 'DIV' && n.attributes.length === 1 && n.attributes[0].name === 'style');
  const plainStyle = n => {
    const s = w.getComputedStyle(n), r = n.getBoundingClientRect();
    const none = value => value === 'none' || value === 'normal';
    return r.width > 0 && r.height > 0 && s.visibility === 'visible' && Number(s.opacity) > 0 && s.contentVisibility === 'visible' && s.textTransform === 'none' &&
      ['normal', 'pre', 'pre-wrap', 'break-spaces'].includes(s.whiteSpace) && s.filter === 'none' && identityTransform(s.transform) && s.clipPath === 'none' &&
      none(s.content) && inertPseudo(w.getComputedStyle(n, '::before')) && inertPseudo(w.getComputedStyle(n, '::after'));
  };
  if (styledLines && !plainStyle(node)) return fallback();
  for (const child of nodes) {
    if (child.nodeType === 3 && !blocks) { prefix += child.textContent; continue; }
    if (child.nodeType !== 1 || child.tagName !== 'DIV') return fallback();
    if (child.attributes.length && !(child.attributes.length === 1 && child.attributes[0].name === 'style')) return fallback();
    const style = w.getComputedStyle(child);
    if (style.display !== 'block' || style.visibility !== 'visible') return fallback();
    if (styledLines && !plainStyle(child)) return fallback();
    if (!blocks) { if (prefix !== '') lines.push(prefix); blocks = true; }
    const parts = [...child.childNodes];
    if (parts.length === 1 && parts[0].nodeType === 1 && parts[0].tagName === 'BR') {
      if (parts[0].attributes.length) return fallback();
      lines.push('');
    } else if (parts.length && parts.every(n => n.nodeType === 3)) lines.push(parts.map(n => n.textContent).join(''));
    else return fallback();
  }
  if (!blocks) return fallback();
  return lines.join('\n');
}

// managedSendDOM for provider qq_mail / gmail. Returns {error} or a result;
// `action` is the one element to activate next.
export function managedSendDOM(session, phase, expected = {}) {
  const w = win(), d = w.document, provider = session.provider;
  const visible = node => shown(node) && w.getComputedStyle(node).visibility !== 'hidden';
  const all = (selector, root = d) => [...root.querySelectorAll(selector)].filter(visible);
  const text = node => (node?.innerText ?? node?.textContent ?? '').trim();
  const label = node => node.getAttribute('aria-label') || node.getAttribute('data-tooltip') || text(node);
  const bodySelector = provider === 'qq_mail'
    ? '.mail-compose-page .mail-content-editor-inner[contenteditable="true"],.mail-compose-page [contenteditable="true"][aria-label="Enter content"],.mail-compose-page [contenteditable="true"][aria-label="输入正文"]'
    : '[role="textbox"][contenteditable="true"]';
  const bodyCandidates = [...d.querySelectorAll(bodySelector)], bodies = bodyCandidates.filter(visible);
  const controls = (root = d) => all('button,[role="button"],[role="menuitem"],[data-a11y="button"],.xmail-ui-btn,a', root);
  const exactControl = (re, root = d) => controls(root).filter(node => re.test(label(node)));
  const error = code => ({error: code});
  const mark = (node, name) => node.setAttribute('data-sc-mail-control', name);
  const action = (node, result) => ({...result, action: node});
  const sourceRoot = id => all('.adn[data-legacy-message-id]').find(node => node.getAttribute('data-legacy-message-id') === id);
  if (phase === 'open') {
    if (bodies.length) return error('email_existing_draft');
    let buttons;
    if (expected.mode === 'compose') {
      buttons = provider === 'qq_mail' ? all('.frame-sidebar-compose-btn[data-a11y="button"]') : all('[role="button"][gh="cm"]');
    } else {
      const root = provider === 'gmail' ? sourceRoot(expected.provider_message_id) : all('.mail-list-page-toolbar')[0];
      if (!root) return error('email_reply_target_unverified');
      buttons = exactControl(expected.mode === 'reply_all' ? REPLY_ALL : REPLY, root);
      if (buttons.length === 0 && provider === 'gmail' && expected.mode === 'reply_all') {
        const more = all('button[aria-label="More message options"]', root);
        if (more.length === 1) return action(more[0], {menu_opened: true});
      }
    }
    if (buttons?.length !== 1) return error('email_reply_control_unavailable');
    session.state = {provider, mode: expected.mode, target: expected.provider_message_id ?? '', selection: expected.provider_selection_id ?? '',
      sourceRoot: provider === 'gmail' ? sourceRoot(expected.provider_message_id) : null};
    const st = session.state;
    st.priorComposeDialogs = new Set(d.querySelectorAll('[role="dialog"]'));
    st.priorDrafts = [...d.querySelectorAll('input[name="draft"]')].map(node => node.value).filter(Boolean);
    st.sourceNativeId = st.sourceRoot?.getAttribute('data-message-id')?.replace(/^#/u, '');
    return action(buttons[0], {opened: true});
  }
  if (phase === 'reply_menu') {
    if (bodies.length) return error('email_existing_draft');
    const buttons = all('[role="menuitem"]').filter(node => REPLY_ALL.test(text(node)));
    if (buttons.length !== 1) return error('email_reply_control_unavailable');
    session.state = {provider, mode: expected.mode, target: expected.provider_message_id, selection: expected.provider_selection_id, sourceRoot: sourceRoot(expected.provider_message_id)};
    const st = session.state;
    st.priorDrafts = [...d.querySelectorAll('input[name="draft"]')].map(node => node.value).filter(Boolean);
    st.sourceNativeId = st.sourceRoot?.getAttribute('data-message-id')?.replace(/^#/u, '');
    return action(buttons[0], {opened: true});
  }
  const state = session.state;
  const editorError = check => ({error: 'email_reply_editor_unverified', check});
  if (phase === 'discard') {
    if (!state?.ownershipChecked || !state.root?.isConnected || state.sendAttempted) return {discarded: false};
    const current = state.root.querySelector('input[name="draft"]')?.value;
    if (provider === 'gmail' && state.ownDraftId && state.ownDraftId !== current) return {discarded: false};
    const buttons = controls(state.root).filter(node => /^(Discard draft|Discard|放弃|丢弃|舍弃)(?:$|[ \u202a])/u.test(label(node)));
    if (buttons.length !== 1) return {discarded: false};
    state.discardStarted = true;
    return action(buttons[0], {discard_started: true});
  }
  if (phase === 'discard_status') return {discarded: !!state?.discardStarted && !!state.ownershipChecked && !visible(state.root)};
  if (phase === 'edit_subject') {
    if (provider !== 'gmail' || !state?.root?.isConnected) return error('email_draft_fields_unverified');
    const buttons = all('.HQ [role="button"]', state.root);
    if (buttons.length !== 1) return error('email_draft_fields_unverified');
    return action(buttons[0], {menu_opened: true});
  }
  if (phase === 'subject_menu') {
    const buttons = all('[role="menuitem"]').filter(node => /^(Edit subject|修改主题|编辑主题)$/u.test(text(node)));
    if (provider !== 'gmail' || buttons.length !== 1) return error('email_draft_fields_unverified');
    return action(buttons[0], {opened: true});
  }
  if (phase === 'editor') {
    // Gmail can open a new composer minimized. Restore only that native
    // dialog; hidden or preexisting drafts never become editable here.
    if (provider === 'gmail' && state?.provider === provider && state.mode === 'compose' && bodies.length === 0) {
      const hidden = bodyCandidates.filter(node => !visible(node));
      const dialog = hidden.length === 1 ? hidden[0].closest('[role="dialog"]') : null;
      if (dialog && visible(dialog)) {
        if (!state.priorComposeDialogs || state.priorComposeDialogs.has(dialog)) return error('email_existing_draft');
        const id = dialog.querySelector('input[name="draft"]')?.value;
        if (id && state.priorDrafts?.includes(id)) return error('email_existing_draft');
        const restore = all('button[aria-label="Maximise"],button[aria-label="Maximize"],button[aria-label="最大化"]', dialog);
        if (restore.length === 1) return action(restore[0], {retry: true});
      }
    }
    if (!state) return editorError('state_missing');
    if (state.provider !== provider) return editorError('provider_mismatch');
    if (bodies.length !== 1) return editorError('body_count');
    const body = bodies[0];
    let root = provider === 'qq_mail' ? body.closest('.mail-compose-page') : body.closest('form') || body.closest('.M9') || body.closest('.gA');
    if (!root) {
      for (let node = body.parentElement; node && node !== d.body; node = node.parentElement) {
        if (all(bodySelector, node).length !== 1) break;
        if (exactControl(SEND, node).length === 1) { root = node; break; }
      }
    }
    if (!root) return editorError('root_missing');
    if (!state.ownershipChecked) {
      if (provider === 'gmail') {
        const id = root.querySelector('input[name="draft"]')?.value;
        if (id && state.priorDrafts?.includes(id)) return error('email_existing_draft');
        state.ownDraftId = id ?? null;
      }
      if (provider === 'qq_mail') {
        const props = qqProps(root);
        if (!props || props.isResumeMail === true || props.isEdited === true) return error('email_existing_draft');
        state.ownDraftId = props.draftMailId ?? null;
      }
      state.ownershipChecked = true;
    }
    state.root = root; state.body = body;
    if (state.mode !== 'compose') {
      let linked = false;
      if (provider === 'gmail') {
        // The native hidden reply marker is the independent target check.
        const refs = [...root.querySelectorAll('input[type="hidden"][name="rm"]')];
        linked = refs.length === 1 && !!state.sourceNativeId && refs[0].value.replace(/^#/u, '') === state.sourceNativeId;
      } else {
        for (let node = root; node && !linked; node = node.parentElement) {
          for (const key of Object.keys(node).filter(key => /^__react(?:Fiber|InternalInstance)\$/u.test(key))) {
            const nativeProps = node[key]?.return?.memoizedProps;
            const props = nativeProps?.value ?? nativeProps;
            for (const name of ['replyMail', 'originMail', 'sourceMail', 'referenceMail']) {
              const mail = props?.[name];
              if (mail && String(mail.id) === state.target) linked = true;
            }
            if (props?.replyMailId === state.target || props?.originMailId === state.target) linked = true;
          }
          if (node === d.body) break;
        }
      }
      if (!linked) return editorError('target_unlinked');
    }
    mark(body, 'body');
    const subject = all('input[name="subjectbox"],input[aria-label="Subject"],input[aria-label="主题"],input[aria-label="Add a subject"],input[aria-label="添加主题"]', root);
    if (subject.length > 1 || state.mode === 'compose' && subject.length !== 1) return error('email_draft_fields_unverified');
    if (subject[0]) mark(subject[0], 'subject');
    let to = all('[name="to"] input[role="combobox"],input[name="to"],textarea[name="to"],input[aria-label="To"],input[aria-label="收件人"],[contenteditable="true"][aria-label="To"],[contenteditable="true"][aria-label="收件人"],[role="combobox"][aria-label="To"],[role="combobox"][aria-label="收件人"]', root);
    let cc = all('[name="cc"] input[role="combobox"],input[name="cc"],textarea[name="cc"],input[aria-label="Cc"],input[aria-label="抄送"],[contenteditable="true"][aria-label="Cc"],[contenteditable="true"][aria-label="抄送"]', root);
    if (provider === 'qq_mail') {
      // The current composer labels a field with .label-text; .name-text is the earlier markup.
      const fieldLabel = node => text(node.querySelector('.name-text') || node.querySelector('.mail-compose-field-label .label-text'));
      const wraps = name => all('.receiver-editor-wrap', root).filter(node => (name === 'to' ? /^(To|收件人)$/u : /^(Cc|抄送)$/u).test(fieldLabel(node)));
      const field = name => wraps(name).flatMap(node => all('input.cmp-account-input', node));
      if (to.length === 0) to = field('to');
      if (cc.length === 0) cc = field('cc');
      if (to.length !== 1) {
        // A reply's prefilled recipients render collapsed, without an input;
        // QQ expands the field when its editor receives focus.
        const collapsed = wraps('to').flatMap(node => all('.xmail-cmp-accounts-editor', node));
        if (to.length === 0 && collapsed.length === 1) return {retry: true, focus: collapsed[0]};
        const toggle = all('.receiver-btns .xmail-ui-btn', root).filter(node => /^(Cc|抄送)$/u.test(text(node)));
        if (toggle.length === 1) return action(toggle[0], {retry: true});
      }
    }
    if (to.length !== 1) {
      if (provider === 'qq_mail') { const wraps = all('.receiver-editor-wrap', root); if (wraps.length === 1) return action(wraps[0], {retry: true}); }
      if (provider === 'gmail') { const collapsed = [...root.querySelectorAll('.aoD.hl')].filter(visible); if (collapsed.length === 1) return {retry: true, focus: collapsed[0]}; }
      const recipients = exactControl(/^(Recipients|收件人|To|To recipients|更改收件人)$/u, root);
      if (recipients.length === 1) return action(recipients[0], {retry: true});
      return error('email_recipient_editor_unverified');
    }
    mark(to[0], 'to');
    if (cc.length === 1) mark(cc[0], 'cc');
    if (expected.needs_cc && cc.length !== 1) {
      const toggle = all('*', root).filter(node => !node.children.length && /^(Cc|抄送)$/u.test(text(node)));
      if (toggle.length !== 1) return error('email_cc_unavailable');
      return action(toggle[0], {retry: true});
    }
    const send = provider === 'qq_mail' ? all('.mail-compose-header .xmail-ui-btn', root).filter(node => /^(Send|发送)$/u.test(text(node))) : exactControl(SEND, root);
    if (send.length !== 1) return error('email_send_control_unverified');
    state.send = send[0];
    return {ready: true, has_subject: subject.length === 1, has_cc: cc.length === 1, subject: subject[0]?.value ?? root.querySelector('input[type="hidden"][name="subject"]')?.value};
  }
  if (phase === 'readback') {
    if (!state?.root?.isConnected || !state.body?.isConnected || !state.send?.isConnected) return error('email_draft_fields_unverified');
    const addresses = field => {
      if (provider === 'qq_mail') {
        const current = qqProps(state.root);
        if (current && Array.isArray(current[field])) {
          const input = state.root.querySelector(`[data-sc-mail-control="${field}"]`);
          return {values: current[field].map(node => node.email ?? ''), pending: input?.value ?? ''};
        }
      }
      const gmailBox = provider === 'gmail' ? state.root.querySelector(`[name="${field}"]`) : null;
      const input = state.root.querySelector(`[data-sc-mail-control="${field}"]`) || gmailBox?.querySelector('input[role="combobox"],textarea');
      if (!input && !gmailBox) return {values: [], pending: ''};
      const box = gmailBox || (provider === 'qq_mail' ? input.closest('.receiver-editor') : input);
      const chipSelector = provider === 'qq_mail' ? '.xmail-cmp-account' : box.querySelector('[role="option"][data-hovercard-id]') ? '[role="option"][data-hovercard-id]' : '[email]';
      const chips = [...box.querySelectorAll(chipSelector)];
      const pattern = /[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/gu;
      const attributes = ['email', 'data-hovercard-id', 'data-email', 'data-address', 'title', 'aria-label'];
      const values = chips.map(node => {
        const found = [...attributes.map(name => node.getAttribute(name) || ''), text(node)].flatMap(value => String(value).match(pattern) || []);
        const unique = [...new Set(found.map(value => value.toLowerCase()))];
        return unique.length === 1 ? found[0] : '';
      });
      return {values, pending: input?.value ?? text(input).replace(/[\u200b\ufeff]/gu, ''), chips};
    };
    if (provider === 'qq_mail') {
      const props = qqProps(state.root);
      if (!props || ['bcc', 'scc'].some(key => !Array.isArray(props[key]) || props[key].length) || state.mode !== 'compose' && props.replyMailId !== state.target) return error('email_draft_fields_unverified');
    }
    if (provider === 'gmail' && state.mode !== 'compose') {
      const refs = [...state.root.querySelectorAll('input[name="rm"]')];
      if (refs.length !== 1 || !state.sourceNativeId || refs[0].value.replace(/^#/u, '') !== state.sourceNativeId) return editorError('target_unlinked');
    }
    const to = addresses('to'), cc = addresses('cc');
    const bcc = all('input[name="bcc"],textarea[name="bcc"],[aria-label="Bcc"],[aria-label="密送"]', state.root).filter(node => node.matches('input,textarea,[contenteditable="true"],[role="combobox"]'));
    const check = to.pending.trim() ? 'pending_to' : cc.pending.trim() ? 'pending_cc' : [...to.values, ...cc.values].some(value => !value) ? 'unparsed_recipient' : bcc.some(node => (node.value || text(node)).trim()) ? 'unexpected_bcc' : null;
    if (check) return {...error('email_recipient_verification_failed'), check, to_count: to.values.length, cc_count: cc.values.length, chips: {to: to.chips ?? [], cc: cc.chips ?? []}};
    const subject = state.root.querySelector('[data-sc-mail-control="subject"]') || state.root.querySelector('input[type="hidden"][name="subject"]');
    return {to: to.values, cc: cc.values, chips: {to: to.chips ?? [], cc: cc.chips ?? []}, subject: provider === 'qq_mail' ? qqSubject(state.root, subject) : subject?.value ?? null, body: bodyText(state.body).replace(/\r\n?/gu, '\n'),
      send_ready: visible(state.send) && !state.send.disabled && state.send.getAttribute('aria-disabled') !== 'true', linked: state.mode === 'compose' || !!state.target};
  }
  return error('email_send_precondition_failed');
}

function native(session, phase, expected) {
  const result = managedSendDOM(session, phase, expected);
  if (!result) throw new MailError('email_send_precondition_failed');
  if (result.error) throw new MailError(result.error);
  if (result.action) click(result.action);
  if (result.focus) focus(result.focus);
  return result;
}

// QQ re-renders a recipient input when its field collapses or expands, which
// drops the mark the editor phase set; find that field's single visible input
// again by its label (both QQ label markups) and mark it.
const QQ_FIELD = {to: /^(To|收件人)$/u, cc: /^(Cc|抄送)$/u};
function control(session, name) {
  const root = session.state?.root;
  const marked = root?.querySelector(`[data-sc-mail-control="${name}"]`);
  if (marked?.isConnected || session.provider !== 'qq_mail' || !QQ_FIELD[name] || !root?.isConnected) return marked;
  const visible = node => shown(node) && win().getComputedStyle(node).visibility !== 'hidden';
  const label = node => (node.querySelector('.name-text') || node.querySelector('.mail-compose-field-label .label-text'))?.textContent?.trim() ?? '';
  const inputs = [...root.querySelectorAll('.receiver-editor-wrap')].filter(node => visible(node) && QQ_FIELD[name].test(label(node)))
    .flatMap(node => [...node.querySelectorAll('input.cmp-account-input')].filter(visible));
  if (inputs.length !== 1) return null;
  inputs[0].setAttribute('data-sc-mail-control', name);
  return inputs[0];
}
const addressDigest = values => sha256Hex(JSON.stringify(values.map(canonicalAddress).sort()));

// A reply prefills its recipients as chips. When a field already holds exactly
// the requested addresses, with no pending text, it is kept as it is: Gmail's
// chips ignore synthetic Delete/Backspace and have no remove control, so
// clearing and retyping them fails. Readback still checks the field.
export async function recipientsAlreadyMatch(readback, field, expected) {
  if (!readback || readback.error || !Array.isArray(readback[field]) || !Array.isArray(expected)) return false;
  if (readback[field].length !== expected.length || readback[field].some(value => !value)) return false;
  return await addressDigest(readback[field]) === await addressDigest(expected);
}

// Clears one recipient field: the chip's own remove control when present,
// else Backspace on the emptied input (the provider's own chip deletion).
async function clearField(session, field) {
  const REMOVE = /^(Remove|Delete|删除|移除)/iu;
  for (let attempt = 0; attempt < 100; attempt++) {
    let current;
    try { current = managedSendDOM(session, 'readback'); } catch { current = null; }
    if (current?.error && current.error !== 'email_recipient_verification_failed') throw new MailError(current.error);
    const input = control(session, field);
    if (!input) throw new MailError('email_recipient_editor_unverified');
    if (input.value) fill(input, '');
    const count = current?.error ? current[field + '_count'] : current?.[field]?.length;
    if (count === 0 && !input.value) return;
    const chips = current?.chips?.[field] ?? [];
    const last = chips[chips.length - 1];
    const remove = last && [...last.querySelectorAll('[aria-label],button,[role="button"]')].find(node => REMOVE.test(node.getAttribute('aria-label') || node.textContent || ''));
    if (remove) click(remove);
    else { input.focus(); press(input, 'Backspace'); }
    await delay(50);
  }
  throw new MailError('email_recipient_verification_failed');
}

async function addRecipient(session, field, address, expected, before) {
  const editor = native(session, 'editor', expected);
  if (!editor.ready) throw new MailError('email_recipient_editor_unverified');
  const input = control(session, field);
  if (!input) throw new MailError('email_recipient_editor_unverified');
  fill(input, address);
  press(input, 'Enter');
  // The provider resolves the chip asynchronously; wait for it, never retype.
  const chipAdded = () => {
    const current = managedSendDOM(session, 'readback');
    return !current.error && current[field].length === before + 1 ? true : null;
  };
  let added = await waitFor(chipAdded, session.provider === 'qq_mail' ? 1000 : 5000);
  if (!added && session.provider === 'qq_mail' && input.isConnected) {
    // QQ's current composer turns typed text into a chip when the input loses
    // focus; Enter no longer does (verified on work2).
    const w = win();
    input.dispatchEvent(new w.FocusEvent('blur'));
    input.dispatchEvent(new w.FocusEvent('focusout', {bubbles: true}));
    added = await waitFor(chipAdded, 5000);
  }
  if (!added) {
    let current = null;
    try { current = managedSendDOM(session, 'readback'); } catch { /* reported below as unreadable */ }
    console.warn('sparkclaw mail recipient', JSON.stringify({field, before, readback_error: current?.error ?? (current ? null : 'unreadable'),
      check: current?.check ?? null, count: current?.[field]?.length ?? current?.[field + '_count'] ?? -1, input_connected: input.isConnected}));
    throw new MailError('email_recipient_verification_failed');
  }
}

// App-CLI prepareManagedDraft, after the reply target is open.
const EDITOR_WAIT_MS = 10000;

export async function prepareDraft(session, request) {
  await verifySendAccount(request.account_address);
  const target = request.reply_target;
  const expected = {mode: request.mode, needs_cc: request.message.cc.length > 0, provider_message_id: target?.provider_message_id, provider_selection_id: target?.provider_selection_id};
  let opened = native(session, 'open', expected);
  if (opened.menu_opened) {
    await delay(200);
    opened = native(session, 'reply_menu', expected);
  }
  if (!opened.opened) throw new MailError('email_reply_editor_unverified');
  // App-CLI's eight polls each paid a Playwright round trip; in the page they
  // took 1.6 s, shorter than QQ's reply editor needs to render (about 3 s on
  // work2). Poll for up to 10 s instead.
  let editor;
  const deadline = Date.now() + EDITOR_WAIT_MS;
  for (;;) {
    await delay(200);
    try {
      editor = native(session, 'editor', expected);
      if (editor.ready) break;
    } catch (error) {
      if (!['email_reply_editor_unverified', 'email_recipient_editor_unverified'].includes(error.code) || Date.now() >= deadline) throw error;
    }
    if (Date.now() >= deadline) break;
  }
  if (!editor?.ready) throw new MailError('email_reply_editor_unverified');
  if (!editor.has_subject && await sha256Hex(editor.subject ?? '') !== await sha256Hex(request.message.subject)) {
    native(session, 'edit_subject', expected);
    await delay(200);
    native(session, 'subject_menu', expected);
    for (let attempt = 0; attempt < 8; attempt++) {
      await delay(200);
      editor = native(session, 'editor', expected);
      if (editor.ready && editor.has_subject) break;
    }
    if (!editor.ready || !editor.has_subject) throw new MailError('email_draft_fields_unverified');
  }
  for (const field of ['to', 'cc']) {
    if (field === 'cc' && !editor.has_cc) { if (request.message.cc.length) throw new MailError('email_cc_unavailable'); continue; }
    const input = control(session, field);
    if (!input) throw new MailError('email_recipient_editor_unverified');
    focus(input);
    let current;
    try { current = managedSendDOM(session, 'readback'); } catch { current = null; }
    if (await recipientsAlreadyMatch(current, field, request.message[field])) continue;
    await clearField(session, field);
    let count = 0;
    for (const address of request.message[field]) await addRecipient(session, field, address, expected, count++);
  }
  editor = native(session, 'editor', expected);
  if (!editor.ready) throw new MailError('email_draft_fields_unverified');
  if (editor.has_subject) {
    const subject = control(session, 'subject');
    // QQ keeps its own reply subject; type only a different one (it may still revert, and readback then fails closed).
    if (session.provider !== 'qq_mail') fill(subject, request.message.subject);
    else {
      if (subject?.value !== request.message.subject) typeValue(subject, request.message.subject);
      setQQSubject(session.state.root, request.message.subject);
    }
  }
  fill(control(session, 'body'), request.message.body.content);
  await verifyDraft(session, request);
}

export async function verifyDraft(session, request) {
  const readback = native(session, 'readback');
  const expectedBody = request.message.body.content.replace(/\r\n?/gu, '\n');
  const checks = [
    await addressDigest(readback.to) === await addressDigest(request.message.to),
    await addressDigest(readback.cc) === await addressDigest(request.message.cc),
    await sha256Hex(readback.subject ?? '') === await sha256Hex(request.message.subject),
    await sha256Hex(readback.body) === await sha256Hex(expectedBody),
    readback.send_ready === true, readback.linked === true,
  ];
  if (checks.some(value => !value)) {
    // Booleans and counts only; never addresses, subject or body text.
    const names = ['to', 'cc', 'subject', 'body', 'send_ready', 'linked'];
    console.warn('sparkclaw mail draft verification', JSON.stringify({failed: names.filter((_, index) => !checks[index]),
      to_count: readback.to?.length ?? -1, cc_count: readback.cc?.length ?? -1}));
    throw new MailError('email_draft_fields_unverified');
  }
  await verifySendAccount(request.account_address);
  return readback;
}

export async function discardDraft(session) {
  try {
    const started = managedSendDOM(session, 'discard');
    if (!started.discard_started) return false;
    click(started.action);
    return Boolean(await waitFor(() => managedSendDOM(session, 'discard_status').discarded, 3000));
  } catch {
    return false;
  }
}

// App-CLI sentDOM: after Send, the composer is gone and a new native "sent"
// notice appeared. The baseline is armed right before the click; a mutation
// observer latches short-lived notices between polls.
export function armSentNotices(session) {
  const w = win(), d = w.document;
  const text = node => (node?.innerText ?? node?.textContent ?? '').trim();
  const nodes = () => [...d.querySelectorAll('.bAq,[role="status"],[role="alert"],.xmail-ui-toast')].filter(node => shown(node));
  const before = nodes().map(node => ({node, text: text(node)}));
  const matches = value => /^(Message sent|邮件已发送|已发送|发送成功|Sent)(?:$|[ .。])/u.test(value);
  let latched = false;
  const sample = () => {
    if (nodes().some(node => !before.some(item => item.node === node && item.text === text(node)) && matches(text(node)))) latched = true;
  };
  const observer = typeof w.MutationObserver === 'function' ? new w.MutationObserver(sample) : null;
  observer?.observe(d.body, {subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['class', 'style', 'role', 'aria-hidden', 'hidden']});
  return {
    confirmed() {
      sample();
      const editors = [...d.querySelectorAll('[data-sc-mail-control="body"]')].filter(node => shown(node));
      return !editors.length && latched;
    },
    stop() { observer?.disconnect(); },
  };
}

export async function waitSent(notices, timeoutMs = 30000) {
  try { return Boolean(await waitFor(() => notices.confirmed(), timeoutMs, 250)); } finally { notices.stop(); }
}

// Marks the composer as submitted (the discard phase refuses afterwards).
export function markAttempted(session) {
  if (session.state) session.state.sendAttempted = true;
}
