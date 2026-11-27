import test from 'node:test';
import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import fs from 'node:fs';

import {networkListPage} from '../src/handlers/network.mjs';
import {ACCOUNT, fakeReader, install} from './read-fixtures.mjs';

// Optional: point APP_CLI_MAIL_DIR at an App-CLI checkout's
// runtimes/browser/applications/mail (release 41, bcc55506) to compare with
// the module this code was ported from.
const APP_CLI = process.env.APP_CLI_MAIL_DIR ? `${process.env.APP_CLI_MAIL_DIR}/lib/network-reader.mjs` : '';
const hasAppCLI = Boolean(APP_CLI) && fs.existsSync(APP_CLI);

const lower = ACCOUNT.toLowerCase();
const options = (fields = {}) => ({lane: 'recent_inbound', account_address: ACCOUNT, interval_start: '2026-11-01T00:00:00Z', interval_end: '2026-11-02T00:00:00.123456Z', continuation: '', limit: 2, ...fields});
const gmailRow = n => ({provider_message_id: n.toString(16), provider_thread_id: `thread-f:${n}`, native_message_id: `msg-f:${n}`, unread: n % 2 === 0, inbox: true, draft: false, sent: false, received_at: `2026-11-01T0${n % 10}:00:00.000Z`});
const qqRow = n => ({provider_message_id: `ZC${n}`, provider_selection_id: `ZC${n}`, provider_thread_id: `ZC${n}`, folder: 'inbox', unread: false, received_at: `2026-11-01T0${n % 10}:00:00.000Z`});

function pagesFor(provider, mutate = {}) {
  const row = provider === 'gmail' ? gmailRow : qqRow;
  const pages = [
    {rows: [row(1), row(2), row(3)], has_next: true, next_page: 1},
    {rows: [row(4), row(5)], has_next: true},
    {rows: [row(6)], has_next: false},
  ];
  return request => mutate[request.page] ?? pages[request.page];
}

// Runs App-CLI's page.evaluate code against the same fake window.
function appCLITab(window) {
  return {runReadCode: async code => {
    globalThis.window = window;
    try {
      const run = new Function(`return (${code})`)();
      return await run({evaluate: (fn, arg) => fn(arg)});
    } finally { delete globalThis.window; }
  }};
}

const strip = result => result && {...result, discovery: {...result.discovery, observed_at: 0}};

async function walk(provider, run, pages) {
  const steps = [];
  let continuation = '';
  for (let step = 0; step < 12; step++) {
    const result = strip(await run(options({continuation})));
    steps.push(result);
    continuation = result.discovery.coverage.continuation;
    if (!continuation) break;
  }
  return steps;
}

for (const provider of ['gmail', 'qq_mail']) {
  test(`${provider} continuations are byte-identical to App-CLI release 41`, {skip: !hasAppCLI && 'App-CLI checkout not present'}, async () => {
    const {networkListPage: appCLIListPage} = await import(APP_CLI);
    const reader = fakeReader(provider, {pages: pagesFor(provider)});
    const {window} = install(provider, {reader});
    const ours = await walk(provider, value => networkListPage(provider, value, {}), pagesFor(provider));
    const theirs = await walk(provider, value => appCLIListPage(appCLITab(window), provider, value, {}), pagesFor(provider));
    assert.ok(ours.length >= 4);
    assert.equal(ours.at(-1).discovery.status, 'listed');
    assert.equal(ours.at(-1).discovery.coverage.scan_complete, true);
    assert.deepEqual(ours, theirs);
    // A continuation App-CLI persisted resumes identically here.
    for (const step of theirs.slice(0, -1)) {
      const persisted = step.discovery.coverage.continuation;
      assert.deepEqual(strip(await networkListPage(provider, options({continuation: persisted}), {})),
        strip(await appCLIListPage(appCLITab(window), provider, options({continuation: persisted}), {})));
    }
    // A changed prefix discards the boundary in both implementations.
    const last = theirs.at(-2).discovery.coverage.continuation;
    const changed = {0: {rows: [(provider === 'gmail' ? gmailRow : qqRow)(9)], has_next: true, next_page: 1}};
    reader.listPage = async request => ({provider, account_address: lower, page: request.page, unsupported_rows: 0, has_next: false,
      ...(provider === 'gmail' ? {} : {scope: 'inbound_received'}), ...pagesFor(provider, changed)(request)});
    const a = strip(await networkListPage(provider, options({continuation: last}), {}));
    const b = strip(await appCLIListPage(appCLITab(window), provider, options({continuation: last}), {}));
    assert.equal(a.discovery.coverage.reason, 'network_page_changed');
    assert.deepEqual(a, b);
  });
}

test('continuation encoding matches a node:crypto recomputation', async () => {
  install('gmail', {reader: fakeReader('gmail', {pages: pagesFor('gmail')})});
  const first = await networkListPage('gmail', options(), {});
  const hash = value => crypto.createHash('sha256').update(JSON.stringify(value)).digest('hex');
  const scope = hash(['gmail', lower, '2026-11-01T00:00:00Z', '2026-11-02T00:00:00.123456Z']);
  const rows = [gmailRow(1), gmailRow(2), gmailRow(3)];
  const digest = hash([rows.map(row => [row.provider_message_id, row.provider_thread_id, row.received_at]), 0, true, 1, undefined]);
  const expected = 'n1:' + Buffer.from(JSON.stringify({s: scope, p: 0, o: 2, d: digest, h: scope})).toString('base64url');
  assert.equal(first.discovery.coverage.continuation, expected);
  const second = await networkListPage('gmail', options({continuation: expected}), {});
  const next = JSON.parse(Buffer.from(second.discovery.coverage.continuation.slice(3), 'base64url').toString('utf8'));
  assert.deepEqual(Object.keys(next), ['s', 'p', 'o', 'd', 'h']);
  assert.deepEqual(next, {s: scope, p: 1, o: 0, d: '', h: hash([scope, digest])});
  await assert.rejects(networkListPage('gmail', options({continuation: 'n1:' + Buffer.from('{"s":"x"}').toString('base64url')}), {}), {code: 'email_cursor_invalid'});
  await assert.rejects(networkListPage('gmail', options({continuation: 'n1:' + Buffer.from(JSON.stringify({s: hash(['other']), p: 0, o: 0, d: '', h: scope})).toString('base64url')}), {}), {code: 'email_cursor_invalid'});
});
