// In-page port of App-CLI lib/network-reader.mjs (release 41). Continuations
// keep the same JSON key order and SHA-256 inputs, so ones Gateway persisted
// from App-CLI stay valid.
import {MailError, fail, host, callReader, readerErrorCode, sha256Hex, base64urlEncodeText, base64urlDecodeText, READER_VERSION} from './common.mjs';
import {accountAddressMetadata} from '../reader/lib/account-address.mjs';
import {receiptTimeNanos} from '../reader/lib/receipt-time.mjs';
import {sentMatchQuery} from '../reader/lib/sent-match.mjs';

const byteLength = value => new TextEncoder().encode(value).length;

// Reader helpers throw plain coded errors; keep their code.
export function metadata(value) {
  try { return accountAddressMetadata(value); } catch (error) { throw new MailError(error?.code || 'email_account_address_unqualified'); }
}

export async function networkSnapshot(provider, options, {required = false} = {}) {
  const value = await callReader('snapshot', options, {required});
  if (value === null) return null;
  if (value?.provider !== provider || options.account_address && value.account_address !== options.account_address.toLowerCase() ||
      !Array.isArray(value.rows) || !Number.isInteger(value.unsupported_rows) || value.unsupported_rows < 0 ||
      value.scan_complete !== false) fail('email_network_list_unqualified');
  metadata(value);
  return {...value, network_reader: true};
}

export async function networkSentTarget(provider, target) {
  if (provider !== 'gmail' || target.folder !== 'sent' || !target.provider_message_id || !target.provider_selection_id) fail('email_network_capability_unavailable');
  const value = await callReader('observeSentTarget', target, {required: true});
  if (value?.provider !== provider || value.account_address !== target.account_address.toLowerCase() || !Array.isArray(value.rows) || value.rows.length !== 1) fail('email_network_target_unobserved');
  const row = value.rows[0];
  if (row.provider_message_id !== target.provider_message_id || row.provider_selection_id !== target.provider_selection_id || row.folder !== 'sent' || row.sent !== true || row.draft !== false) fail('email_network_target_unobserved');
  metadata(value);
  return {...value, network_reader: true};
}

export async function networkSentMatch(provider, account, sentMatch) {
  if (provider !== 'gmail') fail('email_network_capability_unavailable');
  try { sentMatchQuery(sentMatch); } catch { fail('invalid_request'); }
  if (typeof account !== 'string' || !account) fail('email_account_identity_unavailable');
  const value = await callReader('resolveSentMatch', {account_address: account, sent_match: sentMatch}, {required: true});
  const row = value?.rows?.[0];
  if (value?.provider !== provider || value.account_address !== account.toLowerCase() || !Array.isArray(value.rows) || value.rows.length !== 1 ||
      value.scan_complete !== true || value.unsupported_rows !== 0 || row?.sent !== true || row.draft !== false || row.folder !== 'sent' ||
      typeof row.provider_message_id !== 'string' || !/^[a-f0-9]{1,32}$/u.test(row.provider_message_id) ||
      typeof row.native_message_id !== 'string' || !/^(?:msg-f:\d+|msg-a:r-?\d+)$/u.test(row.native_message_id) ||
      row.native_message_id.startsWith('msg-f:') && BigInt(`0x${row.provider_message_id}`).toString() !== row.native_message_id.slice(6) ||
      row.provider_selection_id !== row.provider_thread_id || typeof row.provider_selection_id !== 'string' ||
      !/^(?:thread-f:\d+|thread-a:r-?\d+)$/u.test(row.provider_selection_id || '')) fail('email_network_target_unobserved');
  metadata(value);
  return {...value, network_reader: true};
}

export async function networkMarkRead(provider, target, {confirmOnly = false} = {}) {
  const value = await callReader(confirmOnly ? 'confirmRead' : 'markRead', target, {required: true});
  if (!value || value.provider !== provider || value.account_address !== target.account_address.toLowerCase() ||
      value.provider_message_id !== target.provider_message_id || !['read', 'unknown'].includes(value.read_state)) fail('email_network_mark_read_unqualified');
  return value.read_state;
}

export async function prepareNetworkOriginal(provider, target, {retained = false} = {}) {
  const value = await callReader(retained ? 'prepareRetainedOriginal' : 'prepareOriginal', target, {required: true});
  if (!value || value.provider_message_id !== target.provider_message_id ||
      value.account_address !== target.account_address.toLowerCase() ||
      typeof value.selector !== 'string' || value.selector !== '#sparkclaw-mail-original' ||
      !Number.isSafeInteger(value.bytes) || value.bytes < 0 || value.bytes > 110 << 20) fail('email_network_original_unqualified');
  if (Object.hasOwn(value, 'inline_base64')) {
    if (!Number.isSafeInteger(value.inline_bytes) || value.inline_bytes < 0 || value.inline_bytes > 1 << 20 ||
        value.inline_bytes !== value.bytes || typeof value.inline_base64 !== 'string' ||
        value.inline_base64.length > 1_400_000 || !/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/u.test(value.inline_base64) ||
        Math.floor(value.inline_base64.length * 3 / 4) - (value.inline_base64.endsWith('==') ? 2 : value.inline_base64.endsWith('=') ? 1 : 0) !== value.bytes) {
      fail('email_network_original_unqualified');
    }
  }
  return value;
}

