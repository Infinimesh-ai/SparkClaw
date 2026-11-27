// Shared handler runtime: envelope, errors, Reader access and originals.
// Contract: docs/mail-userscripts-contract.md. Runs in the handler userscript
// (sandboxed, GM.mcp) and under node --test with an injected host.

const CODE = /^[a-z0-9_]{1,64}$/u;
export const INVOCATION_ID = /^[A-Za-z0-9._:-]{1,128}$/u;
export const SAVE_DIRECTORY = /^mail\/[a-f0-9]{32,64}$/u;
export const ORIGINAL_LIMIT_BYTES = 16 << 20;
export const READER_VERSION = '0.2.0';

let hostOverride = null;
let constantsOverride = null;

// Tests inject {window, GM, GM_getValue, GM_setValue, GM_xmlhttpRequest} and
// {provider, script_revision}; the generated script uses its own globals.
export function setHost(host, constants) {
  hostOverride = host;
  constantsOverride = constants ?? null;
}

export function constants() {
  if (constantsOverride) return constantsOverride;
  // eslint-disable-next-line no-undef
  return typeof __constants === 'undefined' ? {} : __constants;
}

export function host() {
  if (hostOverride) return hostOverride;
  /* eslint-disable no-undef */
  return {
    window: typeof unsafeWindow === 'undefined' ? globalThis : unsafeWindow,
    GM: typeof GM === 'undefined' ? undefined : GM,
    GM_getValue: typeof GM_getValue === 'undefined' ? undefined : GM_getValue,
    GM_setValue: typeof GM_setValue === 'undefined' ? undefined : GM_setValue,
    GM_xmlhttpRequest: typeof GM_xmlhttpRequest === 'undefined' ? undefined : GM_xmlhttpRequest,
  };
  /* eslint-enable no-undef */
}

export class MailError extends Error {
  constructor(code, details) {
    super(code);
    this.code = CODE.test(code) ? code : 'email_network_read_failed';
    if (details) this.details = details;
  }
}

export const fail = code => { throw new MailError(code); };

export function exactKeys(value, required, optional = []) {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value) &&
    required.every(key => Object.hasOwn(value, key)) &&
    Object.keys(value).every(key => required.includes(key) || optional.includes(key));
}

export const delay = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

export function errorResult(code) {
  return {schema_version: 1, status: 'error', provider: constants().provider, code: CODE.test(code) ? code : 'email_network_read_failed'};
}

export function envelope(operation, result) {
  const {provider, script_revision} = constants();
  return {envelope: 1, script_revision, provider, operation, result};
}

// Splits Gateway-only fields from the App-CLI-shaped input. `allowed` names
// the extra top-level fields this operation accepts.
export function takeGatewayFields(params, allowed) {
  if (!params || typeof params !== 'object' || Array.isArray(params)) fail('invalid_request');
  const input = {...params};
  const gateway = {};
  for (const key of ['operation_id', 'save_directory', 'pinned', 'confirm_only', 'observer_id']) {
    if (!Object.hasOwn(input, key)) continue;
    if (!allowed.includes(key)) fail('invalid_request');
    gateway[key] = input[key];
    delete input[key];
  }
  if (typeof gateway.operation_id !== 'string' || !INVOCATION_ID.test(gateway.operation_id)) fail('invalid_request');
  if (allowed.includes('save_directory') && (typeof gateway.save_directory !== 'string' || !SAVE_DIRECTORY.test(gateway.save_directory))) fail('invalid_request');
  if (input.provider !== constants().provider) fail('invalid_request');
  return {input, gateway};
}

// Waits for the provider Reader installed by the companion grantless script.
export async function reader({timeoutMs = 5000} = {}) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const value = host().window.SparkClawMailReader;
    if (value?.provider === constants().provider && value.version === READER_VERSION) return value;
    if (value && (value.provider !== constants().provider || value.version !== READER_VERSION)) fail('email_network_capability_unavailable');
    if (Date.now() >= deadline) fail('email_network_capability_unavailable');
    await delay(100);
  }
}

const READER_CODES = new Set([
  'invalid_request', 'email_account_identity_mismatch', 'email_account_identity_unavailable',
  'email_capture_limit', 'email_incremental_unqualified', 'email_login_required',
  'email_message_identity_invalid', 'email_network_capability_unavailable',
  'email_network_list_unqualified', 'email_network_mark_read_unqualified',
  'email_network_original_unqualified', 'email_network_read_failed', 'email_network_target_unobserved',
  'email_network_template_stale', 'email_network_template_unlearned',
]);

// App-CLI network-reader.mjs `readerFailure`: only fixed Reader codes cross.
export const readerErrorCode = error => READER_CODES.has(error?.code) ? error.code : 'email_network_read_failed';

// App-CLI network-reader.mjs `callReader`, in the page: hydration waits are
// local, never another provider request.
export async function callReader(method, request, {required = true} = {}) {
  const deadline = Date.now() + 5000;
  const initializeRange = method === 'listPage' && request?.provider_mode === 'time_range';
  for (;;) {
    const value = host().window.SparkClawMailReader;
    if (!value && (method === 'snapshot' || initializeRange) && Date.now() < deadline) { await delay(100); continue; }
    if (value?.provider !== constants().provider || value.version !== READER_VERSION || typeof value[method] !== 'function') {
      if (required) fail('email_network_capability_unavailable');
      return null;
    }
    try {
      if (initializeRange) {
        try { value.snapshot(request); } catch (error) {
          if (error?.code === 'email_account_identity_unavailable' && Date.now() < deadline) { await delay(100); continue; }
          throw error;
        }
      }
      return await value[method](request ?? {});
    } catch (error) {
      if (method === 'snapshot' && error?.code === 'email_account_identity_unavailable' && Date.now() < deadline) { await delay(100); continue; }
      throw new MailError(READER_CODES.has(error?.code) ? error.code : 'email_network_read_failed');
    }
  }
}

