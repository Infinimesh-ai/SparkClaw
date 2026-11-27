// `send` handler (contract §5; design §7). Gateway owns the send ledger; the
// page keeps only the second guard: a marker written immediately before the
// irreversible submit. Once it is written, every outcome other than a provider
// receipt or a listed provider rejection is `unknown`, never an error.
import {MailError, constants, host, takeGatewayFields} from '../common.mjs';
import {validateSend} from './validate.mjs';
import {markRejected, markSent, markSubmitting, readMarker, pruneSendMarkers as prune} from './marker.mjs';
import {fetchAttachments, wipe} from './attachments.mjs';
import {qqDomSend, qqNativeScope, qqNativeSend, qqReconcile} from './qq.mjs';
import {gmailReconcile, gmailSend} from './gmail.mjs';
import {outlookReconcile, outlookSend} from './outlook.mjs';

// Pre-dispatch failures whose App-CLI codes Gateway maps to "outcome unknown"
// (the provider draft may have changed) but which App-CLI's send-recovery
// proves not sent: they become `not_sent` with `pre_dispatch`.
const PRE_DISPATCH = Object.freeze({
  email_attachment_upload_unverified: 'EMAIL_ATTACHMENT_UPLOAD_UNVERIFIED',
  email_attachment_upload_failed: 'EMAIL_ATTACHMENT_UPLOAD_FAILED',
  email_attachment_unverified: 'EMAIL_ATTACHMENT_UNVERIFIED',
});
const REASON = /^[a-z0-9_]{1,64}$/u;

const PROVIDERS = {
  qq_mail: {send: (request, ctx) => qqNativeScope(request) ? qqNativeSend(request, ctx) : qqDomSend(request, ctx), reconcile: qqReconcile, attachments: true},
  gmail: {send: gmailSend, reconcile: gmailReconcile, attachments: true},
  outlook: {send: outlookSend, reconcile: outlookReconcile, attachments: false},
};

const inFlight = new Set();

const base = digest => ({schema_version: 1, provider: constants().provider, recipient_digest: digest});
const unknown = (digest, reason) => ({...base(digest), status: 'unknown', ...(REASON.test(reason ?? '') ? {reason} : {})});
const sentResult = (digest, ids = {}) => ({...base(digest), status: 'sent',
  ...(ids.provider_message_id ? {provider_message_id: ids.provider_message_id} : {}),
  ...(ids.provider_thread_id ? {provider_thread_id: ids.provider_thread_id} : {})});

function parse(params) {
  try {
    return takeGatewayFields(params, ['operation_id']);
  } catch (error) {
    if (error instanceof MailError) throw new MailError('email_send_invalid_input');
    throw error;
  }
}

// A stored receipt counts only when it is this provider's `sent` for the same
// recipients; anything else marked is `unknown`.
function storedReceipt(marker, digest) {
  const receipt = marker?.state === 'sent' ? marker.receipt : null;
  return receipt?.schema_version === 1 && receipt.status === 'sent' && receipt.provider === constants().provider && receipt.recipient_digest === digest
    ? sentResult(digest, receipt) : null;
}

// Read-only. Never `not_sent`, never an error once the input is valid.
async function reconcile(request, operationId) {
  let marker;
  try { marker = await readMarker(operationId); } catch { return unknown(request.recipient_digest, 'marker_unavailable'); }
  const stored = storedReceipt(marker, request.recipient_digest);
  if (stored) return stored;
  if (marker?.state !== 'submitting') return unknown(request.recipient_digest, marker ? 'marker_' + marker.state : 'not_marked');
  let found = null;
  try { found = await PROVIDERS[request.provider].reconcile(request, marker); } catch { found = null; }
  if (!found) return unknown(request.recipient_digest, 'not_found');
  const result = sentResult(request.recipient_digest, found);
  try { await markSent(operationId, marker.at, result); } catch { /* Gateway holds the receipt. */ }
  return result;
}

async function send(params) {
  const {input, gateway} = parse(params);
  const operationId = gateway.operation_id;
  const request = await validateSend(input, constants().provider, operationId);
  const digest = request.recipient_digest;
  if (inFlight.has(operationId)) return unknown(digest, 'in_progress');
  inFlight.add(operationId);
  try {
    if (request.mode === 'reconcile') return await reconcile(request, operationId);
    let marker;
    try { marker = await readMarker(operationId); } catch { return {...base(digest), status: 'not_sent', pre_dispatch: {reason: 'BROWSER_EXTENSION_UNAVAILABLE'}}; }
    // Already marked: never touch the page again.
    if (marker) return storedReceipt(marker, digest) ?? unknown(digest, 'already_marked');
    const provider = PROVIDERS[request.provider];
    if (request.message.attachments.length && !provider.attachments) throw new MailError('email_attachment_control_unavailable');
    if (typeof host().GM_setValue !== 'function') return {...base(digest), status: 'not_sent', pre_dispatch: {reason: 'BROWSER_EXTENSION_UNAVAILABLE'}};
    const files = await fetchAttachments(request.message.attachments);
    let attemptedAt = null;
    const ctx = {
      files,
      // Writes the marker; the caller submits right after it resolves.
      async submit() {
        if (attemptedAt !== null) throw new MailError('email_send_precondition_failed');
        await markSubmitting(operationId).then(at => { attemptedAt = at; });
        return attemptedAt;
      },
      async sent(ids) {
        const result = sentResult(digest, ids);
        try { await markSent(operationId, attemptedAt, result); } catch { /* Gateway holds the receipt. */ }
        return result;
      },
      async rejected(rejection) {
        try { await markRejected(operationId, attemptedAt); } catch { /* The rejection is still the provider's. */ }
        return {...base(digest), status: 'not_sent', rejection};
      },
      unknown: reason => unknown(digest, reason),
    };
    try {
      return await provider.send(request, ctx);
    } catch (error) {
      if (attemptedAt !== null) return unknown(digest, 'after_submit');
      if (error instanceof MailError) {
        if (PRE_DISPATCH[error.code]) return {...base(digest), status: 'not_sent', pre_dispatch: {reason: PRE_DISPATCH[error.code]}};
        throw error;
      }
      // Nothing was submitted: the marker was never written.
      throw new MailError('email_send_precondition_failed');
    } finally {
      wipe(files);
    }
  } finally {
    inFlight.delete(operationId);
  }
}

export function sendHandlers() {
  return {send: params => send(params)};
}

export function pruneSendMarkers() {
  return prune();
}
