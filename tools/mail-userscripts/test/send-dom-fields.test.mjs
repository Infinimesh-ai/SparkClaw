import assert from 'node:assert/strict';
import test from 'node:test';
import {identityTransform, inertPseudo} from '../src/handlers/send/dom.mjs';
import {focusField} from '../src/handlers/send/page.mjs';
import {install} from './send-helpers.mjs';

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

function fakePage(hasFocus) {
  const events = [];
  const node = {focus() { document.activeElement = node; }, dispatchEvent(event) { events.push(event.type); return true; }};
  const document = {activeElement: null, hasFocus: () => hasFocus};
  class FocusEvent { constructor(type) { this.type = type; } }
  install({window: {document, FocusEvent}});
  return {node, events};
}

test('a field in a window without system focus gets the focus events the browser withheld', () => {
  const {node, events} = fakePage(false);
  focusField(node);
  assert.deepEqual(events, ['focus', 'focusin']);
});

test('a field in the focused window gets no extra events', () => {
  const {node, events} = fakePage(true);
  focusField(node);
  assert.deepEqual(events, []);
});
