// In-page port of App-CLI read.mjs (release 41): network-only selection,
// discovery, thread inventory and mark-read. Never falls back to DOM reads.
import {fail, sha256Hex} from './common.mjs';
import {networkListPage, networkSnapshot, networkMarkRead, networkSentTarget, networkSentMatch, prepareNetworkOriginal, metadata} from './network.mjs';
import {validateMailTarget} from './validate.mjs';
import {receiptTimeNanos} from '../reader/lib/receipt-time.mjs';

const READ_PROVIDERS = new Set(['qq_mail', 'gmail', 'outlook']);

// Selects a message from the managed network reader. Unpinned reads require
// an explicit received-time interval and never filter by unread state.
export async function collectUnread(provider, options = {}) {
  if (!READ_PROVIDERS.has(provider) || typeof options.onSelected !== 'function') fail('invalid_request');
  if (options.sent_match) {
    if (options.discovery_options || options.inventory || options.discovery) fail('invalid_request');
    const listed = await networkSentMatch(provider, options.account_address, options.sent_match);
    const row = listed.rows[0];
    if (options.pinned_message_id && options.pinned_message_id !== row.provider_message_id ||
        options.pinned_selection_id && options.pinned_selection_id !== row.provider_selection_id) fail('email_message_identity_invalid');
    return collectNetworkListed(provider, {...options, folder: 'sent', pinned_message_id: row.provider_message_id, pinned_selection_id: row.provider_selection_id}, listed);
  }
  const networkAccount = options.account_address || options.discovery_options?.account_address;
  const pinned = options.pinned_message_id || options.pinned_selection_id;
  const networkInterval = options.discovery_options?.interval_start && options.discovery_options?.interval_end
    ? options.discovery_options
    : pinned
      ? {account_address: networkAccount, interval_start: '2000-01-01T00:00:00Z', interval_end: new Date().toISOString()}
      : null;
  if (!networkInterval?.account_address || !networkInterval.interval_start || !networkInterval.interval_end) fail('email_network_interval_required');
  const combinedRange = options.discovery_options?.provider_mode === 'time_range' && provider !== 'outlook';
  const snapshot = combinedRange ? null : await networkSnapshot(provider, networkInterval, {required: true});
  if (options.folder === 'sent' && !options.discovery_options) {
    const listed = await networkSentTarget(provider, {account_address: networkAccount, folder: 'sent', provider_message_id: options.pinned_message_id, provider_selection_id: options.pinned_selection_id});
    return collectNetworkListed(provider, options, listed);
  }
  if (options.discovery_options) {
    if (options.discovery_options.lane !== 'recent_inbound') fail('email_network_interval_required');
    const page = await networkListPage(provider, {...options.discovery_options, limit: options.discovery_options.limit ?? 100}, snapshot);
    if (!page) fail('email_network_capability_unavailable');
    if (options.inventory) return page.listed;
    if (options.discovery) return page.discovery;
    return collectNetworkListed(provider, options, page.listed);
  }
  if (pinned && (provider === 'qq_mail' || provider === 'outlook' && options.pinned_received_at)) {
    // Requalify the exact target in a two-second receipt-time window.
    const received = Date.parse(options.pinned_received_at);
    const expectedTime = receiptTimeNanos(options.pinned_received_at);
    if (expectedTime === null || !Number.isFinite(received)) fail('invalid_request');
    const page = await networkListPage(provider, {
      account_address: networkAccount, lane: 'recent_inbound', provider_mode: 'time_range', limit: 50,
      interval_start: new Date(received - 1000).toISOString(), interval_end: new Date(received + 1000).toISOString(),
    }, null);
    if (!page) fail('email_network_capability_unavailable');
    if (provider === 'qq_mail') {
      const target = page.discovery.candidates.find(row => row.provider_message_id === options.pinned_message_id &&
        (!options.pinned_selection_id || row.provider_selection_id === options.pinned_selection_id));
      if (!target) fail('email_pinned_message_unavailable');
      if (receiptTimeNanos(target.received_at) !== expectedTime) fail('email_message_identity_invalid');
    }
    return collectNetworkListed(provider, options, page.listed);
  }
  if ((provider === 'gmail' || provider === 'outlook') && pinned) {
    const pageOptions = {...networkInterval, lane: 'recent_inbound', limit: 100, continuation: '', folder: options.folder ?? 'inbox'};
    const hasTarget = page => page.listed.rows?.some(row =>
      (!options.pinned_message_id || row.provider_message_id === options.pinned_message_id || row.members?.some(member => member.provider_message_id === options.pinned_message_id)) &&
      (!options.pinned_selection_id || row.provider_selection_id === options.pinned_selection_id || row.provider_thread_id === options.pinned_selection_id));
    let page = await networkListPage(provider, pageOptions, snapshot);
    // A newer first page may precede the target; walk bounded pages by identity.
    for (let attempt = 0; page && page.discovery.coverage.continuation && attempt < 128; attempt += 1) {
      if (hasTarget(page)) break;
      page = await networkListPage(provider, {...pageOptions, continuation: page.discovery.coverage.continuation}, page.listed);
    }
    if (!page) fail('email_network_capability_unavailable');
    return options.inventory ? page.listed : collectNetworkListed(provider, options, page.listed);
  }
  if (options.inventory) return snapshot;
  if (options.discovery) fail('email_network_interval_required');
  return collectNetworkListed(provider, options, snapshot);
}

