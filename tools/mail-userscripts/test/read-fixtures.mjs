// Shared fakes for the receive-side handler tests: a scripted Reader, GM.mcp
// and a minimal DOM. No provider request is ever made.
import {setHost} from '../src/handlers/common.mjs';

export const ACCOUNT = 'Owner@Example.com';
export const OWNER_SCOPE = 'a'.repeat(64);
export const SAVE_DIRECTORY = 'mail/' + 'b'.repeat(32);

export function eml(id = '<m1@example.com>', extra = '') {
  return new TextEncoder().encode(`From: sender@example.com\r\nMessage-ID: ${id}\r\nSubject: s\r\n\r\nbody${extra}`);
}

const base64 = bytes => Buffer.from(bytes).toString('base64');

export function inlineOriginal(account, id, bytes = eml()) {
  return {selector: '#sparkclaw-mail-original', account_address: account.toLowerCase(), provider_message_id: id, bytes: bytes.length, inline_bytes: bytes.length, inline_base64: base64(bytes)};
}

export const coded = code => Object.assign(new Error(code), {code});

// A Reader whose list pages are given per page index.
export function fakeReader(provider, {account = ACCOUNT, pages = [], snapshotRows = [], originals = {}, markRead, confirmRead, sentMatch, ...rest} = {}) {
  const calls = [];
  const lower = account.toLowerCase();
  const reader = {
    version: '0.2.0', provider, calls,
    resetRound({account_address}) {
      calls.push(['resetRound', account_address]);
      if (account_address?.toLowerCase() !== lower) throw coded('email_account_identity_mismatch');
      return {provider, account_address: lower};
    },
    checkAccount() { return true; },
    snapshot(request) {
      calls.push(['snapshot', request]);
      if (request.account_address && request.account_address.toLowerCase() !== lower) throw coded('email_account_identity_mismatch');
      return {provider, account_address: lower, rows: snapshotRows, unsupported_rows: 0, scan_complete: false};
    },
    async listPage(request) {
      calls.push(['listPage', request]);
      const page = typeof pages === 'function' ? pages(request) : pages[request.page];
      if (page instanceof Error) throw page;
      if (!page) throw coded('email_network_list_unqualified');
      return {provider, account_address: lower, page: request.page, unsupported_rows: 0, has_next: false, ...(provider === 'gmail' ? {} : {scope: 'inbound_received'}), ...page};
    },
    async prepareOriginal(target) {
      calls.push(['prepareOriginal', target]);
      const value = originals[target.provider_message_id];
      if (value instanceof Error) throw value;
      return value ?? inlineOriginal(lower, target.provider_message_id);
    },
    async prepareRetainedOriginal(target) {
      calls.push(['prepareRetainedOriginal', target]);
      const value = originals[target.provider_message_id];
      if (value instanceof Error) throw value;
      return value ?? inlineOriginal(lower, target.provider_message_id);
    },
    async markRead(target) {
      calls.push(['markRead', target]);
      return markRead ? markRead(target) : {provider, account_address: lower, provider_message_id: target.provider_message_id, read_state: 'read'};
    },
    async confirmRead(target) {
      calls.push(['confirmRead', target]);
      return confirmRead ? confirmRead(target) : {provider, account_address: lower, provider_message_id: target.provider_message_id, read_state: 'read'};
    },
    async resolveSentMatch(request) {
      calls.push(['resolveSentMatch', request]);
      return sentMatch(request);
    },
    ...rest,
  };
  return reader;
}

// A DOM element registered under simple selectors.
export function element({selectors, text = '', attributes = {}, visible = true}) {
  return {selectors, innerText: text, textContent: text, isConnected: true,
    getAttribute: name => attributes[name] ?? null,
    getBoundingClientRect: () => visible ? {width: 10, height: 10} : {width: 0, height: 0}};
}

export function fakeDocument(elements = []) {
  return {
    querySelectorAll: selector => {
      const parts = selector.split(',').map(part => part.trim());
      return elements.filter(item => item.selectors.some(name => parts.includes(name)));
    },
    querySelector(selector) { return this.querySelectorAll(selector)[0] ?? null; },
  };
}

export function install(provider, {reader, href, elements = [], window: extra = {}, saveFile, report} = {}) {
  const saved = [], reports = [];
  const win = {
    SparkClawMailReader: reader,
    location: {href: href ?? {qq_mail: 'https://wx.mail.qq.com/home/index', gmail: 'https://mail.google.com/mail/u/0/#inbox', outlook: 'https://outlook.live.com/mail/0/'}[provider]},
    document: fakeDocument(elements),
    getComputedStyle: () => ({display: 'block', visibility: 'visible', opacity: '1'}),
    Event: class { constructor(type, init) { this.type = type; Object.assign(this, init); } },
    ...extra,
  };
  win.KeyboardEvent = win.KeyboardEvent ?? win.Event;
  const GM = {mcp: {
    saveFile: saveFile ?? (async ({name, directory, data, mimeType}) => {
      const bytes = new Uint8Array(await data.arrayBuffer());
      saved.push({name, directory, mimeType, bytes});
      return {status: 'completed', fileId: `file_${saved.length}`, path: `/abs/Downloads/automation-script/${directory}/${name}`, size: bytes.length};
    }),
    report: report ?? (value => { reports.push(value); return Promise.resolve(); }),
  }};
  setHost({window: win, GM}, {provider, script_revision: 'mail-userscripts.8'});
  return {window: win, GM, saved, reports};
}

export function baseInput(provider, operation, fields = {}) {
  return {schema_version: 1, operation, invocation_id: 'inv_1', provider, account: 'default', owner_scope: OWNER_SCOPE, operation_id: 'op_1', ...fields};
}
