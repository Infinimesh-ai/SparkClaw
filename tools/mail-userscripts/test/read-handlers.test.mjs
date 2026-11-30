import test from 'node:test';
import assert from 'node:assert/strict';
import crypto from 'node:crypto';

import {register} from '../src/handlers/common.mjs';
import {readHandlers, pageFailure} from '../src/handlers/read.mjs';
import {ACCOUNT, SAVE_DIRECTORY, OWNER_SCOPE, fakeReader, install, baseInput, coded, eml, inlineOriginal} from './read-fixtures.mjs';

async function call(operation, params) {
  const definitions = await register(readHandlers());
  return definitions[operation].handle({params});
}

const lower = ACCOUNT.toLowerCase();
const discovery = (fields = {}) => ({lane: 'recent_inbound', account_address: ACCOUNT, interval_start: '2026-11-01T00:00:00Z', interval_end: '2026-11-02T00:00:00Z', continuation: '', limit: 10, ...fields});
const gmailRow = (id, thread = `thread-f:${BigInt('0x' + id)}`) => ({provider_message_id: id, provider_thread_id: thread, native_message_id: `msg-f:${BigInt('0x' + id)}`, unread: true, inbox: true, draft: false, sent: false, received_at: '2026-11-01T01:02:03.000Z'});
const qqRow = (id, received = '2026-11-01T01:02:03.000Z') => ({provider_message_id: id, provider_selection_id: id, provider_thread_id: id, folder: 'inbox', unread: false, received_at: received});

test('every receive-side operation is registered and wrapped in the envelope', async () => {
  install('gmail', {reader: fakeReader('gmail')});
  const definitions = await register(readHandlers());
  assert.deepEqual(Object.keys(definitions).sort(), ['capture', 'collect_page', 'discover', 'enumerate_thread', 'mark_read', 'observe', 'probe', 'read']);
  const result = await definitions.discover.handle({params: baseInput('gmail', 'discover', {extra: true})});
  assert.deepEqual(result, {envelope: 1, script_revision: 'mail-userscripts.2', provider: 'gmail', operation: 'discover',
    result: {schema_version: 1, status: 'error', provider: 'gmail', code: 'invalid_request'}});
});

test('Gateway-only fields are accepted only where the contract names them', async () => {
  install('gmail', {reader: fakeReader('gmail')});
  for (const [operation, params] of [
    ['discover', baseInput('gmail', 'discover', {save_directory: SAVE_DIRECTORY})],
    ['discover', {...baseInput('gmail', 'discover'), operation_id: undefined}],
    ['discover', baseInput('qq_mail', 'discover')],
    ['probe', {schema_version: 1, operation: 'probe', invocation_id: 'i', provider: 'gmail', account: 'default', operation_id: 'op', pinned: {}}],
    ['capture', baseInput('gmail', 'capture', {target: {account_address: ACCOUNT, provider_message_id: 'a', provider_selection_id: 'b'}})],
    ['mark_read', baseInput('gmail', 'mark_read', {confirm_only: 'yes'})],
    ['observe', {schema_version: 1, operation: 'observe', invocation_id: 'i', provider: 'gmail', account: 'default', account_address: ACCOUNT, operation_id: 'op'}],
    ['discover', baseInput('gmail', 'discover', {discovery: discovery({continuation: 'not-a-cursor'})})],
    ['discover', baseInput('gmail', 'discover', {discovery: discovery({interval_start: '2026-11-03T00:00:00Z'})})],
    ['collect_page', baseInput('gmail', 'collect_page', {save_directory: SAVE_DIRECTORY, discovery: discovery({provider_mode: 'time_range', limit: 51})})],
    ['enumerate_thread', baseInput('gmail', 'enumerate_thread', {thread: {account_address: ACCOUNT}, continuation: '', limit: 5})],
  ]) {
    const value = await call(operation, params);
    assert.equal(value.result.code, 'invalid_request', `${operation} ${JSON.stringify(params)}`);
  }
});