export async function collectNetworkListed(provider, options, listed) {
  const pinned = options.pinned_message_id || options.pinned_selection_id;
  if (!listed.rows?.length && !pinned) {
    if (listed.empty === true || listed.scan_complete === true) return {status: 'empty'};
    fail('email_network_list_unqualified');
  }
  const folder = options.folder ?? 'inbox';
  const matches = row => pinned
    ? (!options.pinned_message_id || row.provider_message_id === options.pinned_message_id || row.members?.some(member => member.provider_message_id === options.pinned_message_id)) &&
      (!options.pinned_selection_id || row.provider_selection_id === options.pinned_selection_id || row.provider_thread_id === options.pinned_selection_id)
    : (!row.draft && !row.sent) && (!row.folder || row.folder === folder || folder === 'all');
  let selected = (listed.rows ?? []).find(matches);
  if (!selected) fail(pinned ? 'email_pinned_message_unavailable' : 'email_network_list_unqualified');
  if (options.pinned_message_id && (selected.provider_message_id !== options.pinned_message_id || selected.members?.length)) {
    const member = selected.members?.find(item => item.provider_message_id === options.pinned_message_id && !item.draft);
    if (!member) fail('email_pinned_message_unavailable');
    selected = {...selected, ...member, provider_selection_id: selected.provider_selection_id ?? selected.provider_thread_id,
      provider_thread_id: selected.provider_thread_id ?? member.provider_thread_id};
  }
  const account = listed.account_address?.toLowerCase();
  if (!account) fail('email_account_identity_unavailable');
  if (options.account_address && account !== options.account_address.toLowerCase()) fail('email_account_identity_mismatch');
  const message = {...selected, account_address: account, folder, provider_selection_id: selected.provider_selection_id ?? selected.provider_thread_id ?? selected.provider_message_id};
  if (message.provider_message_id === undefined) fail('email_message_identity_ambiguous');
  await options.onSelected(message);
  if (options.capture_required === false) return message;
  const target = {account_address: account, provider_message_id: message.provider_message_id, ...(folder === 'sent' ? {folder, provider_selection_id: message.provider_selection_id} : {})};
  const original = await prepareNetworkOriginal(provider, target);
  if (!original?.selector || original.provider_message_id !== target.provider_message_id || original.account_address !== account) fail('email_network_original_unqualified');
  return {...message, original, network_original: true, read_state: message.unread ? 'unread' : 'read'};
}

export async function markRead(provider, message, {confirmOnly = false} = {}) {
  if (!message?.account_address || !message?.provider_message_id) fail('email_message_identity_invalid');
  return networkMarkRead(provider, {
    account_address: message.account_address,
    provider_message_id: message.provider_message_id,
    provider_selection_id: message.provider_selection_id,
    ...(message.received_at ? {received_at: message.received_at} : {}),
    folder: message.folder,
  }, {confirmOnly});
}

export const confirmRead = (provider, message) => markRead(provider, message, {confirmOnly: true});

