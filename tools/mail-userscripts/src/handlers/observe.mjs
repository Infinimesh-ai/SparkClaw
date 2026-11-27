// Observer forwarding (contract §4.6). The Reader script installs App-CLI's
// page observer dormant with a bounded queue (`__sparkclawMailObserverFeed`);
// this module activates it and forwards observations with GM.mcp.report.
import {fail, host} from './common.mjs';
import {validCandidateTargets} from '../reader/mail-notification-rules.mjs';

const CHANGE_REASONS = new Set(['qq_inbound_envelope', 'gmail_topic_invalidation', 'outlook_delivery_change']);
const PLAIN_KINDS = new Set(['document', 'channel_open', 'channel_closed', 'liveness']);
const REASON = /^[a-z0-9_]{1,64}$/u;
export const OVERFLOW_REASON = 'buffer_overflow';

let forwarder = null;

// Test hook: a new document has a new forwarder.
export function resetForwarder() {
  forwarder?.stop?.();
  forwarder = null;
}

// Maps one page observation onto the reported value. Every sequence number the
// page used is forwarded, so Gateway can treat any sequence gap as a loss.
export function observation(observerID, value) {
  if (!value || typeof value !== 'object' || typeof value.document !== 'string' || !value.document || value.document.length > 64 ||
      !Number.isSafeInteger(value.sequence) || value.sequence < 1 || typeof value.account_ok !== 'boolean') return null;
  const base = {observer_id: observerID, document: value.document, sequence: value.sequence};
  if (PLAIN_KINDS.has(value.kind)) return {...base, kind: value.kind, account_ok: value.account_ok};
  if (value.kind === 'degraded') return {...base, kind: 'degraded', account_ok: value.account_ok, ...(REASON.test(value.reason ?? '') ? {reason: value.reason} : {})};
  if (value.kind === 'mailbox_changed' && CHANGE_REASONS.has(value.reason)) {
    // Page output is untrusted: malformed candidates are dropped, never the hint.
    const targets = value.targets !== undefined && validCandidateTargets(value.targets) && value.targets.length
      ? value.targets.map(target => ({...target})) : null;
    return {...base, kind: 'mailbox_changed', account_ok: value.account_ok, reason: value.reason, ...(targets ? {targets} : {})};
  }
  return {...base, kind: 'degraded', account_ok: value.account_ok, reason: 'unclassified_notification'};
}

function send(value) {
  const report = host().GM?.mcp?.report;
  if (typeof report !== 'function') return;
  try { Promise.resolve(report(value)).catch(() => {}); } catch { /* Reports are wake-up signals only. */ }
}

function startForwarder(feed) {
  const state = {observerID: '', document: null, sequence: 0, dropped: 0, overflow: false, scheduled: false, stop: null};
  state.drain = () => {
    let batch;
    try { batch = feed.take(); } catch { return; }
    const events = Array.isArray(batch?.events) ? batch.events : [];
    const dropped = Number.isSafeInteger(batch?.dropped) && batch.dropped >= 0 ? batch.dropped : state.dropped;
    state.overflow ||= dropped > state.dropped;
    state.dropped = dropped;
    for (const raw of events) {
      const value = observation(state.observerID, raw);
      if (!value) continue;
      if (state.overflow) {
        // The queue dropped its oldest entries, so the slot just before the
        // first surviving event was never delivered.
        send({observer_id: state.observerID, document: value.document, sequence: Math.max(1, value.sequence - 1), kind: 'degraded',
          account_ok: value.account_ok, reason: OVERFLOW_REASON, dropped});
        state.overflow = false;
      }
      if (value.kind === 'document' || state.document === null) state.document = value.document;
      if (value.document === state.document) state.sequence = Math.max(state.sequence, value.sequence);
      send(value);
    }
  };
  const schedule = () => {
    if (state.scheduled) return;
    state.scheduled = true;
    setTimeout(() => { state.scheduled = false; state.drain(); }, 0);
  };
  state.stop = feed.listen(schedule);
  return state;
}

export function activateObserver(accountAddress, observerID) {
  const win = host().window;
  const feed = win.__sparkclawMailObserverFeed, observer = win.__sparkclawMailObserver;
  if (!feed || typeof feed.take !== 'function' || typeof feed.listen !== 'function' || !feed.options ||
      typeof observer?.activate !== 'function') fail('email_network_capability_unavailable');
  // accountOK() in the page observer checks this account on every event.
  feed.options.account = accountAddress;
  forwarder ??= startForwarder(feed);
  forwarder.observerID = observerID;
  observer.activate();
  forwarder.drain();
  if (!forwarder.document && typeof observer.suspend === 'function') {
    // Already active before this script ran: restart to learn the document.
    observer.suspend();
    observer.activate();
    forwarder.drain();
  }
  if (!forwarder.document) fail('email_network_capability_unavailable');
  return {document: forwarder.document, sequence: forwarder.sequence};
}
