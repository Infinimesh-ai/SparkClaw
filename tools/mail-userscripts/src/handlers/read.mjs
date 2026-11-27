// Receive-side handlers (contract §4): probe, discover, collect_page, capture,
// read, enumerate_thread, mark_read, observe. Page orchestration is App-CLI's
// (read.mjs, lib/read-capture.mjs per-target loop, handlers.mjs); durable
// journals, manifests and receipts stay in Gateway.
import {MailError, fail, host, constants, exactKeys, takeGatewayFields, prepareRound, saveOriginal, ORIGINAL_LIMIT_BYTES, INVOCATION_ID} from './common.mjs';
import {validateCaptureInput, validateMailTarget, validatePinned, validAddress, messageIdentity, selectionIdentity, RECEIVED_AT} from './validate.mjs';
import {collectUnread, discoverEmail, enumerateThread, discoverPage, collectPageTarget, markRead, confirmRead} from './mailbox.mjs';
import {probeLogin} from './probe.mjs';
import {activateObserver} from './observe.mjs';

const CODE = /^[a-z0-9_]{1,64}$/u;

// App-CLI handlers.mjs kept any coded error's code; Reader helper modules
// throw plain coded errors, so keep those codes too.
const coded = handle => async (params, context) => {
  try { return await handle(params, context); } catch (error) {
    if (!(error instanceof MailError) && typeof error?.code === 'string' && CODE.test(error.code)) throw new MailError(error.code);
    throw error;
  }
};

// App-CLI parks the receive page after a round (`parkMailRound`): a local
// reset that releases original blobs and records. Best effort here.
function park(account) {
  if (!account) return;
  try { host().window.SparkClawMailReader?.resetRound?.({account_address: account}); } catch { /* Next round resets again. */ }
}

async function inRound(account, operation) {
  if (account) await prepareRound(account);
  try { return await operation(); } finally { park(account); }
}

// Contract message fields; metadata only.
export function messageFields(message, readState) {
  const native = message.provider_native_id ?? message.native_message_id;
  return {
    account_address: message.account_address.toLowerCase(),
    provider_message_id: message.provider_message_id,
    provider_selection_id: message.provider_selection_id,
    ...(typeof message.provider_thread_id === 'string' && message.provider_thread_id ? {provider_thread_id: message.provider_thread_id} : {}),
    ...(typeof native === 'string' && native ? {provider_native_id: native} : {}),
    folder: message.folder ?? 'inbox',
    ...(typeof message.received_at === 'string' && RECEIVED_AT.test(message.received_at) && Number.isFinite(Date.parse(message.received_at)) ? {received_at: message.received_at} : {}),
    read_state: ['read', 'unread', 'unknown'].includes(readState) ? readState : 'unknown',
    ...(typeof message.rfc_message_id === 'string' && message.rfc_message_id ? {rfc_message_id: message.rfc_message_id} : {}),
  };
}

async function saveMessageOriginal(message, directory) {
  const prepared = message.original;
  if (!prepared?.selector) fail('email_network_original_unqualified');
  if (prepared.bytes > ORIGINAL_LIMIT_BYTES) fail('source_too_large');
  return saveOriginal(prepared, message, directory);
}

async function probe(params) {
  const {input} = takeGatewayFields(params, ['operation_id']);
  if (!exactKeys(input, ['schema_version', 'operation', 'invocation_id', 'provider', 'account']) || input.schema_version !== 1 ||
      input.operation !== 'probe' || input.account !== 'default' || typeof input.invocation_id !== 'string' || !INVOCATION_ID.test(input.invocation_id)) fail('invalid_request');
  return probeLogin(constants().provider);
}

async function discover(params) {
  const provider = constants().provider;
  const {input} = takeGatewayFields(params, ['operation_id']);
  await validateCaptureInput(input, provider);
  if (input.operation !== 'discover') fail('invalid_request');
  return inRound(input.discovery?.account_address, () => discoverEmail(provider, input));
}

async function enumerate(params) {
  const provider = constants().provider;
  const {input} = takeGatewayFields(params, ['operation_id']);
  await validateCaptureInput(input, provider);
  if (input.operation !== 'enumerate_thread') fail('invalid_request');
  return inRound(input.thread.account_address, () => enumerateThread(provider, input));
}

