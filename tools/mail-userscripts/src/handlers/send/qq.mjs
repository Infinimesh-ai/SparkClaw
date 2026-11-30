// QQ Mail send. In the maintained template's scope (new compose, one
// recipient, no cc, no attachments) the Reader's qq_sendmail_v1 interface is
// used exactly as App-CLI lib/native-send.mjs did: preflight (account, one-use
// ticket), dispatch (one /send/sendmail request decided only by QQ's response)
// and, when pending, one bounded Sent lookup. Everything else uses App-CLI's
// DOM-managed draft with its Sent-folder proof (lib/qqmail-send-proof.mjs).
import {MailError, delay, sha256Hex} from '../common.mjs';
import {createSession, discardDraft, markAttempted, prepareDraft, verifyDraft} from './dom.mjs';
import {prepareAttachmentUpload, uploadAttachments, verifyAttachments} from './attachments.mjs';
import {click, verifySendAccount, visible, waitFor, waitReader, win} from './page.mjs';

export const QQ_TEMPLATE = 'qq_sendmail_v1';
// Release configuration (App-CLI lib/native-send-config.mjs): the response
// mailid is not yet proven to be the Sent row's id.
const RECEIPT_PROVIDER_MESSAGE_ID = false;
// App-CLI lib/qq-native-send.mjs; mirrored by Gateway emailProviderRejections.
export const QQ_REJECTIONS = Object.freeze({
  login: [-5012, -20002, -20062, -20071, -21021],
  parameter: [-20011, -21101, -5151, -21501, -21132],
  temporary: [-21519, -20003],
});
const REASONS = Object.freeze({login: 'PROVIDER_LOGIN_REJECTED', parameter: 'PROVIDER_PARAMETER_REJECTED', temporary: 'PROVIDER_TEMPORARILY_REJECTED'});
const CATEGORY = new Map(Object.entries(QQ_REJECTIONS).flatMap(([category, codes]) => codes.map(code => [code, category])));
const ID = value => typeof value === 'string' && /^[A-Za-z0-9_+=:.\/~\-]{1,1024}$/u.test(value);
const reasonCode = value => typeof value === 'string' && /^[a-z0-9_]{1,64}$/u.test(value) ? value : undefined;

export const qqNativeScope = request => request.mode === 'compose' && request.message.to.length === 1 &&
  !request.message.cc.length && !request.message.attachments.length;

const nativeMessage = request => ({account_address: request.account_address, to: request.message.to, cc: [], subject: request.message.subject, text: request.message.body.content});

// NATIVE_PREFLIGHT_CODE: the page waits up to 5 s for the Reader and account.
async function preflight(request) {
  const deadline = Date.now() + 5000;
  for (;;) {
    const reader = await waitReader('nativeSendPreflight', Math.max(0, deadline - Date.now()));
    if (!reader) return {reason: 'reader_unavailable'};
    let value;
    try {
      value = await reader.nativeSendPreflight({account_address: request.account_address});
    } catch (error) {
      const code = String(error?.code || 'reader_error').slice(0, 64);
      if (code !== 'email_account_identity_unavailable' || Date.now() >= deadline) return {error: code};
      await delay(100);
      continue;
    }
    if (value?.ready === true && value.provider === 'qq_mail' && value.account_address === request.account_address.toLowerCase() &&
        value.template_version === QQ_TEMPLATE && typeof value.token === 'string' && /^[0-9]{1,15}:[a-z0-9]{1,32}$/u.test(value.token)) return {ticket: value};
    return {reason: reasonCode(value?.reason) ?? 'preflight_invalid'};
  }
}

async function readerCall(method, value) {
  const reader = win().SparkClawMailReader;
  if (reader?.provider !== 'qq_mail' || reader.version !== '0.2.0' || typeof reader[method] !== 'function') return {outcome: 'refused_before_request', reason: 'reader_unavailable'};
  try { return await reader[method](value); } catch (error) { return {outcome: 'unknown', reason: 'reader_' + String(error?.code || 'error').slice(0, 64)}; }
}

