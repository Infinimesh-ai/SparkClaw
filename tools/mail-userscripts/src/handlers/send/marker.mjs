// In-page send marker (contract §5, design §7 "second guard in the page").
// `send:<operation_id>` holds {state, at[, receipt]}; `send:index` maps each
// marked id to its time so markers can be pruned without GM_listValues or
// GM_deleteValue (not granted): a pruned marker is overwritten with null.
import {MailError, host} from '../common.mjs';

export const MARKER_TTL_MS = 30 * 24 * 60 * 60 * 1000;
const INDEX = 'send:index';
const key = id => 'send:' + id;

function api() {
  const {GM_getValue, GM_setValue} = host();
  if (typeof GM_getValue !== 'function' || typeof GM_setValue !== 'function') throw new MailError('email_send_journal_unavailable');
  const guarded = operation => async (...args) => {
    try { return await operation(...args); } catch { throw new MailError('email_send_journal_unavailable'); }
  };
  return {get: guarded(async (name, fallback) => await GM_getValue(name, fallback)), set: guarded(async (name, value) => { await GM_setValue(name, value); })};
}

async function readIndex(store) {
  const value = await store.get(INDEX, null);
  return value && typeof value === 'object' && !Array.isArray(value) && value.schema_version === 1 &&
    value.ids && typeof value.ids === 'object' && !Array.isArray(value.ids) ? {schema_version: 1, ids: {...value.ids}} : {schema_version: 1, ids: {}};
}

const STATES = ['submitting', 'sent', 'rejected'];

// Returns the stored marker, or null. A malformed marker still counts as
// "marked": the handler never submits for it.
export async function readMarker(id) {
  const value = await api().get(key(id), null);
  if (value === null || value === undefined) return null;
  if (!value || typeof value !== 'object' || !STATES.includes(value.state) || !Number.isSafeInteger(value.at)) return {state: 'invalid', at: 0};
  return value;
}

async function write(id, value) {
  const store = api();
  // Index first: a marker is never stored without its prune entry.
  const index = await readIndex(store);
  if (index.ids[id] === undefined) {
    index.ids[id] = value.at;
    await store.set(INDEX, index);
  }
  await store.set(key(id), value);
}

// Throws when the marker cannot be stored; the caller must not submit then.
export async function markSubmitting(id, at = Date.now()) {
  await write(id, {state: 'submitting', at});
  const stored = await readMarker(id);
  if (stored?.state !== 'submitting' || stored.at !== at) throw new MailError('email_send_journal_unavailable');
  return at;
}

export async function markSent(id, at, receipt) {
  await write(id, {state: 'sent', at, receipt});
}

export async function markRejected(id, at) {
  await write(id, {state: 'rejected', at});
}

// Deletes (overwrites with null) markers older than 30 days. Never throws.
export async function pruneSendMarkers(now = Date.now()) {
  try {
    const store = api();
    const index = await readIndex(store);
    let changed = false;
    for (const [id, at] of Object.entries(index.ids)) {
      if (Number.isSafeInteger(at) && now - at <= MARKER_TTL_MS) continue;
      await store.set(key(id), null);
      delete index.ids[id];
      changed = true;
    }
    if (changed) await store.set(INDEX, index);
    return changed;
  } catch {
    return false;
  }
}