// App-CLI typed the query into `#topSearchInput` with Playwright fill + Enter.
// The handler sets the value the way an input does and dispatches Enter.
export function submitOutlookSearch(query) {
  const win = host().window;
  const field = win.document?.querySelector('#topSearchInput');
  if (!field) fail('email_network_list_unqualified');
  field.focus?.();
  if ('value' in field) {
    const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), 'value')?.set;
    if (setter) setter.call(field, query); else field.value = query;
  } else if (field.isContentEditable) field.textContent = query;
  else fail('email_network_list_unqualified');
  const InputEventType = win.InputEvent ?? win.Event;
  field.dispatchEvent(new InputEventType('input', {bubbles: true, composed: true, data: query, inputType: 'insertText'}));
  field.dispatchEvent(new win.Event('change', {bubbles: true}));
  for (const type of ['keydown', 'keypress', 'keyup']) {
    field.dispatchEvent(new win.KeyboardEvent(type, {key: 'Enter', code: 'Enter', keyCode: 13, which: 13, charCode: type === 'keypress' ? 13 : 0, bubbles: true, cancelable: true, composed: true}));
  }
}

// Outlook replays its learned native search request; the UI search box is used
// only to (re)learn it when none is held or it went stale.
async function outlookRangePage(request) {
  const value = host().window.SparkClawMailReader;
  if (value?.provider !== 'outlook' || value.version !== READER_VERSION) return {error: 'email_network_capability_unavailable'};
  const list = async () => { try { return await value.listPage(request); } catch (error) { return {error: readerErrorCode(error)}; } };
  const replayed = await list();
  if (!['email_network_template_unlearned', 'email_network_template_stale'].includes(replayed?.error)) return replayed;
  if (typeof value.armRangeSearch !== 'function') return {error: 'email_network_capability_unavailable'};
  let armed;
  try { armed = value.armRangeSearch(request); } catch (error) { return {error: readerErrorCode(error)}; }
  if (typeof armed?.query !== 'string') return {error: 'email_network_list_unqualified'};
  submitOutlookSearch(armed.query);
  return list();
}

const listUnqualified = () => fail('email_network_list_unqualified');

