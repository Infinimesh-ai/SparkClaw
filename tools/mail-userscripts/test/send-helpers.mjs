// Shared fakes for the send handler tests (not a test file itself).
import crypto from 'node:crypto';
import {register, setHost} from '../src/handlers/common.mjs';
import {sendHandlers} from '../src/handlers/send/index.mjs';

export const OPERATION = 'op-0123456789abcdef';
export const ACCOUNT = 'Owner@QQ.com';

export function gmStore(initial = {}) {
  const values = new Map(Object.entries(initial));
  return {
    values,
    GM_getValue: (name, fallback) => values.has(name) ? structuredClone(values.get(name)) : fallback,
    GM_setValue: (name, value) => { values.set(name, structuredClone(value)); },
  };
}

// A Reader whose every method records its calls; `impl` overrides methods.
export function fakeReader(provider, impl = {}) {
  const calls = [];
  const reader = {provider, version: '0.2.0'};
  const methods = ['checkAccount', 'nativeSendPreflight', 'nativeSendDispatch', 'nativeSendLookup', 'prepareRetainedOriginal', 'resetRound'];
  for (const method of methods) {
    reader[method] = (...args) => {
      calls.push([method, structuredClone(args[0])]);
      if (impl[method]) return impl[method](...args);
      throw Object.assign(new Error('unexpected'), {code: 'unexpected_call'});
    };
  }
  return {reader, calls};
}

export function install({provider = 'qq_mail', reader, store = gmStore(), xhr, window = {}} = {}) {
  const host = {window: {...window, ...(reader ? {SparkClawMailReader: reader} : {})}, ...store,
    ...(xhr ? {GM_xmlhttpRequest: xhr} : {})};
  setHost(host, {provider, script_revision: 'mail-userscripts.7'});
  return host;
}

export function input(overrides = {}, message = {}) {
  return {schema_version: 1, operation: 'send', invocation_id: 'inv-1', provider: 'qq_mail', account: 'default',
    account_address: ACCOUNT, operation_id: OPERATION,
    message: {to: ['Friend@Example.COM'], subject: 'Hello', body: {format: 'text', content: 'Line one\nLine two'}, ...message},
    ...overrides};
}

export const appCliDigest = (to, cc = []) => `sha256:${crypto.createHash('sha256').update(JSON.stringify({to, cc})).digest('hex')}`;

// Runs the handler through the registered envelope, as GM.mcp would.
export async function call(params) {
  const definitions = await register(sendHandlers());
  return (await definitions.send.handle({params, report: () => {}})).result;
}

export function attachmentURL(index, operation = OPERATION) {
  return `http://127.0.0.1:41234/mail-attachments/${operation}/${index}?token=${'ab'.repeat(16)}`;
}

export function sha256(bytes) {
  return 'sha256:' + crypto.createHash('sha256').update(bytes).digest('hex');
}

// GM_xmlhttpRequest serving `files` by URL.
export function attachmentServer(files) {
  const requests = [];
  const xhr = details => {
    requests.push(details.url);
    const bytes = files[details.url];
    queueMicrotask(() => {
      if (!bytes) return details.onerror?.({});
      const buffer = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
      details.onload({status: 200, finalUrl: details.url, response: buffer});
    });
  };
  return {xhr, requests};
}