test('Reader codes survive; unknown exceptions reach Gateway as failed calls', async () => {
  install('gmail', {reader: fakeReader('gmail', {pages: () => coded('email_login_required')})});
  let value = await call('discover', baseInput('gmail', 'discover', {discovery: discovery()}));
  assert.equal(value.result.code, 'email_login_required');
  install('gmail', {reader: fakeReader('gmail', {pages: () => coded('SOMETHING ELSE')})});
  value = await call('discover', baseInput('gmail', 'discover', {discovery: discovery()}));
  assert.equal(value.result.code, 'email_network_read_failed');
  install('gmail', {reader: undefined});
  const started = Date.now();
  value = await call('discover', baseInput('gmail', 'discover', {discovery: discovery()}));
  assert.equal(value.result.code, 'email_network_capability_unavailable');
  assert.ok(Date.now() - started >= 4900, 'waits for the Reader to install');
  install('gmail', {reader: fakeReader('gmail', {snapshot() { throw new TypeError('boom'); }})});
  value = await call('discover', baseInput('gmail', 'discover', {discovery: discovery()}));
  assert.equal(value.result.code, 'email_network_read_failed');
  install('gmail', {reader: fakeReader('gmail', {account: 'other@example.com'})});
  value = await call('discover', baseInput('gmail', 'discover', {discovery: discovery()}));
  assert.equal(value.result.code, 'email_account_identity_mismatch');
  // An exception outside any known condition is not turned into a result.
  install('gmail', {reader: fakeReader('gmail', {snapshot() { return {get provider() { throw new TypeError('boom'); }}; }})});
  await assert.rejects(call('discover', baseInput('gmail', 'discover', {discovery: discovery()})), TypeError);
});

test('discover returns App-CLI discovery unchanged and parks the round', async () => {
  const reader = fakeReader('gmail', {pages: [{rows: [gmailRow('a1'), gmailRow('a2')]}]});
  install('gmail', {reader});
  const {result} = await call('discover', baseInput('gmail', 'discover', {discovery: discovery()}));
  assert.equal(result.status, 'listed');
  assert.deepEqual(Object.keys(result), ['schema_version', 'provider', 'status', 'account_address', 'candidates', 'threads', 'coverage', 'observed_at']);
  assert.deepEqual(result.candidates[0], {account_address: lower, provider_message_id: 'a1', provider_selection_id: gmailRow('a1').provider_thread_id,
    provider_thread_id: gmailRow('a1').provider_thread_id, provider_native_id: gmailRow('a1').native_message_id, folder: 'inbox'});
  assert.deepEqual(result.coverage, {scope: 'inbound_received', lane: 'recent_inbound', scan_complete: true, boundary_qualified: true, scanned_rows: 2, unsupported_rows: 0, limited: false});
  assert.deepEqual(reader.calls.filter(([name]) => name === 'resetRound').length, 2);
  // Bootstrap discovery has no account and no round.
  const bootstrap = await call('discover', baseInput('gmail', 'discover'));
  assert.deepEqual({...bootstrap.result, observed_at: 0}, {schema_version: 1, provider: 'gmail', status: 'partial', account_address: lower, candidates: [],
    coverage: {scope: 'account', scan_complete: false, scanned_rows: 0, unsupported_rows: 0, limited: true}, observed_at: 0});
});