// capture / read (contract §4.3). `pinned` replaces App-CLI's journal pin.
function captureHandler(operation) {
  return async params => {
    const provider = constants().provider;
    const {input, gateway} = takeGatewayFields(params, ['operation_id', 'save_directory', 'pinned']);
    await validateCaptureInput(input, provider);
    if (input.operation !== operation) fail('invalid_request');
    if (gateway.pinned !== undefined) await validatePinned(gateway.pinned);
    // App-CLI pinned a capture to its target before selecting; a journal pin
    // that names another locator is never rebound by the page.
    let pin = gateway.pinned ?? null;
    if (input.target) {
      const target = {account_address: input.target.account_address, provider_message_id: input.target.provider_message_id,
        provider_selection_id: input.target.provider_selection_id ?? input.target.provider_message_id, ...(input.target.folder ? {folder: input.target.folder} : {})};
      if (pin && (pin.account_address.toLowerCase() !== target.account_address.toLowerCase() || pin.provider_message_id !== target.provider_message_id ||
          pin.provider_selection_id !== target.provider_selection_id || (pin.folder ?? 'inbox') !== (target.folder ?? 'inbox'))) fail('email_capture_invalid');
      pin = target;
    }
    const account = input.sent_match ? input.account_address : pin?.account_address;
    return inRound(account, async () => {
      let selected = null;
      const onSelected = async message => {
        const selection = selectionIdentity(message);
        const identity = message.provider_message_id === undefined ? null : messageIdentity(message);
        if (pin && (selection.account_address !== pin.account_address.toLowerCase() || selection.provider_selection_id !== pin.provider_selection_id ||
            identity && identity.provider_message_id !== pin.provider_message_id)) fail('email_capture_invalid');
        selected = identity;
      };
      const message = await collectUnread(provider, {account_address: account,
        ...(input.sent_match ? {sent_match: input.sent_match} : {}), folder: pin?.folder,
        pinned_message_id: pin?.provider_message_id, pinned_selection_id: pin?.provider_selection_id,
        pinned_received_at: input.target?.received_at, capture_required: true, onSelected});
      if (message.status === 'empty') {
        if (pin || selected || input.target || input.sent_match) fail('email_capture_invalid');
        return {schema_version: 1, status: 'empty', provider};
      }
      const expected = pin ? {account_address: pin.account_address.toLowerCase(), provider_message_id: pin.provider_message_id} : selected;
      const identity = messageIdentity(message);
      if (!expected || identity.account_address !== expected.account_address || identity.provider_message_id !== expected.provider_message_id) fail('email_capture_invalid');
      const fields = messageFields(message, message.read_state);
      const original = await saveMessageOriginal(message, `${gateway.save_directory}/0`);
      return {schema_version: 1, status: 'collected', provider, message: fields, original};
    });
  };
}

// App-CLI lib/read-capture.mjs `pageFailure`.
export function pageFailure(target, code) {
  const local = /^(?:EACCES|EDQUOT|ENOSPC|EROFS|email_capture_unavailable|email_source_recovery_pending|email_source_conflict|email_local_io)$/u.test(code);
  const mailSpecific = /^(?:email_pinned_message_unavailable|email_message_identity_(?:invalid|mismatch|ambiguous)|email_capture_invalid)$/u.test(code);
  return {target, error_code: code, failure_scope: local ? 'local_operational' : mailSpecific ? 'mail_specific' : 'provider_operational', qualified: mailSpecific};
}

const failureCode = cause => typeof cause?.code === 'string' && /^E[A-Z]+$/u.test(cause.code) ? 'email_local_io'
  : typeof cause?.code === 'string' && CODE.test(cause.code) ? cause.code : 'provider_script_failed';

