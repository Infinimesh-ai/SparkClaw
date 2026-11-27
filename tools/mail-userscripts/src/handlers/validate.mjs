// Input validation ported from App-CLI lib/read-capture.mjs
// (`validateCaptureInput`, `validateMailTarget`, identities). Hashing uses
// crypto.subtle, so the validators that need it are async.
import {fail, exactKeys, sha256Hex, INVOCATION_ID} from './common.mjs';
import {receiptTimeNanos} from '../reader/lib/receipt-time.mjs';
import {sentMatchQuery} from '../reader/lib/sent-match.mjs';

export const CAPTURE_PARTS_LIMIT = 20;
const scopePattern = /^[a-f0-9]{64}$/u;
const datePathPattern = /^\d{4}\/(?:0[1-9]|1[0-2])\/(?:0[1-9]|[12]\d|3[01])$/u;
const addressPattern = /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/u;
const idPattern = /^[A-Za-z0-9_+=:.\/~\-]{1,1024}$/u;
export const RECEIVED_AT = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)$/u;
const byteLength = value => new TextEncoder().encode(value).length;

export const validBatchLimit = value => Number.isInteger(value) && value >= 1 && value <= 100;
export const validContinuation = value => typeof value === 'string' && (value === '' || /^(?:[a-f0-9]{64}:[1-9][0-9]{0,3}|(?:q1|n1):[A-Za-z0-9_-]{1,1000})$/u.test(value));

export function validAddress(value) {
  return typeof value === 'string' && value.length <= 320 && !/[\x00-\x20\x7f]/u.test(value) && addressPattern.test(value);
}

// Every non-date segment is an exact equality against a value the caller holds.
export function captureDatePath(manifestPath, ownerScope, identity, captureID) {
  const parts = String(manifestPath ?? '').split('/');
  if (parts.length !== 10 || parts[0] !== 'email' || parts[4] !== ownerScope || parts[5] !== identity.mailbox_id ||
      parts[6] !== identity.mail_id || parts[7] !== 'source' || parts[8] !== captureID || parts[9] !== 'capture.json') return null;
  const datePath = parts.slice(1, 4).join('/');
  return datePathPattern.test(datePath) ? datePath : null;
}

// Shape checks of App-CLI `accountIdentity`, without the derived hashes.
export function messageIdentity(message) {
  const account = message?.account_address;
  const id = message?.provider_message_id;
  if (typeof account !== 'string' || !addressPattern.test(account) || account.length > 320 ||
      typeof id !== 'string' || !id || byteLength(id) > 1024 || /[\r\n\0]/u.test(id)) fail('email_capture_invalid');
  return {account_address: account.toLowerCase(), provider_message_id: id};
}

export async function accountIdentity(provider, message) {
  const {provider_message_id: id} = messageIdentity(message);
  const mailboxID = `mb_${(await sha256Hex(`${provider}\0${message.account_address.toLowerCase()}`)).slice(0, 32)}`;
  return {account_address: message.account_address, provider_message_id: id, mailbox_id: mailboxID,
    mail_id: `mail_${(await sha256Hex(`${mailboxID}\0${id}`)).slice(0, 32)}`};
}

// App-CLI `selectionIdentity`.
export function selectionIdentity(message) {
  const id = message?.provider_selection_id ?? message?.provider_message_id;
  const account = message?.account_address;
  if (typeof account !== 'string' || !addressPattern.test(account) || account.length > 320 ||
      typeof id !== 'string' || !id || byteLength(id) > 2048 || /[\r\n\0]/u.test(id)) fail('email_capture_invalid');
  return {account_address: account.toLowerCase(), provider_selection_id: id, ...(message.folder ? {folder: message.folder} : {})};
}

export async function validateMailTarget(target) {
  if (!target || typeof target !== 'object' || Array.isArray(target) || Object.keys(target).some(key => !['account_address', 'provider_message_id', 'provider_selection_id', 'provider_thread_id', 'provider_native_id', 'received_at', 'folder', 'recovery_capture'].includes(key)) ||
      !validAddress(target.account_address) ||
      [target.provider_message_id, target.provider_selection_id, ...(target.provider_thread_id === undefined ? [] : [target.provider_thread_id]), ...(target.provider_native_id === undefined ? [] : [target.provider_native_id])].some(id => typeof id !== 'string' || !idPattern.test(id)) ||
      target.folder !== undefined && !['inbox', 'sent', 'all'].includes(target.folder) && !/^qq:[1-9][0-9]{3,9}$/u.test(target.folder) && !/^outlook:[A-Za-z0-9_+=:.\/~\-]{1,1024}$/u.test(target.folder) ||
      target.received_at !== undefined && (typeof target.received_at !== 'string' || !RECEIVED_AT.test(target.received_at) || !Number.isFinite(Date.parse(target.received_at)))) fail('invalid_request');
  if (target.recovery_capture) {
    const v = target.recovery_capture;
    if (typeof v.manifest_json !== 'string' || byteLength(v.manifest_json) > 64 << 10 || !v.manifest_json || v.purged_at || v.purge_reason ||
        `sha256:${await sha256Hex(v.manifest_json)}` !== v.manifest_sha256 || !/^sha256:[a-f0-9]{64}$/u.test(v.original_sha256) || !/^cap_[a-f0-9]{32}$/u.test(v.id)) fail('invalid_request');
  }
}