// App-CLI `discoverEmail` after input validation.
export async function discoverEmail(provider, input) {
  if (!input.discovery) {
    const snapshot = await networkSnapshot(provider, {interval_start: '2000-01-01T00:00:00Z', interval_end: new Date().toISOString()}, {required: true});
    if (!snapshot?.account_address) fail('email_account_identity_unavailable');
    return {schema_version: 1, provider, status: 'partial', account_address: snapshot.account_address.toLowerCase(), ...metadata(snapshot), candidates: [], coverage: {scope: 'account', scan_complete: false, scanned_rows: 0, unsupported_rows: 0, limited: true}, observed_at: new Date().toISOString()};
  }
  const listed = await networkSnapshot(provider, input.discovery, {required: true});
  const network = await networkListPage(provider, input.discovery, listed);
  if (!network?.discovery) fail('email_network_capability_unavailable');
  return network.discovery;
}

// App-CLI `enumerateThread` after input validation.
export async function enumerateThread(provider, input) {
  const listed = await collectUnread(provider, {inventory: true, account_address: input.thread.account_address, folder: input.thread.folder,
    pinned_selection_id: input.thread.provider_selection_id, onSelected: async () => fail('invalid_request')});
  if (!listed.network_reader) fail('email_network_capability_unavailable');
  if (listed.account_address?.toLowerCase() !== input.thread.account_address.toLowerCase()) fail('email_account_identity_mismatch');
  const rows = listed.rows.filter(row => row.provider_selection_id === input.thread.provider_selection_id || provider === 'gmail' && row.provider_thread_id === input.thread.provider_selection_id);
  const members = [];
  for (const row of rows) {
    for (const member of row.members?.length ? row.members : [row]) {
      if (!member?.provider_message_id || member.draft) continue;
      const folder = member.folder ?? (member.inbox ? 'inbox' : member.sent ? 'sent' : input.thread.folder ?? 'all');
      members.push({target: {account_address: input.thread.account_address, provider_message_id: member.provider_message_id,
        provider_selection_id: input.thread.provider_selection_id, provider_thread_id: input.thread.provider_thread_id ?? member.provider_thread_id,
        folder}, direction: member.sent ? 'outbound' : 'inbound', draft: false, read_state: member.unread ? 'unread' : 'read', ...(member.received_at ? {received_at: member.received_at} : {})});
    }
  }
  if (!members.length) fail('email_network_thread_unqualified');
  const digest = await sha256Hex(JSON.stringify([provider, input.thread, members.map(member => member.target.provider_message_id)]));
  const [prior, offsetText] = input.continuation.split(':');
  const offset = prior === digest ? Number(offsetText) || 0 : 0;
  const page = members.slice(offset, offset + input.limit), continuation = offset + page.length < members.length ? `${digest}:${offset + page.length}` : '';
  return {schema_version: 1, provider, status: continuation ? 'partial' : 'complete_for_observation', thread: input.thread, members: page,
    coverage: {scope: 'thread', scan_complete: !continuation, scanned_rows: members.length, unsupported_rows: 0, limited: Boolean(continuation), ...(continuation ? {continuation} : {})}, observed_at: new Date().toISOString()};
}

// App-CLI `collectEmailPage.discover`.
export async function discoverPage(provider, discoveryOptions) {
  const listed = discoveryOptions.provider_mode === 'time_range' && provider !== 'outlook'
    ? null : await networkSnapshot(provider, discoveryOptions, {required: true});
  const network = await networkListPage(provider, discoveryOptions, listed);
  if (!network) fail('email_network_capability_unavailable');
  return network;
}

// App-CLI `collectEmailPage.collect`.
export async function collectPageTarget(provider, options, listed) {
  if (options.retained_target) {
    const target = options.retained_target;
    await validateMailTarget(target);
    if (target.provider_message_id !== options.pinned_message_id || target.account_address.toLowerCase() !== options.account_address.toLowerCase()) fail('email_account_identity_mismatch');
    const original = await prepareNetworkOriginal(provider, target, {retained: true});
    const message = {...target, original, network_original: true, read_state: 'unknown'};
    await options.onSelected(message);
    return message;
  }
  if (listed?.network_reader) return collectNetworkListed(provider, options, listed);
  fail('email_network_capability_unavailable');
}
