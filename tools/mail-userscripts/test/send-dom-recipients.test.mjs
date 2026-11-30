import assert from 'node:assert/strict';
import test from 'node:test';
import {recipientsAlreadyMatch} from '../src/handlers/send/dom.mjs';

test('a reply keeps prefilled recipients that already equal the request', async () => {
  const readback = {to: ['Owner@QQ.com'], cc: []};
  assert.equal(await recipientsAlreadyMatch(readback, 'to', ['Owner@qq.com']), true);
  assert.equal(await recipientsAlreadyMatch(readback, 'cc', []), true);
});

test('different, extra, missing or unparsed recipients are cleared and retyped', async () => {
  assert.equal(await recipientsAlreadyMatch({to: ['a@qq.com']}, 'to', ['b@qq.com']), false);
  assert.equal(await recipientsAlreadyMatch({to: ['A@qq.com']}, 'to', ['a@qq.com']), false);
  assert.equal(await recipientsAlreadyMatch({to: ['a@qq.com', 'b@qq.com']}, 'to', ['a@qq.com']), false);
  assert.equal(await recipientsAlreadyMatch({to: []}, 'to', ['a@qq.com']), false);
  assert.equal(await recipientsAlreadyMatch({to: ['']}, 'to', ['']), false);
});

test('a readback error, such as pending text, never counts as a match', async () => {
  assert.equal(await recipientsAlreadyMatch({error: 'email_recipient_verification_failed', check: 'pending_to'}, 'to', ['a@qq.com']), false);
  assert.equal(await recipientsAlreadyMatch(null, 'to', ['a@qq.com']), false);
});
