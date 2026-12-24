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
import {outlookChunkArray, findOutlookFunction} from '../../reader/outlook-runtime.mjs';

let runtime = null, runtimeChunks = null, identity = null, createAndSend = null;
const changed = () => new MailError('email_page_contract_changed');
const find = (...args) => { try { return findOutlookFunction(...args); } catch { throw changed(); } };

function owa() {
  const page = win();
  const chunks = outlookChunkArray(page);
  if (chunks !== runtimeChunks) { runtime = null; identity = null; createAndSend = null; runtimeChunks = chunks; }
  if (!runtime) {
    if (!chunks) throw new MailError('email_provider_unavailable');
    chunks.push([['sparkclaw_mail_send_' + Math.random().toString(36).slice(2)], {}, require => { runtime = require; }]);
  }
  if (typeof runtime !== 'function' || !runtime.m || typeof runtime.e !== 'function') { runtime = null; throw changed(); }
  return runtime;
}

const source = value => Function.prototype.toString.call(value);

// OWA can inline the default address selection or import it into the function
// that builds the SMTP mailbox. Qualify the actual import and its use together:
// there are several unrelated SMTP mailbox constructors on the same page.
function defaultFromGetter(require) {
  const settings = ['SendAddressDefault', 'DefaultFromAddress'];
  const smtp = ['MailboxType:"Mailbox"', 'RoutingType:"SMTP"'];
  const found = new Set();
  for (const [id, factory] of Object.entries(require.m)) {
    const code = source(factory);
    if (!smtp.every(text => code.includes(text))) continue;
    const selectors = new Set();
    for (const [, binding, dependency] of code.matchAll(/(?:^|[,\s])([\w$]+)=[\w$]+\((\d+)\)/gu)) {
      const getter = require.m[dependency];
      if (typeof getter === 'function' && settings.every(text => source(getter).includes(text))) selectors.add(binding);
    }
    if (!selectors.size && !settings.every(text => code.includes(text))) continue;
    for (const fn of Object.values(require(id) || {})) {
      if (typeof fn !== 'function') continue;
      const body = source(fn);
      if (!smtp.every(text => body.includes(text))) continue;
      const split = body.includes('EmailAddress:') && body.includes('UserDisplayName') &&
        [...body.matchAll(/(?<![\w$.])([\w$]+)\.A\([\w$]+\)/gu)].some(([, binding]) => selectors.has(binding));
      if (split || settings.every(text => body.includes(text))) found.add(fn);
    }
  }
  if (found.size !== 1) throw changed();
  return [...found][0];
}

function nativeIdentity(account) {
  const require = owa();
  identity ??= {mailbox: find(require, 'Global settings account lacks MailboxInfo', 'No account is selected'), configuration: find(require, 'AccountScopeUserSettingsMissing')};
  identity.defaultFrom ??= defaultFromGetter(require);
  const info = identity.mailbox(), session = identity.configuration(info)?.SessionSettings;
  // Shared or delegated mailboxes are out of scope (mail-collection rule).
  if (info?.type !== 'UserMailbox' || info.isExplicitLogon || session?.IsExplicitLogon) throw new MailError('email_account_identity_mismatch');
  const owner = typeof session?.UserEmailAddress === 'string' ? session.UserEmailAddress.toLowerCase() : '';
  if (!owner) throw new MailError('email_account_identity_unavailable');
  if (owner !== account.toLowerCase()) throw new MailError('email_account_identity_mismatch');
  const sender = identity.defaultFrom(info);
  if (sender?.RoutingType !== 'SMTP' || sender?.MailboxType !== 'Mailbox' || typeof sender.EmailAddress !== 'string' ||
      sender.EmailAddress.length > 320 || !/^[^\s<>@\x00-\x1f]+@[^\s<>@\x00-\x1f]+\.[^\s<>@\x00-\x1f]+$/u.test(sender.EmailAddress)) throw changed();
  return {owner, info, sender};
}

async function composeService() {
  const require = owa();
  if (createAndSend) return createAndSend;
  const sources = Object.keys(require.m).map(id => source(require.m[id]));
  const marker = '{name:"MailComposeActions"', chunks = new Set();
  for (const code of sources) {
    for (let at = code.indexOf(marker); at >= 0; at = code.indexOf(marker, at + 1)) {
      // Rspack emits .then(()=>n(module)) after Promise.all. Strip that
      // continuation before looking for the outer lazy loader's arrow.
      const head = code.slice(Math.max(0, at - 4096), at).replace(/\.then\(\(\)=>[\w$]+\(\d+\)\),$/u, ',');
      const body = head.slice(head.lastIndexOf('()=>'));
      if (!head.includes('()=>') || /[;{}]/u.test(body)) continue;
      for (const [, id] of body.matchAll(/\.e\((\d+)\)/gu)) chunks.add(Number(id));
    }
  }
  if (!chunks.size) throw changed();
  // Loading the compose group's code runs no mailbox action.
  try { await Promise.all([...chunks].map(id => require.e(id))); } catch { throw changed(); }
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
    // UserEmailAddress can be an internal Outlook identity. The native getter
    // selects the actual SMTP alias for this same verified mailbox.
    From: {Mailbox: {Name: typeof sender.Name === 'string' && sender.Name ? sender.Name : sender.EmailAddress,
      EmailAddress: sender.EmailAddress, RoutingType: 'SMTP', MailboxType: 'OneOff'}},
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