export async function networkListPage(provider, options, observedListed) {
  if (!['gmail', 'outlook', 'qq_mail'].includes(provider) || options?.lane !== 'recent_inbound') return null;
  // Explicit timeline mode uses the provider's bounded native search only.
  if (options.provider_mode && (options.provider_mode !== 'time_range' || options.continuation)) fail('email_incremental_unqualified');
  const hash = value => sha256Hex(JSON.stringify(value));
  const scope = await hash([provider, options.account_address.toLowerCase(), options.interval_start, options.interval_end]);
  let position = {s: scope, p: 0, o: 0, d: '', h: scope};
  if (options.continuation?.startsWith('n1:')) {
    try {
      const parsed = JSON.parse(base64urlDecodeText(options.continuation.slice(3)));
      if (Object.keys(parsed).sort().join(',') !== 'd,h,o,p,s' || !/^([a-f0-9]{64})?$/.test(parsed.d) || !/^([a-f0-9]{64})$/.test(parsed.h) || parsed.s !== scope || !Number.isInteger(parsed.p) || parsed.p < 0 || parsed.p > (provider === 'outlook' ? 409599 : 10000) || !Number.isInteger(parsed.o) || parsed.o < 0 || parsed.o > 50000) throw new Error();
      position = parsed;
    } catch { fail('email_cursor_invalid'); }
  }
  const requestPage = async index => {
    const request = {account_address: options.account_address, interval_start: options.interval_start, interval_end: options.interval_end, page: index, folder: options.folder ?? 'inbox', ...(options.provider_mode ? {provider_mode: options.provider_mode} : {})};
    const value = provider === 'outlook' && options.provider_mode === 'time_range'
      ? await outlookRangePage(request)
      : await callReader('listPage', request, {required: true});
    if (value?.error) fail(value.error);
    if (value?.has_next && value.next_page !== undefined && (!Number.isInteger(value.next_page) || value.next_page <= index || value.next_page > 409599)) listUnqualified();
    if (value && provider === 'outlook' && !['inbound_received', 'inbox_loaded'].includes(value.scope)) listUnqualified();
    if (value && provider === 'qq_mail' && value.scope !== 'inbound_received') listUnqualified();
    if (value && (value.provider !== provider || value.account_address !== options.account_address.toLowerCase() || value.page !== index || !Array.isArray(value.rows) || typeof value.has_next !== 'boolean' || !Number.isInteger(value.unsupported_rows) || value.unsupported_rows < 0)) listUnqualified();
    return value;
  };
  // Gmail's opaque pagination tokens live only in the document; rebuild the chain.
  if (provider === 'gmail') for (let index = 0; index < position.p; index++) if (!await requestPage(index)) return null;
  const page = await requestPage(position.p);
  if (!page) return null;
  // Read state changes during capture must not invalidate a receipt-time page.
  const fingerprint = value => hash([value.rows.map(row => [row.provider_message_id, row.provider_thread_id, row.received_at]), value.unsupported_rows, value.has_next, value.next_page, value.folder_scope_id]);
  const digest = await fingerprint(page);
  if (position.d && position.d !== digest) position = {...position, o: 0, d: ''};
  const candidate = member => {
    if (provider === 'qq_mail' && receiptTimeNanos(member.received_at) === null) listUnqualified();
    return {account_address: page.account_address, provider_message_id: member.provider_message_id, provider_selection_id: member.provider_thread_id, provider_thread_id: member.provider_thread_id, ...(member.native_message_id ? {provider_native_id: member.native_message_id} : {}), ...(['outlook', 'qq_mail'].includes(provider) ? {received_at: member.received_at} : {}), folder: member.folder ?? (member.inbox ? 'inbox' : 'all')};
  };
  const selected = []; let candidateBytes = 0;
  for (const member of page.rows.slice(position.o, position.o + options.limit)) {
    const bytes = byteLength(JSON.stringify(candidate(member)));
    if (candidateBytes + bytes > 40 << 10) {
      // A local serialization limit is not provider evidence of an overflow.
      if (options.provider_mode) fail('email_batch_limit');
      break;
    }
    candidateBytes += bytes; selected.push(member);
  }
  const more = position.o + selected.length < page.rows.length;
  let next = more ? {...position, o: position.o + selected.length, d: digest} : page.has_next ? {...position, p: page.next_page ?? position.p + 1, o: 0, d: '', h: await hash([position.h, digest])} : null;
  const unsupported = page.unsupported_rows;
  if (unsupported && !more) next = {...position, o: 0}; // Never step past an unresolved page.
  // Offset pagination can shift; re-observe the scanned prefix before a boundary.
  let changed = false;
  if (!next && unsupported === 0 && position.p > 0) {
    let chain = scope;
    let index = 0, steps = 0;
    while (index < position.p && steps++ < 10000) {
      const prior = await requestPage(index);
      if (!prior || !prior.has_next) { changed = true; break; }
      chain = await hash([chain, await fingerprint(prior)]);
      index = prior.next_page ?? index + 1;
    }
    changed ||= index !== position.p;
    changed ||= chain !== position.h;
    if (changed) next = {s: scope, p: 0, o: 0, d: '', h: scope};
  }
  // Outlook stays partial until its startup hierarchy proves the inbox scope.
  const incompleteScope = provider === 'outlook' && page.scope === 'inbox_loaded';
  const complete = !next && unsupported === 0 && !incompleteScope;
  const groups = new Map();
  for (const member of page.rows) { const group = groups.get(member.provider_thread_id) || []; group.push(member); groups.set(member.provider_thread_id, group); }
  const rows = [...groups].map(([thread, members]) => ({provider_thread_id: thread, provider_selection_id: provider === 'outlook' || provider === 'gmail' ? thread : members.at(-1).provider_message_id, provider_message_id: members.at(-1).provider_message_id,
    members: members.map(member => ({...member, local: true})), inventory_complete: false, network_member_proven: provider === 'outlook', unread: members.some(m => m.unread)}));
  const candidates = selected.map(candidate);
  return {listed: {...observedListed, account_address: page.account_address, rows, network_reader: true}, discovery: {schema_version: 1, provider, status: complete ? (candidates.length ? 'listed' : 'empty') : 'partial', account_address: page.account_address, ...metadata(page), candidates, threads: [],
    coverage: {scope: 'inbound_received', lane: 'recent_inbound', scan_complete: complete, boundary_qualified: complete, scanned_rows: page.rows.length + unsupported, unsupported_rows: unsupported, limited: !complete,
      ...(next ? {continuation: 'n1:' + base64urlEncodeText(JSON.stringify(next))} : {}), ...(complete ? {} : {reason: unsupported ? 'network_rows_unqualified' : changed ? 'network_page_changed' : incompleteScope ? 'folder_scope_and_pagination_unqualified' : 'network_page_continues'})}, observed_at: new Date().toISOString()}};
}
