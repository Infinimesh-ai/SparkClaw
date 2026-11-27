// Outlook send through OWA's own "create and send" service call (CreateItem,
// MessageDisposition SendAndSaveCopy), as the mail-collection outlook-compose
// executor 0.2.x does live: the site's request stack adds authorization, the
// canary and mailbox routing; the function lives in the lazy
// MailComposeActions group and is recognized by its own source literals. A
// contract change stops before any request. `From` uses Exchange's
// single-recipient `{Mailbox}` shape (a flat From is sent "on behalf of").
// Replies keep threading by In-Reply-To/References from the target's own
// original. App-CLI's DOM flow needed trusted input (its Outlook attachment
// chooser and reply editor), so attachments are refused before any effect.
import {MailError, base64ToBytes, host, messageIDHeader, ORIGINAL_LIMIT_BYTES} from '../common.mjs';
import {verifySendAccount, waitReader, win} from './page.mjs';

let runtime = null, identity = null, createAndSend = null;
const changed = () => new MailError('email_page_contract_changed');

function owa() {
  const page = win();
  if (!runtime) {
    if (!Array.isArray(page.webpackChunkOwa)) throw new MailError('email_provider_unavailable');
    page.webpackChunkOwa.push([['sparkclaw_mail_send_' + Math.random().toString(36).slice(2)], {}, require => { runtime = require; }]);
  }
  if (typeof runtime !== 'function' || !runtime.m || typeof runtime.e !== 'function') { runtime = null; throw changed(); }
  return runtime;
}

const source = value => Function.prototype.toString.call(value);

// Only the site's known mailbox/config getters; arbitrary modules never run.
function find(require, text, exclude = '') {
  const literals = Array.isArray(text) ? text : [text];
  const found = [];
  for (const [id, factory] of Object.entries(require.m || {})) {
    if (!literals.every(item => source(factory).includes(item))) continue;
    for (const value of Object.values(require(id) || {})) {
      if (typeof value !== 'function') continue;
      const own = source(value);
      if (literals.every(item => own.includes(item)) && (!exclude || !own.includes(exclude)) && !found.includes(value)) found.push(value);
    }
  }
  if (found.length !== 1) throw changed();
  return found[0];
}

function nativeIdentity(account) {
  const require = owa();
  identity ??= {mailbox: find(require, 'Global settings account lacks MailboxInfo', 'No account is selected'), configuration: find(require, 'AccountScopeUserSettingsMissing')};
  identity.defaultFrom ??= find(require, ['SendAddressDefault', 'DefaultFromAddress', 'MailboxType:"Mailbox"', 'RoutingType:"SMTP"']);
  const info = identity.mailbox(), session = identity.configuration(info)?.SessionSettings;
  // Shared or delegated mailboxes are out of scope (mail-collection rule).
  if (info?.type !== 'UserMailbox' || info.isExplicitLogon || session?.IsExplicitLogon) throw new MailError('email_account_identity_mismatch');
  const owner = typeof session?.UserEmailAddress === 'string' ? session.UserEmailAddress.toLowerCase() : '';
  if (!owner) throw new MailError('email_account_identity_unavailable');
  if (owner !== account.toLowerCase()) throw new MailError('email_account_identity_mismatch');
  const sender = identity.defaultFrom(info);
  if (sender?.RoutingType !== 'SMTP' || sender?.MailboxType !== 'Mailbox' || typeof sender.EmailAddress !== 'string') throw changed();
  return {owner, info, sender};
}

async function composeService() {
  const require = owa();
  if (createAndSend) return createAndSend;
  const sources = Object.keys(require.m).map(id => source(require.m[id]));
  const marker = '{name:"MailComposeActions"', groups = [];
  for (const code of sources) {
    for (let at = code.indexOf(marker); at >= 0; at = code.indexOf(marker, at + 1)) {
      const head = code.slice(Math.max(0, at - 1000), at), body = head.slice(head.lastIndexOf('()=>'));
      if (!head.includes('()=>') || /[;{}]/u.test(body)) continue;
      groups.push([...body.matchAll(/\.e\((\d+)\)/gu)].map(match => Number(match[1])));
    }
  }
  if (!groups.length) throw changed();
  // Loading the compose group's code runs no mailbox action.
  try { await Promise.all([...new Set(groups.flat())].map(id => require.e(id))); } catch { throw changed(); }
  const literals = ['SendAndSaveCopy', '"PostItem:#Exchange"', 'ReturnOnlyInternetMessageId'], found = [];
  for (const [id, factory] of Object.entries(require.m)) {
    if (!literals.every(text => source(factory).includes(text))) continue;
    for (const value of Object.values(require(id) || {})) {
      if (typeof value === 'function' && !found.includes(value) && literals.every(text => source(value).includes(text))) found.push(value);
    }
  }
  if (found.length !== 1) throw changed();
  return (createAndSend = found[0]);
}