export async function validateCaptureInput(input, provider) {
  const keys = ['schema_version', 'operation', 'invocation_id', 'provider', 'account', 'owner_scope'];
  if (input?.operation === 'read' && Object.hasOwn(input, 'sent_match')) {
    if (provider !== 'gmail') fail('email_network_capability_unavailable');
    try { sentMatchQuery(input.sent_match); } catch { fail('invalid_request'); }
    if (!validAddress(input.account_address)) fail('invalid_request');
    keys.push('sent_match', 'account_address');
  }
  if (input?.operation === 'capture') keys.push('target');
  if (input?.operation === 'discover' && Object.hasOwn(input, 'discovery')) keys.push('discovery');
  if (input?.operation === 'collect_page') keys.push('discovery');
  if (input?.operation === 'enumerate_thread') keys.push('thread', 'continuation', 'limit');
  if (input?.operation === 'mark_read') keys.push('target', 'committed_capture');
  if (!input || typeof input !== 'object' || Object.keys(input).length !== keys.length ||
      keys.some(key => !Object.hasOwn(input, key)) || input.schema_version !== 1 || !['read', 'discover', 'capture', 'enumerate_thread', 'mark_read', 'collect_page'].includes(input.operation) ||
      input.provider !== provider || input.account !== 'default' || typeof input.owner_scope !== 'string' || !scopePattern.test(input.owner_scope) ||
      typeof input.invocation_id !== 'string' || !INVOCATION_ID.test(input.invocation_id)) fail('invalid_request');
  if (input.operation === 'collect_page' && input.discovery?.limit > 50) fail('invalid_request');
  if (input.operation === 'collect_page' && (!['time_range', 'change_cursor'].includes(input.discovery?.provider_mode) || input.discovery.continuation !== '')) fail('invalid_request');
  if (['capture', 'mark_read'].includes(input.operation)) await validateMailTarget(input.target);
  if (Object.hasOwn(input, 'discovery')) {
    const d = input.discovery;
    if (!d || typeof d !== 'object' || ['account_address', 'continuation', 'lane', 'limit'].some(key => !Object.hasOwn(d, key)) ||
        Object.keys(d).some(key => !['account_address', 'continuation', 'interval_end', 'interval_start', 'lane', 'limit', 'provider_mode', 'retry_targets', 'skip_provider_message_ids'].includes(key)) ||
        ['interval_start', 'interval_end'].some(key => Object.hasOwn(d, key) && typeof d[key] !== 'string') ||
        d.lane !== 'recent_inbound' || !validContinuation(d.continuation) || !validBatchLimit(d.limit)) fail('invalid_request');
    if (d.provider_mode !== undefined && !['change_cursor', 'time_range'].includes(d.provider_mode)) fail('invalid_request');
    if (d.retry_targets !== undefined && (!Array.isArray(d.retry_targets) || d.retry_targets.length > 50)) fail('invalid_request');
    for (const target of d.retry_targets ?? []) await validateMailTarget(target);
    if (d.skip_provider_message_ids !== undefined && (!Array.isArray(d.skip_provider_message_ids) || d.skip_provider_message_ids.length > 100 || new Set(d.skip_provider_message_ids).size !== d.skip_provider_message_ids.length)) fail('invalid_request');
    for (const id of d.skip_provider_message_ids ?? []) {
      if (typeof id !== 'string' || !idPattern.test(id) || (d.retry_targets ?? []).some(target => target.provider_message_id === id)) fail('invalid_request');
    }
    await validateMailTarget({account_address: d.account_address, provider_message_id: 'check', provider_selection_id: 'check'});
    const start = receiptTimeNanos(d.interval_start), end = receiptTimeNanos(d.interval_end);
    if (start === null || end === null || start === receiptTimeNanos('0001-01-01T00:00:00Z') || start >= end) fail('invalid_request');
  }
  if (input.operation === 'enumerate_thread') {
    const target = input.thread;
    if (!target || typeof target !== 'object' || Object.keys(target).sort().join(',') !== 'account_address,folder,provider_selection_id,provider_thread_id' ||
        !validContinuation(input.continuation) || !validBatchLimit(input.limit)) fail('invalid_request');
    await validateMailTarget({...target, provider_message_id: target.provider_selection_id});
  }
  if (input.operation === 'mark_read') {
    const receipt = input.committed_capture;
    if (!receipt || typeof receipt !== 'object' || Object.keys(receipt).sort().join(',') !== 'attachments_count,capture_id,mail_id,mailbox_id,manifest_path,manifest_sha256,read_state' ||
        typeof receipt.manifest_sha256 !== 'string' || !/^sha256:[a-f0-9]{64}$/u.test(receipt.manifest_sha256) ||
        !/^cap_[a-f0-9]{32}$/u.test(receipt.capture_id) || !Number.isInteger(receipt.attachments_count) || receipt.attachments_count < 0 || receipt.attachments_count > CAPTURE_PARTS_LIMIT ||
        !['read', 'unread', 'unknown'].includes(receipt.read_state)) fail('invalid_request');
    const identity = await accountIdentity(provider, input.target);
    if (receipt.mailbox_id !== identity.mailbox_id || receipt.mail_id !== identity.mail_id ||
        !captureDatePath(receipt.manifest_path, input.owner_scope, identity, receipt.capture_id)) fail('invalid_request');
  }
}

// Gateway's journal pin (contract §4.3).
export async function validatePinned(pinned) {
  if (!exactKeys(pinned, ['account_address', 'provider_message_id', 'provider_selection_id'], ['folder'])) fail('invalid_request');
  await validateMailTarget(pinned);
  return pinned;
}