test('collect_page isolates per-target failures and saves each original under its index', async () => {
  const big = {selector: '#sparkclaw-mail-original', account_address: lower, provider_message_id: 'q3', bytes: 17 << 20};
  const reader = fakeReader('qq_mail', {
    pages: [{rows: [qqRow('q1'), qqRow('q2'), qqRow('q3'), qqRow('q4')]}],
    originals: {q2: coded('email_network_original_unqualified'), q3: big, q1: inlineOriginal(lower, 'q1', eml('<q1@x>'))},
  });
  const {saved} = install('qq_mail', {reader});
  const retry = {account_address: ACCOUNT, provider_message_id: 'q9', provider_selection_id: 'q9', folder: 'inbox'};
  const input = baseInput('qq_mail', 'collect_page', {save_directory: SAVE_DIRECTORY,
    discovery: discovery({provider_mode: 'time_range', skip_provider_message_ids: ['q4'], retry_targets: [retry]})});
  const {result} = await call('collect_page', input);
  assert.deepEqual(Object.keys(result), ['schema_version', 'provider', 'account_address', 'discovery', 'captures', 'failures']);
  assert.equal(result.discovery.candidates.length, 4);
  assert.equal(result.captures.length, 2);
  assert.deepEqual(result.captures.map(capture => capture.target.provider_message_id), ['q1', 'q9']);
  assert.deepEqual(result.captures[0].target, result.discovery.candidates[0]);
  assert.deepEqual(result.captures[0].message, {account_address: lower, provider_message_id: 'q1', provider_selection_id: 'q1', provider_thread_id: 'q1',
    folder: 'inbox', received_at: '2026-11-01T01:02:03.000Z', read_state: 'read'});
  const bytes = eml('<q1@x>');
  assert.deepEqual(result.captures[0].original, {fileId: 'file_1', path: `/abs/Downloads/automation-script/${SAVE_DIRECTORY}/0/message.eml`, size: bytes.length,
    sha256: 'sha256:' + crypto.createHash('sha256').update(bytes).digest('hex'), mimeType: 'message/rfc822'});
  // The retained retry target uses its own endpoint and its index after the candidates.
  assert.equal(result.captures[1].message.read_state, 'unknown');
  assert.equal(saved[1].directory, `${SAVE_DIRECTORY}/3`);
  assert.ok(reader.calls.some(([name, target]) => name === 'prepareRetainedOriginal' && target.provider_message_id === 'q9'));
  assert.deepEqual(result.failures, [
    pageFailure(result.discovery.candidates[1], 'email_network_original_unqualified'),
    pageFailure(result.discovery.candidates[2], 'source_too_large'),
  ]);
  assert.deepEqual(result.failures[0], {target: result.discovery.candidates[1], error_code: 'email_network_original_unqualified', failure_scope: 'provider_operational', qualified: false});
  assert.equal(JSON.stringify(result).includes('inline_base64'), false);
});

test('collect_page reports a failed save as a local operational failure', async () => {
  const reader = fakeReader('gmail', {pages: [{rows: [gmailRow('b1')]}]});
  install('gmail', {reader, saveFile: async () => ({status: 'failed'})});
  const {result} = await call('collect_page', baseInput('gmail', 'collect_page', {save_directory: SAVE_DIRECTORY, discovery: discovery({provider_mode: 'time_range'})}));
  assert.deepEqual(result.failures.map(failure => [failure.error_code, failure.failure_scope, failure.qualified]), [['email_local_io', 'local_operational', false]]);
  assert.deepEqual(pageFailure({}, 'email_pinned_message_unavailable'), {target: {}, error_code: 'email_pinned_message_unavailable', failure_scope: 'mail_specific', qualified: true});
});

test('capture pins its target and returns metadata plus the saved original', async () => {
  const target = {account_address: ACCOUNT, provider_message_id: 'c1', provider_selection_id: gmailRow('c1').provider_thread_id, folder: 'inbox'};
  const reader = fakeReader('gmail', {pages: [{rows: [gmailRow('c0'), gmailRow('c1')]}]});
  const {saved} = install('gmail', {reader});
  const pinned = {account_address: lower, provider_message_id: 'c1', provider_selection_id: target.provider_selection_id, folder: 'inbox'};
  const {result} = await call('capture', baseInput('gmail', 'capture', {save_directory: SAVE_DIRECTORY, target, pinned}));
  assert.equal(result.status, 'collected');
  assert.deepEqual(Object.keys(result), ['schema_version', 'status', 'provider', 'message', 'original']);
  assert.deepEqual(result.message, {account_address: lower, provider_message_id: 'c1', provider_selection_id: target.provider_selection_id,
    provider_thread_id: target.provider_selection_id, provider_native_id: gmailRow('c1').native_message_id, folder: 'inbox',
    received_at: '2026-11-01T01:02:03.000Z', read_state: 'unread'});
  assert.equal(saved[0].directory, `${SAVE_DIRECTORY}/0`);
  assert.equal(saved[0].name, 'message.eml');
  assert.equal(reader.calls.find(([name]) => name === 'prepareOriginal')[1].provider_message_id, 'c1');
  // A journal pin that names another message is never rebound.
  const other = await call('capture', baseInput('gmail', 'capture', {save_directory: SAVE_DIRECTORY, target, pinned: {...pinned, provider_message_id: 'c0'}}));
  assert.equal(other.result.code, 'email_capture_invalid');
  const missing = await call('capture', baseInput('gmail', 'capture', {save_directory: SAVE_DIRECTORY, target: {...target, provider_message_id: 'c7'}}));
  assert.equal(missing.result.code, 'email_pinned_message_unavailable');
});