// collect_page (contract §4.4): App-CLI `captureTimelinePageMeasured` minus
// its filesystem work. A per-target failure never aborts the page.
async function collectPage(params) {
  const provider = constants().provider;
  const {input, gateway} = takeGatewayFields(params, ['operation_id', 'save_directory']);
  await validateCaptureInput(input, provider);
  if (input.operation !== 'collect_page') fail('invalid_request');
  return inRound(input.discovery.account_address, async () => {
    const {discovery, listed} = await discoverPage(provider, input.discovery);
    if (discovery.account_address !== input.discovery.account_address.toLowerCase()) fail('email_account_identity_mismatch');
    const skipped = new Set(input.discovery.skip_provider_message_ids ?? []);
    const targets = discovery.candidates.filter(target => !skipped.has(target.provider_message_id));
    for (const target of input.discovery.retry_targets ?? []) {
      const index = targets.findIndex(row => row.provider_message_id === target.provider_message_id);
      if (index < 0) targets.push(target); else if (target.recovery_capture) targets[index] = target;
    }
    if (targets.length > 100) fail('email_capture_limit');
    const captures = [], failures = [];
    for (const [index, target] of targets.entries()) {
      await validateMailTarget(target);
      const identity = messageIdentity(target);
      try {
        let selected = false;
        const message = await collectPageTarget(provider, {account_address: target.account_address, folder: target.folder,
          retained_target: (input.discovery.retry_targets ?? []).find(row => row.provider_message_id === target.provider_message_id),
          pinned_message_id: target.provider_message_id, pinned_selection_id: target.provider_selection_id, capture_required: true,
          onSelected: async value => {
            const chosen = messageIdentity(value);
            if (chosen.account_address !== identity.account_address || chosen.provider_message_id !== identity.provider_message_id) fail('email_capture_invalid');
            selected = true;
          }}, listed);
        const chosen = messageIdentity(message);
        if (!selected || chosen.account_address !== identity.account_address || chosen.provider_message_id !== identity.provider_message_id) fail('email_capture_invalid');
        const fields = messageFields(message, message.read_state);
        const original = await saveMessageOriginal(message, `${gateway.save_directory}/${index}`);
        captures.push({target, message: fields, original});
      } catch (cause) {
        failures.push(pageFailure(target, failureCode(cause)));
      }
    }
    return {schema_version: 1, provider, account_address: discovery.account_address, discovery, captures, failures};
  });
}

// mark_read (contract §4.5). App-CLI ran it on its own task page without a
// round reset; the remote write's outcome is read or unknown.
async function markReadHandler(params) {
  const provider = constants().provider;
  const {input, gateway} = takeGatewayFields(params, ['operation_id', 'confirm_only']);
  if (gateway.confirm_only !== undefined && typeof gateway.confirm_only !== 'boolean') fail('invalid_request');
  await validateCaptureInput(input, provider);
  if (input.operation !== 'mark_read') fail('invalid_request');
  const identity = messageIdentity(input.target);
  const message = await collectUnread(provider, {account_address: input.target.account_address,
    pinned_message_id: input.target.provider_message_id, pinned_selection_id: input.target.provider_selection_id,
    pinned_received_at: input.target.received_at, folder: input.target.folder, capture_required: false,
    onSelected: async selected => {
      const chosen = messageIdentity(selected);
      if (chosen.account_address !== identity.account_address || chosen.provider_message_id !== identity.provider_message_id) fail('email_capture_invalid');
    }});
  let readState;
  try { readState = gateway.confirm_only === true ? await confirmRead(provider, message) : await markRead(provider, message); } catch { readState = 'unknown'; }
  return {schema_version: 1, provider, target: input.target, read_state: readState === 'read' ? 'read' : 'unknown', observed_at: new Date().toISOString()};
}

async function observe(params) {
  const provider = constants().provider;
  const {input, gateway} = takeGatewayFields(params, ['operation_id', 'observer_id']);
  if (!exactKeys(input, ['schema_version', 'operation', 'invocation_id', 'provider', 'account', 'account_address']) || input.schema_version !== 1 ||
      input.operation !== 'observe' || input.account !== 'default' || typeof input.invocation_id !== 'string' || !INVOCATION_ID.test(input.invocation_id) ||
      !validAddress(input.account_address) || typeof gateway.observer_id !== 'string' || !INVOCATION_ID.test(gateway.observer_id)) fail('invalid_request');
  await prepareRound(input.account_address);
  const {document, sequence} = activateObserver(input.account_address, gateway.observer_id);
  return {schema_version: 1, status: 'watching', provider, document, sequence};
}

export function readHandlers() {
  return {probe: coded(probe), discover: coded(discover), collect_page: coded(collectPage), capture: coded(captureHandler('capture')),
    read: coded(captureHandler('read')), enumerate_thread: coded(enumerate), mark_read: coded(markReadHandler), observe: coded(observe)};
}
