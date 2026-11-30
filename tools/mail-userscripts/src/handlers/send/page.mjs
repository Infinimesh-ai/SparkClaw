// In-page replacements for the Playwright actions App-CLI's send used
// (click, fill, press, focus, waitFor). The handler only has synthetic events:
// every action targets one element the provider DOM proof already selected,
// and every effect is read back before it counts.
import {MailError, constants, delay, host} from '../common.mjs';

export const win = () => host().window;

export function visible(node) {
  const w = win();
  if (!node?.isConnected) return false;
  const rect = node.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0 && w.getComputedStyle(node).visibility !== 'hidden';
}

export async function waitFor(get, timeoutMs, step = 100) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const value = await get();
    if (value) return value;
    if (Date.now() >= deadline) return null;
    await delay(step);
  }
}

export function click(node) {
  if (!node?.isConnected) throw new MailError('email_draft_fields_unverified');
  node.click();
}

export function focus(node) {
  const w = win();
  node.focus();
  // A background tab has no window focus: focus() alone fires no event, and
  // Gmail expands collapsed recipient rows on focus.
  node.dispatchEvent(new w.FocusEvent('focus'));
  node.dispatchEvent(new w.FocusEvent('focusin', {bubbles: true}));
}

// Value setter of the page's own prototype so React/Closure state observes it.
export function setValue(node, value) {
  const w = win();
  const proto = node.tagName === 'TEXTAREA' ? w.HTMLTextAreaElement.prototype : w.HTMLInputElement.prototype;
  node.focus();
  Object.getOwnPropertyDescriptor(proto, 'value').set.call(node, value);
  node.dispatchEvent(new w.InputEvent('input', {bubbles: true, composed: true, inputType: 'insertText', data: value}));
  node.dispatchEvent(new w.Event('change', {bubbles: true}));
}

// Playwright `fill` on a contenteditable selects its contents and inserts the
// text with the browser's own editing command; execCommand('insertText') is
// the same editing path (one DIV per following line in Chromium).
export function fillEditable(node, value) {
  const w = win(), d = w.document;
  node.focus();
  const selection = w.getSelection();
  const range = d.createRange();
  range.selectNodeContents(node);
  selection.removeAllRanges();
  selection.addRange(range);
  if (value === '') d.execCommand('delete', false);
  else if (!d.execCommand('insertText', false, value)) throw new MailError('email_draft_fields_unverified');
}

export function fill(node, value) {
  if (!node?.isConnected) throw new MailError('email_draft_fields_unverified');
  if (node.isContentEditable || node.getAttribute?.('contenteditable') === 'true') fillEditable(node, value);
  else setValue(node, value);
}

// Focuses a field so the provider's own focus handler runs. In a window
// without system focus (three mail windows, one focused) element.focus()
// moves activeElement but fires no focus event, and QQ's compose subject then
// reverts what is typed. Dispatch the events the browser withheld.
export function focusField(node) {
  const w = win(), d = w.document;
  node.focus();
  if (d.activeElement === node && !d.hasFocus()) {
    node.dispatchEvent(new w.FocusEvent('focus', {composed: true}));
    node.dispatchEvent(new w.FocusEvent('focusin', {bubbles: true, composed: true}));
  }
}

// Replaces an input's value through the browser's editing command, preceded
// by a keydown: QQ's reply subject reverts a value set through the setter or
// an editing command alone, and keeps one typed this way (verified on work2).
export function typeValue(node, value) {
  const w = win(), d = w.document;
  if (!node?.isConnected) throw new MailError('email_draft_fields_unverified');
  focusField(node);
  if (typeof node.select === 'function') node.select();
  const key = value ? value[0] : 'Backspace';
  node.dispatchEvent(new w.KeyboardEvent('keydown', {key, bubbles: true, cancelable: true, composed: true}));
  const ok = value ? d.execCommand('insertText', false, value) : d.execCommand('delete', false);
  node.dispatchEvent(new w.KeyboardEvent('keyup', {key, bubbles: true, composed: true}));
  if (!ok) throw new MailError('email_draft_fields_unverified');
}

const KEYS = {Enter: 13, Backspace: 8, Escape: 27};
export function press(node, key) {
  const w = win();
  const init = {key, code: key, keyCode: KEYS[key], which: KEYS[key], bubbles: true, cancelable: true, composed: true};
  const event = (type) => {
    const value = new w.KeyboardEvent(type, init);
    // Older engines ignore legacy members in the init dictionary.
    if (value.keyCode !== KEYS[key]) {
      try {
        Object.defineProperty(value, 'keyCode', {get: () => KEYS[key]});
        Object.defineProperty(value, 'which', {get: () => KEYS[key]});
      } catch { /* The key name still identifies the key. */ }
    }
    return value;
  };
  node.dispatchEvent(event('keydown'));
  node.dispatchEvent(event('keypress'));
  node.dispatchEvent(event('keyup'));
}

// Waits for the Reader from the companion grantless script (no failure when
// absent: the caller decides).
export async function waitReader(method, timeoutMs = 5000) {
  return waitFor(() => {
    const value = win().SparkClawMailReader;
    return value?.provider === constants().provider && value.version === '0.2.0' && (!method || typeof value[method] === 'function') ? value : null;
  }, timeoutMs);
}

// App-CLI managed-send.mjs `verifySendAccount`: the Reader's case-insensitive
// account identity must equal the request's account; hydration is awaited.
export async function verifySendAccount(account, timeoutMs = 12000) {
  const reader = await waitReader('checkAccount', 5000);
  if (!reader) throw new MailError('email_network_capability_unavailable');
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    try {
      if (reader.checkAccount({account_address: account}) === true) return;
      throw new MailError('email_account_identity_mismatch');
    } catch (error) {
      if (error instanceof MailError) throw error;
      if (error?.code === 'email_login_required') throw new MailError('email_login_required');
      if (error?.code !== 'email_account_identity_unavailable' || Date.now() >= deadline) {
        throw new MailError(error?.code === 'email_account_identity_unavailable' ? 'email_account_identity_unavailable' : 'email_account_identity_mismatch');
      }
    }
    await delay(200);
  }
}
