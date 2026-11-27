import test from 'node:test';
import assert from 'node:assert/strict';
import {attachmentURLValid, recipientDigest, validateSend} from '../src/handlers/send/validate.mjs';
import {ACCOUNT, OPERATION, appCliDigest, attachmentURL, call, input, install} from './send-helpers.mjs';

const strip = value => { const {operation_id: _, ...rest} = value; return rest; };
const rejects = async (value, code = 'email_send_invalid_input') =>
  assert.rejects(validateSend(strip(value), 'qq_mail', OPERATION), error => error.code === code);

test('a managed compose input normalizes like App-CLI validateManagedSend', async () => {
  install();
  const request = await validateSend(strip(input({}, {cc: ['Copy@Example.com']})), 'qq_mail', OPERATION);
  assert.equal(request.mode, 'compose');
  assert.equal(request.account_address, 'Owner@qq.com');
  assert.deepEqual(request.message.to, ['Friend@Example.COM']);
  assert.deepEqual(request.message.cc, ['Copy@Example.com']);
  assert.deepEqual(request.message.attachments, []);
  assert.equal(request.recipient_digest, appCliDigest(['Friend@Example.COM'], ['Copy@Example.com']));
});

test('recipient digest equals App-CLI sha256(JSON.stringify({to, cc})) over the raw arrays', async () => {
  for (const [to, cc] of [[['a@b.co'], []], [['X@Y.ORG', 'z@q.cn'], ['c@d.io']], [['名字@例子.中国'], []]]) {
    assert.equal(await recipientDigest(to, cc), appCliDigest(to, cc));
  }
  install();
  // An omitted cc digests as [] exactly like App-CLI's `m.cc ?? []`.
  const request = await validateSend(strip(input()), 'qq_mail', OPERATION);
  assert.equal(request.recipient_digest, appCliDigest(['Friend@Example.COM'], []));
});

test('invalid inputs are email_send_invalid_input', async () => {
  install();
  await rejects(input({extra: 1}));
  await rejects(input({mode: 'forward'}));
  await rejects(input({account_address: 'not-an-address'}));
  await rejects(input({}, {to: []}));
  await rejects(input({}, {to: ['a@b.co', 'a@B.CO']}));
  await rejects(input({}, {subject: '   '}));
  await rejects(input({}, {subject: 'two\nlines'}));
  await rejects(input({}, {body: {format: 'html', content: 'x'}}));
  await rejects(input({}, {body: {format: 'text', content: 'x'.repeat(204801)}}));
  await rejects(input({}, {bcc: ['a@b.co']}));
  await rejects(input({mode: 'reply'}));
  await rejects(input({reply_target: {}}));
  const target = {account_address: ACCOUNT, provider_message_id: 'ZC1', provider_selection_id: 'ZC1', folder: 'inbox', subject: 'Hi'};
  await rejects(input({mode: 'reply', reply_target: {...target, account_address: 'other@qq.com'}}));
  await rejects(input({mode: 'reply', reply_target: {...target, recovery_capture: {}}}));
  const ok = await validateSend(strip(input({mode: 'reply', reply_target: {...target, provider_native_id: 'msg-f:1'}})), 'qq_mail', OPERATION);
  assert.equal(ok.mode, 'reply');
});

test('attachments need the loopback URL of this operation and index', async () => {
  install();
  const item = (index, extra = {}) => ({name: `f${index}.txt`, size_bytes: 3, sha256: 'sha256:' + '0'.repeat(64), url: attachmentURL(index), ...extra});
  const request = await validateSend(strip(input({}, {attachments: [item(0), item(1)]})), 'qq_mail', OPERATION);
  assert.equal(request.message.attachments.length, 2);
  await rejects(input({}, {attachments: [item(1)]}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [item(0, {url: attachmentURL(0, 'other-op')})]}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [item(0, {url: attachmentURL(0).replace('127.0.0.1', 'localhost')})]}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [item(0, {path: 'x'})]}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [item(0, {name: '.hidden'})]}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [item(0), item(1, {name: 'f0.txt'})]}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [0, 1, 2, 3, 4, 5].map(index => item(index))}), 'email_attachment_invalid');
  await rejects(input({}, {attachments: [item(0, {size_bytes: (10 << 20) + 1})]}), 'email_attachment_limit');
  // Reconcile accepts the empty URL (App-CLI accepted an empty path).
  const reconcile = await validateSend(strip(input({mode: 'reconcile'}, {attachments: [item(0, {url: ''})]})), 'qq_mail', OPERATION);
  assert.equal(reconcile.message.attachments[0].url, '');
  assert.equal(attachmentURLValid(attachmentURL(0).replace(OPERATION, encodeURIComponent('a:b')), 'a:b', 0), true);
});

test('the registered handler returns the error result for invalid input', async () => {
  install();
  assert.deepEqual(await call(input({save_directory: 'mail/' + 'a'.repeat(32)})), {schema_version: 1, status: 'error', provider: 'qq_mail', code: 'email_send_invalid_input'});
  assert.deepEqual(await call({...input(), operation_id: undefined}), {schema_version: 1, status: 'error', provider: 'qq_mail', code: 'email_send_invalid_input'});
  assert.equal((await call(input({provider: 'gmail'}))).code, 'email_send_invalid_input');
  assert.equal((await call(input({}, {to: ['bad']}))).code, 'email_send_invalid_input');
});
