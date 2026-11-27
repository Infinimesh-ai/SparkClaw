import test from 'node:test';
import assert from 'node:assert/strict';
import {OPERATION, attachmentServer, attachmentURL, call, fakeReader, gmStore, input, install, sha256} from './send-helpers.mjs';
import {fetchAttachments} from '../src/handlers/send/attachments.mjs';

const bytes = new TextEncoder().encode('attachment bytes');
const item = (index, extra = {}) => ({name: `f${index}.txt`, size_bytes: bytes.length, sha256: sha256(bytes), url: attachmentURL(index), ...extra});

function guardedPage(provider = 'qq_mail') {
  const {reader, calls} = fakeReader(provider);
  const document = new Proxy({}, {get() { throw new Error('page touched'); }});
  return {reader, calls, window: {document}};
}

test('verified attachments are fetched once each, in order', async () => {
  const server = attachmentServer({[attachmentURL(0)]: bytes, [attachmentURL(1)]: bytes});
  install({xhr: server.xhr});
  const files = await fetchAttachments([item(0), item(1, {name: 'g.txt'})]);
  assert.deepEqual(files.map(file => [file.name, file.size_bytes, file.bytes.length]), [['f0.txt', bytes.length, bytes.length], ['g.txt', bytes.length, bytes.length]]);
  assert.deepEqual(server.requests, [attachmentURL(0), attachmentURL(1)]);
});

test('a hash mismatch fails before any provider call or marker', async () => {
  for (const provider of ['qq_mail', 'gmail']) {
    const server = attachmentServer({[attachmentURL(0)]: bytes});
    const page = guardedPage(provider);
    const store = gmStore();
    install({provider, reader: page.reader, window: page.window, store, xhr: server.xhr});
    const result = await call(input({provider}, {attachments: [item(0, {sha256: 'sha256:' + '1'.repeat(64)})]}));
    assert.deepEqual(result, {schema_version: 1, status: 'error', provider, code: 'email_attachment_changed'});
    assert.equal(page.calls.length, 0);
    assert.equal(store.GM_getValue('send:' + OPERATION, null), null);
  }
});

test('a size mismatch or a failed fetch is email_attachment_invalid before any provider call', async () => {
  for (const [files, attachment] of [[{[attachmentURL(0)]: bytes}, item(0, {size_bytes: bytes.length + 1})], [{}, item(0)]]) {
    const server = attachmentServer(files);
    const page = guardedPage();
    install({reader: page.reader, window: page.window, xhr: server.xhr});
    assert.equal((await call(input({}, {attachments: [attachment]}))).code, 'email_attachment_invalid');
    assert.equal(page.calls.length, 0);
  }
});

test('Outlook refuses attachments before fetching them', async () => {
  const server = attachmentServer({[attachmentURL(0)]: bytes});
  const page = guardedPage('outlook');
  install({provider: 'outlook', reader: page.reader, window: page.window, xhr: server.xhr});
  assert.equal((await call(input({provider: 'outlook'}, {attachments: [item(0)]}))).code, 'email_attachment_control_unavailable');
  assert.equal(server.requests.length, 0);
  assert.equal(page.calls.length, 0);
});

test('a missing GM_xmlhttpRequest is a configuration error, not a provider effect', async () => {
  const page = guardedPage();
  install({reader: page.reader, window: page.window});
  assert.equal((await call(input({}, {attachments: [item(0)]}))).code, 'email_send_configuration_error');
  assert.equal(page.calls.length, 0);
});
