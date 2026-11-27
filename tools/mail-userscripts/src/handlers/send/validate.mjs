// Managed send input, ported from App-CLI lib/managed-send.mjs
// `validateManagedSend` and lib/workspace-attachments.mjs `validateAttachments`
// (bcc5550). Attachments carry Gateway's loopback URL instead of a staged path
// (contract §7). Every failure is `email_send_invalid_input` except the
// attachment codes App-CLI used.
import {MailError, exactKeys, sha256Hex} from '../common.mjs';

export const ATTACHMENT_COUNT = 5;
export const ATTACHMENT_BYTES = 10 << 20;
const BODY_BYTES = 204800;
const ID = /^[A-Za-z0-9_+=:.\/~\-]{1,1024}$/u;
const TOKEN = /^[a-f0-9]{16,256}$/u;

const invalid = () => new MailError('email_send_invalid_input');
const bytes = value => new TextEncoder().encode(value).length;
const address = value => typeof value === 'string' && value.length <= 320 &&
  /^[^\s<>@\x00-\x1f]+@[^\s<>@\x00-\x1f]+\.[^\s<>@\x00-\x1f]+$/u.test(value);

export function canonicalAddress(value) {
  const at = value.lastIndexOf('@');
  return value.slice(0, at) + '@' + value.slice(at + 1).toLowerCase();
}

// `http://127.0.0.1:<port>/mail-attachments/<operation_id>/<index>?token=<hex>`.
// The operation segment may arrive percent-encoded (`:` is legal either way).
export function attachmentURLValid(url, operationId, index) {
  if (typeof url !== 'string' || url.length > 2048) return false;
  const match = /^http:\/\/127\.0\.0\.1:([1-9][0-9]{0,4})\/mail-attachments\/([A-Za-z0-9._:%-]{1,400})\/(0|[1-9][0-9]?)\?token=([a-f0-9]+)$/u.exec(url);
  if (!match || Number(match[1]) > 65535 || Number(match[3]) !== index || !TOKEN.test(match[4])) return false;
  let segment;
  try { segment = decodeURIComponent(match[2]); } catch { return false; }
  return segment === operationId;
}

function validateAttachments(value, mode, operationId) {
  if (value === undefined) return [];
  if (!Array.isArray(value) || value.length > ATTACHMENT_COUNT) throw new MailError('email_attachment_invalid');
  let total = 0;
  const names = [];
  return value.map((item, index) => {
    if (!exactKeys(item, ['name', 'size_bytes', 'sha256', 'url']) ||
        typeof item.name !== 'string' || !item.name || bytes(item.name) > 255 ||
        /[\\/:\x00-\x1f\x7f]/u.test(item.name) || item.name.startsWith('.') ||
        !Number.isSafeInteger(item.size_bytes) || item.size_bytes < 0 ||
        typeof item.sha256 !== 'string' || !/^sha256:[a-f0-9]{64}$/u.test(item.sha256) ||
        !(mode === 'reconcile' && item.url === '') && !attachmentURLValid(item.url, operationId, index)) throw new MailError('email_attachment_invalid');
    // Providers show attachment cards by name; equal names cannot be bound
    // to their verified bytes (App-CLI rejected equal staged paths).
    if (names.includes(item.name)) throw new MailError('email_attachment_invalid');
    names.push(item.name);
    total += item.size_bytes;
    if (total > ATTACHMENT_BYTES) throw new MailError('email_attachment_limit');
    return {name: item.name, size_bytes: item.size_bytes, sha256: item.sha256, url: item.url};
  });
}