// App-CLI runtime/mail-page.mjs `prepareMailRound`: local-only reset of the
// Reader's round state for this account, before any provider query.
export async function prepareRound(account) {
  const deadline = Date.now() + 5000;
  for (;;) {
    const value = host().window.SparkClawMailReader;
    if (!value && Date.now() < deadline) { await delay(100); continue; }
    if (value?.provider !== constants().provider || value.version !== READER_VERSION || typeof value.resetRound !== 'function') fail('email_network_capability_unavailable');
    try {
      const result = value.resetRound({account_address: account});
      if (result?.provider !== constants().provider || result?.account_address !== String(account).toLowerCase()) fail('email_account_identity_mismatch');
      return result;
    } catch (error) {
      if (error?.code === 'email_account_identity_unavailable' && Date.now() < deadline) { await delay(100); continue; }
      if (error instanceof MailError) throw error;
      throw new MailError(error?.code || 'email_network_read_failed');
    }
  }
}

export function hex(bytes) {
  return Array.from(new Uint8Array(bytes), value => value.toString(16).padStart(2, '0')).join('');
}

export async function sha256Hex(data) {
  const bytes = typeof data === 'string' ? new TextEncoder().encode(data) : data;
  return hex(await crypto.subtle.digest('SHA-256', bytes));
}

export function base64ToBytes(value) {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index);
  return bytes;
}

export function base64urlEncodeText(text) {
  const bytes = new TextEncoder().encode(text);
  let binary = '';
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/gu, '-').replace(/\//gu, '_').replace(/=+$/u, '');
}

export function base64urlDecodeText(value) {
  if (!/^[A-Za-z0-9_-]*$/u.test(value)) throw new MailError('email_cursor_invalid');
  const padded = value.replace(/-/gu, '+').replace(/_/gu, '/') + '='.repeat((4 - value.length % 4) % 4);
  return new TextDecoder('utf-8', {fatal: true}).decode(base64ToBytes(padded));
}

// Bounded header probe, as App-CLI read-capture.mjs `probeHeaders`.
export function messageIDHeader(bytes) {
  const text = new TextDecoder('latin1').decode(bytes.subarray(0, Math.min(bytes.length, 65536)));
  const end = text.search(/\r?\n\r?\n/u);
  if (end < 0) fail('email_capture_invalid');
  let found = null, name = '';
  for (const line of text.slice(0, end).split(/\r?\n/u)) {
    if (/^[ \t]/u.test(line) && name) { if (name === 'message-id' && found !== null) found += ' ' + line.trim(); continue; }
    const separator = line.indexOf(':');
    if (separator <= 0) fail('email_capture_invalid');
    name = line.slice(0, separator).trim().toLowerCase();
    if (name === 'message-id' && found === null) found = line.slice(separator + 1).trim();
  }
  return found?.trim() || null;
}

// Takes the bytes the Reader prepared and saves them through the extension.
// Returns the `original` object of the contract (§6).
export async function saveOriginal(prepared, message, directory) {
  let bytes;
  if (Object.hasOwn(prepared, 'inline_base64')) {
    bytes = base64ToBytes(prepared.inline_base64);
  } else {
    const anchor = host().window.document?.querySelector(prepared.selector);
    if (!anchor?.href?.startsWith('blob:')) fail('email_network_original_unqualified');
    const response = await fetch(anchor.href);
    bytes = new Uint8Array(await response.arrayBuffer());
  }
  if (bytes.length !== prepared.bytes || bytes.length < 1) fail('email_network_original_unqualified');
  if (bytes.length > ORIGINAL_LIMIT_BYTES) fail('source_too_large');
  if (message?.rfc_message_id && message.rfc_message_id !== messageIDHeader(bytes)) fail('email_capture_invalid');
  const sha256 = 'sha256:' + await sha256Hex(bytes);
  const saveFile = host().GM?.mcp?.saveFile;
  if (typeof saveFile !== 'function') fail('email_local_io');
  let saved;
  try {
    saved = await saveFile({name: 'message.eml', directory, data: new Blob([bytes], {type: 'message/rfc822'}), mimeType: 'message/rfc822'});
  } catch {
    fail('email_local_io');
  }
  if (!saved || saved.status !== 'completed' || saved.size !== bytes.length || typeof saved.path !== 'string' || typeof saved.fileId !== 'string') fail('email_local_io');
  return {fileId: saved.fileId, path: saved.path, size: saved.size, sha256, mimeType: 'message/rfc822'};
}

// Registers operation handlers. Each handler receives the raw params and the
// call-bound report function, and returns the operation result; known
// failures become the error result, anything else propagates as `failed`.
export function register(handlers, {rethrow = () => false} = {}) {
  const definitions = {};
  for (const [operation, handle] of Object.entries(handlers)) {
    definitions[operation] = {
      description: `SparkClaw mail ${operation} (${constants().provider}); see docs/mail-userscripts-contract.md`,
      async handle({params, report} = {}) {
        try {
          return envelope(operation, await handle(params, {report}));
        } catch (error) {
          if (error instanceof MailError && !rethrow(operation, error)) return envelope(operation, errorResult(error.code));
          throw error;
        }
      },
    };
  }
  const mcp = host().GM?.mcp;
  if (typeof mcp?.register !== 'function') return Promise.resolve(definitions);
  return mcp.register(definitions).then(() => definitions);
}