// The pending path's single bounded Sent lookup (App-CLI proof checks).
export async function qqLookup(request, dispatchedAt, messageid) {
  if (request.message.to.length !== 1 || request.message.cc.length || !Number.isSafeInteger(dispatchedAt)) return {reason: 'lookup_unavailable'};
  const found = await readerCall('nativeSendLookup', {account_address: request.account_address, to: request.message.to,
    subject: request.message.subject, ...(messageid ? {messageid} : {}), dispatched_at_ms: dispatchedAt});
  const proof = found?.proof;
  if (found?.outcome === 'sent' && ID(found.provider_message_id) && proof?.source && proof.provider_message_id === found.provider_message_id &&
      proof.folder === 'sent' && proof.fresh === true && (messageid ? proof.response_message_id === messageid : proof.response_message_id === undefined)) {
    return {provider_message_id: found.provider_message_id};
  }
  return {reason: reasonCode(found?.reason) ?? 'not_found'};
}

export async function qqNativeSend(request, ctx) {
  const checked = await preflight(request);
  if (!checked.ticket) {
    if (['email_login_required', 'email_account_identity_mismatch', 'email_account_identity_unavailable'].includes(checked.error)) throw new MailError(checked.error);
    // App-CLI recovered by navigating the task page; a page script cannot
    // navigate its own document, so the page is reported unavailable.
    throw new MailError('email_provider_unavailable');
  }
  const dispatchedAt = await ctx.submit();
  const value = await readerCall('nativeSendDispatch', {...nativeMessage(request), token: checked.ticket.token}) ?? {outcome: 'unknown', reason: 'controller'};
  if (value.outcome === 'sent' && value.provider === 'qq_mail' && value.template_version === QQ_TEMPLATE && ID(value.mailid) && ID(value.messageid)) {
    return ctx.sent(RECEIPT_PROVIDER_MESSAGE_ID ? {provider_message_id: value.mailid} : {});
  }
  const code = value.outcome === 'provider_code' && Number.isSafeInteger(value.provider_code) ? value.provider_code : undefined;
  const category = code === undefined ? undefined : CATEGORY.get(code);
  if (category) return ctx.rejected({reason: REASONS[category], provider_code: code});
  // Pending confirmation: one separate Sent lookup, never a resend.
  const messageid = ID(value.messageid) ? value.messageid : undefined;
  const found = await qqLookup(request, dispatchedAt, messageid);
  if (found.provider_message_id) return ctx.sent({provider_message_id: found.provider_message_id});
  return ctx.unknown(reasonCode(value.reason) ?? (code !== undefined ? 'provider_code' : 'unknown'));
}

// lib/qqmail-send-proof.mjs, with Playwright's :text-is() as an exact filter.
const sentFolders = () => [...win().document.querySelectorAll('.frame-sidebar-menu .sidebar-menu-text')].filter(node => visible(node) && /^(Sent|已发送)$/u.test(node.textContent.trim()));
const sentRows = () => [...win().document.querySelectorAll('.mail-list-page-item[data-mailid]')].filter(visible);
const onSentList = () => /^#\/list\/3(?:$|[/?])/u.test(win().location.hash) && win().document.querySelector('.mail-list-page');
const inboxFolders = () => [...win().document.querySelectorAll('.frame-sidebar-menu .sidebar-menu-text')].filter(node => visible(node) && /^(Inbox|收件箱)$/u.test(node.textContent.trim()));
const onInboxList = () => /^#\/list\/1(?:$|[/?])/u.test(win().location.hash) && win().document.querySelector('.mail-list-page');
const REPLY_CONTROL = /^(Reply|回复)$/u;
const toolbarReply = bar => [...bar.querySelectorAll('button,[role="button"],[data-a11y="button"],.xmail-ui-btn,a')]
  .filter(node => visible(node) && REPLY_CONTROL.test((node.getAttribute('aria-label') || node.innerText || node.textContent || '').trim()));