function validReplyTarget(target, account) {
  // App-CLI's exact target, plus the two optional capture identities Gateway's
  // EmailCaptureTarget may carry (`omitempty`); both are bounded identifiers.
  if (!exactKeys(target, ['account_address', 'provider_message_id', 'provider_selection_id', 'folder', 'subject'], ['provider_thread_id', 'provider_native_id', 'received_at'])) return false;
  if (typeof target.account_address !== 'string' || !address(target.account_address) || canonicalAddress(target.account_address) !== canonicalAddress(account)) return false;
  if (['provider_message_id', 'provider_selection_id'].some(key => typeof target[key] !== 'string' || !ID.test(target[key]))) return false;
  if (target.provider_thread_id !== undefined && (typeof target.provider_thread_id !== 'string' || !ID.test(target.provider_thread_id))) return false;
  if (target.provider_native_id !== undefined && (typeof target.provider_native_id !== 'string' || !ID.test(target.provider_native_id))) return false;
  if (target.received_at !== undefined && (typeof target.received_at !== 'string' || target.received_at.length > 40 || !Number.isFinite(Date.parse(target.received_at)))) return false;
  if (!['inbox', 'sent', 'all'].includes(target.folder) && !/^qq:[1-9][0-9]{3,9}$/u.test(target.folder)) return false;
  return typeof target.subject === 'string' && target.subject.length <= 4000;
}

// App-CLI: sha256 of JSON.stringify({to, cc}) over the caller's own arrays.
export async function recipientDigest(to, cc) {
  return 'sha256:' + await sha256Hex(JSON.stringify({to, cc}));
}

export async function validateSend(input, provider, operationId) {
  if (!exactKeys(input, ['schema_version', 'operation', 'invocation_id', 'provider', 'account', 'message', 'account_address'], ['mode', 'reply_target']) ||
      input.schema_version !== 1 || input.operation !== 'send' || input.provider !== provider || input.account !== 'default' ||
      typeof input.invocation_id !== 'string' || !/^[A-Za-z0-9._:-]{1,128}$/u.test(input.invocation_id)) throw invalid();
  const mode = input.mode ?? 'compose', m = input.message;
  if (!address(input.account_address) || !['compose', 'reply', 'reply_all', 'reconcile'].includes(mode) ||
      !exactKeys(m, ['to', 'body'], ['cc', 'subject', 'attachments']) || !Array.isArray(m.to) || !m.to.length || m.to.length > 100 ||
      m.cc !== undefined && !Array.isArray(m.cc) || (m.cc ?? []).length > 100 || m.to.length + (m.cc ?? []).length > 100 ||
      [...m.to, ...m.cc ?? []].some(value => !address(value))) throw invalid();
  const recipients = [...m.to, ...m.cc ?? []].map(canonicalAddress);
  if (new Set(recipients).size !== recipients.length) throw invalid();
  if (!exactKeys(m.body, ['format', 'content']) || m.body.format !== 'text' || typeof m.body.content !== 'string' ||
      !m.body.content.trim() || m.body.content.includes('\0') || bytes(m.body.content) > BODY_BYTES ||
      typeof (m.subject ?? '') !== 'string' || /[\r\n\0]/u.test(m.subject ?? '') || [...m.subject ?? ''].length > 998) throw invalid();
  // sendManagedMail: a managed send always has a subject.
  if (!(m.subject ?? '').trim()) throw invalid();
  if (mode === 'compose' && input.reply_target !== undefined) throw invalid();
  if (mode !== 'compose' && mode !== 'reconcile' || mode === 'reconcile' && input.reply_target !== undefined) {
    if (!validReplyTarget(input.reply_target, input.account_address)) throw invalid();
  }
  const attachments = validateAttachments(m.attachments, mode, operationId);
  return {
    invocation_id: input.invocation_id, provider, mode,
    account_address: canonicalAddress(input.account_address),
    ...(input.reply_target !== undefined ? {reply_target: {...input.reply_target}} : {}),
    message: {to: [...m.to], cc: [...m.cc ?? []], subject: m.subject ?? '', body: {format: 'text', content: m.body.content}, attachments},
    recipient_digest: await recipientDigest(m.to, m.cc ?? []),
  };
}