test('QQ capture requalifies its target in a two-second receipt window', async () => {
  const reader = fakeReader('qq_mail', {pages: () => ({rows: [qqRow('q1', '2026-11-01T01:02:03Z')]})});
  install('qq_mail', {reader});
  const target = {account_address: ACCOUNT, provider_message_id: 'q1', provider_selection_id: 'q1', received_at: '2026-11-01T01:02:03Z', folder: 'inbox'};
  const {result} = await call('capture', baseInput('qq_mail', 'capture', {save_directory: SAVE_DIRECTORY, target}));
  assert.equal(result.status, 'collected');
  const list = reader.calls.find(([name]) => name === 'listPage')[1];
  assert.deepEqual(list, {account_address: ACCOUNT, interval_start: '2026-11-01T01:02:02.000Z', interval_end: '2026-11-01T01:02:04.000Z', page: 0, folder: 'inbox', provider_mode: 'time_range'});
  const shifted = await call('capture', baseInput('qq_mail', 'capture', {save_directory: SAVE_DIRECTORY, target: {...target, received_at: '2026-11-01T01:02:03.5Z'}}));
  assert.equal(shifted.result.code, 'email_message_identity_invalid');
});

test('read: unpinned needs an interval; sent_match selects the Sent message', async () => {
  install('gmail', {reader: fakeReader('gmail')});
  const plain = await call('read', baseInput('gmail', 'read', {save_directory: SAVE_DIRECTORY}));
  assert.equal(plain.result.code, 'email_network_interval_required');
  const row = {provider_message_id: '1a', provider_thread_id: 'thread-f:99', provider_selection_id: 'thread-f:99', native_message_id: 'msg-f:26', folder: 'sent', sent: true, draft: false, unread: false};
  const sentMatch = {folder: 'sent', subject: 'Hello', recipient: 'to@example.com', interval_start: '2026-11-01T00:00:00Z', interval_end: '2026-11-01T01:00:00Z'};
  const reader = fakeReader('gmail', {sentMatch: () => ({provider: 'gmail', account_address: lower, rows: [row], unsupported_rows: 0, scan_complete: true})});
  install('gmail', {reader});
  const {result} = await call('read', baseInput('gmail', 'read', {save_directory: SAVE_DIRECTORY, sent_match: sentMatch, account_address: ACCOUNT}));
  assert.equal(result.status, 'collected');
  assert.equal(result.message.folder, 'sent');
  assert.equal(result.message.provider_native_id, 'msg-f:26');
  assert.deepEqual(reader.calls.find(([name]) => name === 'prepareOriginal')[1], {account_address: lower, provider_message_id: '1a', folder: 'sent', provider_selection_id: 'thread-f:99'});
  install('qq_mail', {reader: fakeReader('qq_mail')});
  const qq = await call('read', baseInput('qq_mail', 'read', {save_directory: SAVE_DIRECTORY, sent_match: sentMatch, account_address: ACCOUNT}));
  assert.equal(qq.result.code, 'email_network_capability_unavailable');

});