// The target's RFC Message-ID from its own original (Reader, read-only).
async function replyMessageID(request) {
  const target = request.reply_target;
  if (target.folder !== 'inbox') throw new MailError('email_reply_target_unverified');
  const reader = await waitReader('prepareRetainedOriginal');
  if (!reader) throw new MailError('email_network_capability_unavailable');
  let prepared;
  try {
    prepared = await reader.prepareRetainedOriginal({account_address: request.account_address, provider_message_id: target.provider_message_id,
      provider_selection_id: target.provider_selection_id, ...(target.provider_native_id ? {provider_native_id: target.provider_native_id} : {}), folder: 'inbox'});
  } catch (error) {
    if (['email_login_required', 'email_account_identity_mismatch', 'email_account_identity_unavailable'].includes(error?.code)) throw new MailError(error.code);
    throw new MailError('email_reply_target_unverified');
  }
  if (prepared?.provider_message_id !== undefined && prepared.provider_message_id !== target.provider_message_id) throw new MailError('email_reply_target_unverified');
  let bytes;
  try {
    if (prepared && Object.hasOwn(prepared, 'inline_base64')) bytes = base64ToBytes(prepared.inline_base64);
    else {
      const anchor = host().window.document?.querySelector(prepared?.selector);
      if (!anchor?.href?.startsWith('blob:')) throw new Error('anchor');
      bytes = new Uint8Array(await (await fetch(anchor.href)).arrayBuffer());
    }
  } catch { throw new MailError('email_reply_target_unverified'); }
  if (bytes.length !== prepared.bytes || bytes.length < 1 || bytes.length > ORIGINAL_LIMIT_BYTES) throw new MailError('email_reply_target_unverified');
  let id;
  try { id = messageIDHeader(bytes); } catch { id = null; } finally { bytes.fill(0); }
  if (typeof id !== 'string' || !/^<[^\s<>]{1,995}>$/u.test(id)) throw new MailError('email_reply_target_unverified');
  return id;
}

export async function outlookSend(request, ctx) {
  if (request.message.attachments.length) throw new MailError('email_attachment_control_unavailable');
  await verifySendAccount(request.account_address);
  const inReplyTo = request.mode === 'compose' ? null : await replyMessageID(request);
  const service = await composeService();
  const {info, sender} = nativeIdentity(request.account_address);
  const recipient = email => ({Name: email, EmailAddress: email, MailboxType: 'OneOff', RoutingType: 'SMTP'});
  const item = {
    __type: 'Message:#Exchange', Subject: request.message.subject,
    Body: {__type: 'BodyContentType:#Exchange', BodyType: 'Text', Value: request.message.body.content},
    ToRecipients: request.message.to.map(recipient), CcRecipients: request.message.cc.map(recipient), BccRecipients: [],
    From: {Mailbox: {Name: sender.EmailAddress.toLowerCase() === request.account_address.toLowerCase() && sender.Name ? sender.Name : request.account_address,
      EmailAddress: request.account_address, RoutingType: 'SMTP', MailboxType: 'OneOff'}},
    ...(inReplyTo ? {InReplyTo: inReplyTo, References: inReplyTo} : {}),
  };
  await ctx.submit();
  let body;
  try {
    // (item, shape, send, timeFormat, returnOnlyInternetMessageId, irm, folder,
    //  remoteExecute, suppressReadReceipt, suppressMarkRead, mailboxInfo)
    body = await service(item, undefined, true, undefined, true, undefined, null, undefined, false, false, info);
  } catch {
    return ctx.unknown('request_failed');
  }
  const items = body?.ResponseMessages?.Items;
  if (!Array.isArray(items) || items.length !== 1) return ctx.unknown('response_format');
  // Gateway lists no Outlook rejection codes, so a refusal proves nothing.
  if (items[0]?.ResponseClass !== 'Success') return ctx.unknown('provider_rejected');
  try { nativeIdentity(request.account_address); } catch { return ctx.unknown('account_after_response'); }
  return ctx.sent({});
}

export async function outlookReconcile() {
  return null;
}