// App-CLI's openNativeReplyTarget opened the source message before the reply
// editor; the network reads do not. Open the exact inbox row in QQ's own
// reader (the route stays #/list/1) and wait for its single Reply control.
// The editor phase then proves the link through QQ's own replyMailId.
async function openReplyTarget(request) {
  const target = request.reply_target;
  if (target.folder !== 'inbox' || !ID(target.provider_message_id)) throw new MailError('email_reply_target_unverified');
  const row = () => [...win().document.querySelectorAll('.mail-list-page-item[data-mailid]')]
    .find(node => node.getAttribute('data-mailid') === target.provider_message_id && visible(node));
  if (!onInboxList() || !row()) {
    if (!await waitFor(() => inboxFolders().length === 1, 5000)) throw new MailError('email_reply_target_unverified');
    click(inboxFolders()[0]);
  }
  // Only the first inbox page is searched; an older message stays unverified.
  const found = await waitFor(() => onInboxList() && row(), 10000);
  if (!found) throw new MailError('email_reply_target_unverified');
  click(found);
  const opened = await waitFor(() => {
    const bars = [...win().document.querySelectorAll('.mail-list-page-toolbar')].filter(visible);
    return bars.length === 1 && visible(win().document.querySelector('.mail-list-page-reader')) && toolbarReply(bars[0]).length === 1;
  }, 10000);
  if (!opened) throw new MailError('email_reply_target_unverified');
}

async function openSentFolder() {
  const ready = await waitFor(() => sentFolders().length === 1, 5000);
  if (!ready) throw new MailError('email_send_precondition_failed');
  click(sentFolders()[0]);
}

async function sentBaseline() {
  return waitFor(() => onSentList() ? {ids: sentRows().map(row => row.getAttribute('data-mailid'))} : null, 5000);
}

async function sentEvidence(baseline, subject) {
  const expected = await sha256Hex(subject);
  const found = await waitFor(async () => {
    const rows = sentRows(), first = rows[0], id = first?.getAttribute('data-mailid');
    if (!onSentList() || visible(win().document.querySelector('.mail-compose-page')) || !id || baseline.includes(id) ||
        !(baseline.length === 0 ? rows.length === 1 : rows[1]?.getAttribute('data-mailid') === baseline[0])) return null;
    return await sha256Hex(first.querySelector('.mail-subject')?.textContent ?? '') === expected ? {provider_message_id: id} : null;
  }, 5000);
  return found;
}

export async function qqDomSend(request, ctx) {
  const session = createSession('qq_mail');
  await verifySendAccount(request.account_address);
  await openSentFolder();
  const baseline = await sentBaseline();
  if (!Array.isArray(baseline?.ids) || baseline.ids.length > 1000 || baseline.ids.some(id => typeof id !== 'string' || !id || id.length > 1024)) throw new MailError('email_send_precondition_failed');
  let dispatchedAt;
  try {
    if (request.mode !== 'compose') await openReplyTarget(request);
    await prepareDraft(session, request);
    prepareAttachmentUpload(session.state, ctx.files);
    await uploadAttachments(session.state, ctx.files);
    await verifyDraft(session, request);
    await verifyAttachments(session.state, ctx.files);
    dispatchedAt = await ctx.submit();
  } catch (error) {
    await discardDraft(session);
    throw error;
  }
  markAttempted(session);
  click(session.state.send);
  try {
    const listed = () => visible(win().document.querySelector('.mail-list-page')) && !visible(win().document.querySelector('.mail-compose-page'));
    if (!await waitFor(listed, 15000)) return await fallback();
    await openSentFolder();
    const proof = await sentEvidence(baseline.ids, request.message.subject);
    if (proof) return ctx.sent(ID(proof.provider_message_id) ? {provider_message_id: proof.provider_message_id} : {});
  } catch { /* Only the Sent proof or the lookup can confirm; never resend. */ }
  return await fallback();
  async function fallback() {
    const found = await qqLookup(request, dispatchedAt);
    return found.provider_message_id ? ctx.sent({provider_message_id: found.provider_message_id}) : ctx.unknown('sent_unconfirmed');
  }
}

export async function qqReconcile(request, marker) {
  const found = await qqLookup(request, marker.at);
  return found.provider_message_id ? {provider_message_id: found.provider_message_id} : null;
}
