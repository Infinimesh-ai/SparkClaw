import assert from 'node:assert/strict';
import test from 'node:test';
import {identityTransform, inertPseudo, qqSubject, setQQSubject} from '../src/handlers/send/dom.mjs';

test('an identity matrix reads as no transform; any other matrix does not', () => {
  assert.equal(identityTransform('none'), true);
  assert.equal(identityTransform('matrix(1, 0, 0, 1, 0, 0)'), true);
  assert.equal(identityTransform('matrix(1, 0, 0, 1, 0, 1)'), false);
  assert.equal(identityTransform('matrix(-1, 0, 0, 1, 0, 0)'), false);
});

test("QQ's transparent editor glyph is inert; visible pseudo text is not", () => {
  assert.equal(inertPseudo({content: 'none'}), true);
  assert.equal(inertPseudo({content: '"n"', position: 'absolute', pointerEvents: 'none', color: 'rgba(0, 0, 0, 0)'}), true);
  assert.equal(inertPseudo({content: '"n"', position: 'absolute', pointerEvents: 'none', color: 'rgb(0, 0, 0)'}), false);
  assert.equal(inertPseudo({content: '"n"', position: 'static', pointerEvents: 'none', color: 'transparent'}), false);
  assert.equal(inertPseudo({content: '"n"', position: 'absolute', pointerEvents: 'auto', color: 'transparent'}), false);
});

// A QQ compose root as React exposes it: the draft state is the props value.
function qqRoot(state) {
  return {['__reactInternalInstance$test']: {return: {memoizedProps: {value: state}}}};
}

test('QQ subject is written into the draft state QQ sends from', () => {
  const calls = [];
  const state = {subject: '', updateData(change) { calls.push(change); Object.assign(state, change); }};
  setQQSubject(qqRoot(state), '出差报销材料清单（1130-J）');
  assert.deepEqual(calls, [{subject: '出差报销材料清单（1130-J）'}]);
  setQQSubject(qqRoot(state), '出差报销材料清单（1130-J）');
  assert.equal(calls.length, 1, 'an equal state is not written again');
  assert.throws(() => setQQSubject(qqRoot({subject: ''}), 'x'), /email_draft_fields_unverified/);
});

test('QQ subject readback is the draft state, and only when the field shows it', () => {
  const root = qqRoot({subject: '周会材料'});
  assert.equal(qqSubject(root, {type: 'text', value: '周会材料'}), '周会材料');
  // The live failure: the field shows the typed subject, the state is empty.
  assert.equal(qqSubject(qqRoot({subject: ''}), {type: 'text', value: '周会材料'}), null);
  assert.equal(qqSubject(root, {type: 'text', value: '别的主题'}), null);
  assert.equal(qqSubject({}, {type: 'text', value: '周会材料'}), null);
});