test('mark_read reselects the target and confirm_only never repeats the write', async () => {
  const target = {account_address: ACCOUNT, provider_message_id: 'q1', provider_selection_id: 'q1', received_at: '2026-11-01T01:02:03Z', folder: 'inbox'};
  const mailboxID = 'mb_' + crypto.createHash('sha256').update(`qq_mail\0${lower}`).digest('hex').slice(0, 32);
  const mailID = 'mail_' + crypto.createHash('sha256').update(`${mailboxID}\0q1`).digest('hex').slice(0, 32);
  const capture = {manifest_path: `email/2026/11/01/${OWNER_SCOPE}/${mailboxID}/${mailID}/source/cap_${'c'.repeat(32)}/capture.json`, manifest_sha256: 'sha256:' + 'd'.repeat(64),
    mail_id: mailID, mailbox_id: mailboxID, capture_id: 'cap_' + 'c'.repeat(32), attachments_count: 0, read_state: 'unread'};
  const reader = fakeReader('qq_mail', {pages: () => ({rows: [qqRow('q1', '2026-11-01T01:02:03Z')]})});
  install('qq_mail', {reader});
  let value = await call('mark_read', baseInput('qq_mail', 'mark_read', {target, committed_capture: capture}));
  assert.deepEqual({...value.result, observed_at: 0}, {schema_version: 1, provider: 'qq_mail', target, read_state: 'read', observed_at: 0});
  assert.ok(reader.calls.some(([name]) => name === 'markRead'));
  assert.equal(reader.calls.some(([name]) => name === 'resetRound'), false);
  reader.calls.length = 0;
  value = await call('mark_read', baseInput('qq_mail', 'mark_read', {target, committed_capture: capture, confirm_only: true}));
  assert.equal(value.result.read_state, 'read');
  assert.deepEqual(reader.calls.filter(([name]) => /Read$/u.test(name)).map(([name]) => name), ['confirmRead']);
  const failing = fakeReader('qq_mail', {pages: () => ({rows: [qqRow('q1', '2026-11-01T01:02:03Z')]}), markRead: () => { throw coded('email_network_mark_read_unqualified'); }});
  install('qq_mail', {reader: failing});
  value = await call('mark_read', baseInput('qq_mail', 'mark_read', {target, committed_capture: capture}));
  assert.equal(value.result.read_state, 'unknown');
  install('qq_mail', {reader: fakeReader('qq_mail', {pages: () => ({rows: []})})});
  value = await call('mark_read', baseInput('qq_mail', 'mark_read', {target, committed_capture: capture}));
  assert.equal(value.result.code, 'email_pinned_message_unavailable');
  value = await call('mark_read', baseInput('qq_mail', 'mark_read', {target, committed_capture: {...capture, mail_id: 'mail_' + 'e'.repeat(32)}}));
  assert.equal(value.result.code, 'invalid_request');
  value = await call('mark_read', baseInput('qq_mail', 'mark_read', {target, committed_capture: capture, confirm_only: 'yes'}));
  assert.equal(value.result.code, 'invalid_request');
});

test('enumerate_thread pages thread members with the App-CLI continuation', async () => {
  const thread = {account_address: ACCOUNT, provider_selection_id: 'thread-f:1', provider_thread_id: 'thread-f:1', folder: 'inbox'};
  const rows = ['e1', 'e2', 'e3'].map(id => ({...gmailRow(id, 'thread-f:1')}));
  install('gmail', {reader: fakeReader('gmail', {pages: [{rows}]})});
  const first = await call('enumerate_thread', baseInput('gmail', 'enumerate_thread', {thread, continuation: '', limit: 2}));
  const digest = crypto.createHash('sha256').update(JSON.stringify(['gmail', thread, ['e1', 'e2', 'e3']])).digest('hex');
  assert.equal(first.result.status, 'partial');
  assert.equal(first.result.coverage.continuation, `${digest}:2`);
  assert.deepEqual(first.result.members[0], {target: {account_address: ACCOUNT, provider_message_id: 'e1', provider_selection_id: 'thread-f:1', provider_thread_id: 'thread-f:1', folder: 'inbox'},
    direction: 'inbound', draft: false, read_state: 'unread', received_at: '2026-11-01T01:02:03.000Z'});
  const second = await call('enumerate_thread', baseInput('gmail', 'enumerate_thread', {thread, continuation: `${digest}:2`, limit: 2}));
  assert.equal(second.result.status, 'complete_for_observation');
  assert.deepEqual(second.result.members.map(member => member.target.provider_message_id), ['e3']);
});

test('Outlook relearns its range search through the search box once', async () => {
  let learned = false, armed = null;
  const events = [];
  const field = {value: '', focus() { events.push('focus'); }, dispatchEvent(event) { events.push(event.type); if (event.type === 'keydown' && event.key === 'Enter' && armed) learned = true; }};
  const reader = fakeReader('outlook', {
    armRangeSearch(request) { armed = request; return {query: 'received>=x AND received<y'}; },
    pages: () => learned ? {rows: [], scope: 'inbound_received'} : coded('email_network_template_unlearned'),
  });
  const {window} = install('outlook', {reader});
  window.document = {querySelector: selector => selector === '#topSearchInput' ? field : null};
  const {result} = await call('collect_page', baseInput('outlook', 'collect_page', {save_directory: SAVE_DIRECTORY, discovery: discovery({provider_mode: 'time_range'})}));
  assert.equal(result.discovery.status, 'empty');
  assert.equal(field.value, 'received>=x AND received<y');
  assert.deepEqual(events, ['focus', 'input', 'change', 'keydown', 'keypress', 'keyup']);
  assert.equal(reader.calls.filter(([name]) => name === 'listPage').length, 2);
});
