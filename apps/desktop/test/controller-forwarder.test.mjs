import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { BrowserControllerForwarder } from "../src/browser/controller-forwarder.mjs";
import { controllerDigest, iscpHostID, iscpAuthorizationDigest, CONTROLLER_OPERATIONS } from "../src/browser/controller-wire.mjs";

const scope = { owner_id: "owner", client_id: "client", installation_id: "installation" };
const manifest = () => ({ session_id: "session-a", authorization_revision: 7, expires_at: new Date(Date.now() + 60000).toISOString(),
  operations: CONTROLLER_OPERATIONS, limits: { body_bytes: 63488, response_bytes: 65536, concurrent: 4 } });
function binding(conversation = "A", session = manifest()) {
  return { ...scope, local_conversation_id: conversation, local_task_id: "task-" + conversation, host_id: iscpHostID(scope, session.session_id),
    runtime_generation: "iscp_" + session.session_id, connection_epoch: session.session_id, lease_id: "lease-" + conversation, page_id: "page-" + conversation,
    page_generation: 1, authorization_digest: iscpAuthorizationDigest(session.session_id, session.authorization_revision), lease_expires_at: "0001-01-01T00:00:00Z" };
}
function envelope(action, body) { return { type: "task.invoke", profile: "sparkclaw.workbench.transport.v2", id: crypto.randomUUID(), operation: `browser.controller.${action}`, installation_id: scope.installation_id, body }; }
function command(action, b, additional, { id = crypto.randomUUID(), timeout = 25000 } = {}) {
  const body = { schema_version: 1, command_id: id, digest: "", binding: b, timeout_ms: timeout, ...additional };
  body.digest = controllerDigest(`browser.controller.${action}`, body); return envelope(action, body);
}
// An execute callback returns { [CONTROLLER_RESPONSE]: { status, payload } } to
// answer with a raw Controller response, such as an error.
const CONTROLLER_RESPONSE = Symbol("controller-response");
async function fixture(t, { execute, acquire } = {}) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "sx-forwarder-"));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const calls = [], lifecycle = [];
  const runtime = {
    state: "stopped", incarnation: "", controllerGeneration: 0,
    async prepare() {}, snapshot() { return { available: true, protocol: "browser.controller.v1", process_state: this.state, supervisor_incarnation: this.incarnation, limits: {} }; },
    async start() { if (!this.incarnation) { this.incarnation = crypto.randomBytes(16).toString("hex"); this.controllerGeneration++; } this.state = "ready"; return this; },
    async stop(reason) { lifecycle.push(reason); this.state = "stopped"; this.incarnation = ""; this.onStopped?.(reason, true); },
    adapter: { prepareControllerTask() { return { taskID: "local-fixed-task", token: "private-token" }; }, beginControllerRelease() {}, revokeControllerTask() {} },
    async request(action, body, options) {
      calls.push({ action, body: { ...body } });
      if (action === "acquire") {
        if (acquire) await acquire(body, options);
        return { status: 201, payload: { schema_version: 1, state: "acquired", profile_id: "client_embedded", lane: "mcp", session_id: "session_" + crypto.randomBytes(16).toString("hex"),
          credential_generation: 7, controller_generation: this.controllerGeneration, session_generation: 1, page_generation: 1, expires_at: new Date(Date.now() + body.session_ttl_ms).toISOString() } };
      }
      if (action === "release") return { status: 200, payload: { schema_version: 1, state: "released", profile_id: "client_embedded", controller_generation: body.controller_generation, session_generation: body.session_generation } };
      const result = execute ? await execute(body, options) : { text: "fixture" };
      if (result?.[CONTROLLER_RESPONSE]) return result[CONTROLLER_RESPONSE];
      return { status: 200, payload: { schema_version: 1, state: "completed", profile_id: "client_embedded", lane: "mcp", session_id: body.session_id,
        credential_generation: 7, controller_generation: body.controller_generation, session_generation: body.session_generation,
        page_generation: body.page_generation + (["page.navigate", "page.fill", "page.click", "tabs.close"].includes(body.operation) ? 1 : 0), operation: body.operation, result } };
    },
  };
  const auth = { descriptor: { transport: "link" }, status: { state: "connected", capabilities: { browser: true } },
    connection: { ownerID: "owner", clientID: "client" }, transport: { capabilities: manifest() },
    async invokeDomain(operation) { if (operation === "browser.receipt") return { fences: [] }; return { reconciled: true }; } };
  const forwarder = new BrowserControllerForwarder({ auth, runtime, registry: { closeHostPages() {}, beginTaskEnd() { return []; }, async completeTaskEnd() {} }, userDataDir: root });
  t.after(() => forwarder.stop());
  await forwarder.start(scope);
  const send = request => forwarder.handleReverse(request, auth.transport.capabilities);
  const acquireTask = async (b = binding(), options = {}) => {
    const request = command("acquire", b, { wait_timeout_ms: 0, session_ttl_ms: 600000 }, options);
    const response = await send(request); assert.equal(response.body?.outcome, "completed", JSON.stringify(response)); return response.body.payload;
  };
  return { forwarder, runtime, auth, calls, lifecycle, send, acquireTask };
}

test("status bootstraps without browser-ready UI or process startup, while mixed peers fail closed", async t => {
  const f = await fixture(t); f.auth.status.capabilities.browser = false;
  const status = await f.send(envelope("status", { schema_version: 1 }));
  assert.equal(status.body.process_state, "stopped"); assert.equal(f.calls.length, 0);
  assert.equal((await f.send(command("acquire", binding(), { wait_timeout_ms: 0, session_ttl_ms: 600000 }))).status, 503);
  f.auth.transport.capabilities.operations = CONTROLLER_OPERATIONS.slice(1);
  assert.equal((await f.send(envelope("status", { schema_version: 1 }))).status, 503);
});

test("observation keeps authenticated arguments intact while narrowing the local deadline", async t => {
  const f = await fixture(t), b = binding(), lease = await f.acquireTask(b);
  const arguments_ = { timeout_ms: 1500, quiet_period_ms: 100, poll_interval_ms: 25, signals: ["url", "ready_state", "rendered_content", "frames"] };
  const request = command("execute", b, { lease, operation: "page.observe", arguments: arguments_ }, { timeout: 1000 });
  const originalDigest = request.body.digest;
  const response = await f.send(request);
  assert.equal(response.body.outcome, "completed");
  const local = f.calls.at(-1).body.arguments;
  assert.ok(local.timeout_ms > 0 && local.timeout_ms < 1000);
  assert.deepEqual(local.signals, arguments_.signals);
  assert.equal(request.body.arguments.timeout_ms, 1500);
  assert.equal(request.body.digest, originalDigest);
});

test("verified snapshot persistence receives the frozen authenticated task before replying", async t => {
  const page = { url: "https://example.test/", title: "Result", document_version: "a".repeat(64) };
  const f = await fixture(t, { execute: async () => ({ page }) });
  const writes = []; f.forwarder.onVerifiedPage = (scope, snapshot) => writes.push({ scope, snapshot });
  const b = binding(), lease = await f.acquireTask(b);
  const response = await f.send(command("execute", b, { lease, operation: "page.snapshot", arguments: { document_version: page.document_version } }));
  assert.equal(response.body.outcome, "completed");
  assert.deepEqual(writes, [{ scope: b, snapshot: page }]);
  f.forwarder.onVerifiedPage = () => { throw new Error("disk unavailable"); };
  const failed = await f.send(command("execute", b, { lease, operation: "page.snapshot", arguments: { document_version: page.document_version } }));
  assert.notEqual(failed.body.outcome, "completed");
});

test("concurrent duplicate mutations share one durable slot, preserve typed fields and never replay after cache loss", async t => {
  const f = await fixture(t); const b = binding(); let lease = await f.acquireTask(b);
  const begin = f.forwarder.journal.begin.bind(f.forwarder.journal);
  f.forwarder.journal.begin = async command => { await new Promise(resolve => setTimeout(resolve, 15)); return begin(command); };
  const request = command("execute", b, { lease, operation: "page.fill", arguments: { ref: "f1e2", text: "private value", submit: true } });
  const replies = await Promise.all([f.send(request), f.send({ ...request, id: crypto.randomUUID() })]);
  assert.deepEqual(replies[0], replies[1]); assert.equal(replies[0].body.outcome, "completed");
  assert.equal(f.calls.filter(row => row.action === "execute").length, 1);
  assert.deepEqual(f.calls.at(-1).body.arguments, request.body.arguments);
  const row = f.forwarder.journal.rows.get(request.body.command_id);
  assert.equal(row.state, "completed"); assert.ok(!JSON.stringify(row).includes("private value"));
  const changed = structuredClone(request); changed.body.arguments.text = "changed"; changed.body.digest = controllerDigest(changed.operation, changed.body);
  assert.equal((await f.send(changed)).body.error_code, "command_fenced");
  f.forwarder.flights.clear();
  const duplicate = await f.send(request);
  assert.equal(duplicate.body.outcome, "completed"); assert.equal(duplicate.body.error_code, "browser_result_unavailable");
  assert.equal(f.calls.filter(row => row.action === "execute").length, 1);
});

test("a dispatched timeout terminates execution and fences new mutations without ending ISCP", async t => {
  const f = await fixture(t, { execute: (_body, { signal }) => new Promise((_, reject) => signal.addEventListener("abort", () => reject(new Error("aborted")), { once: true })) });
  const b = binding(), lease = await f.acquireTask(b);
  const request = command("execute", b, { lease, operation: "page.click", arguments: { ref: "e2" } }, { timeout: 30 });
  const reply = await f.send(request);
  assert.equal(reply.body.outcome, "unknown"); assert.equal(f.forwarder.journal.rows.get(request.body.command_id).state, "unknown");
  assert.ok(f.lifecycle.includes("controller_call_failed")); assert.equal(f.auth.status.state, "connected");
  assert.equal((await f.send(command("acquire", b, { wait_timeout_ms: 0, session_ttl_ms: 600000 }))).body.outcome, "not_dispatched");
  await f.forwarder.reconcile(request.body.command_id, request.body.digest, "observed_not_applied");
  await f.acquireTask(b);
});

test("large responses use immutable scoped chunks and release remains available when result reservations are full", async t => {
  const f = await fixture(t, { execute: async () => ({ screenshot: "x".repeat(100000) }) });
  const b = binding(), lease = await f.acquireTask(b);
  const request = command("execute", b, { lease, operation: "page.screenshot", arguments: { type: "png", full_page: true } });
  const reply = await f.send(request); const descriptor = reply.body.result;
  assert.equal(reply.body.outcome, "completed"); assert.ok(descriptor.total_bytes > 100000);
  const bytes = [];
  for (let offset = 0; offset < descriptor.total_bytes; offset += 32768) {
    const chunk = envelope("chunk", { schema_version: 1, binding: b, command_id: request.body.command_id,
      result_id: descriptor.result_id, offset, length: Math.min(32768, descriptor.total_bytes - offset) });
    const response = await f.send(chunk); assert.equal(response.status, 200);
    assert.deepEqual(await f.send(chunk), response);
    bytes.push(Buffer.from(response.body.data_base64, "base64"));
  }
  assert.equal(crypto.createHash("sha256").update(Buffer.concat(bytes)).digest("hex"), descriptor.sha256);
  f.forwarder.results.maximum = 0;
  assert.equal((await f.send(command("execute", b, { lease, operation: "page.click", arguments: { ref: "e2" } }))).body.error_code, "browser_result_capacity");
  assert.equal((await f.send(command("release", b, { lease }))).body.outcome, "completed");
});

test("queued acquires expire before journal or local dispatch and cannot inherit a released task", async t => {
  const f = await fixture(t); const b = binding(), lease = await f.acquireTask(b);
  const queued = command("acquire", binding("B"), { wait_timeout_ms: 1000, session_ttl_ms: 600000 }, { timeout: 20 });
  const reply = await f.send(queued);
  assert.equal(reply.body.outcome, "not_dispatched"); assert.equal(f.forwarder.journal.rows.has(queued.body.command_id), false);
  await f.send(command("release", b, { lease }));
  assert.equal(f.calls.filter(row => row.action === "acquire").length, 1);
  await f.acquireTask(binding("B"));
});

test("inline retries use the bounded byte cache and never replay when its data is lost", async t => {
  const f = await fixture(t); const b = binding(), lease = await f.acquireTask(b);
  const request = command("execute", b, { lease, operation: "page.fill", arguments: { ref: "e2", text: "fixture" } });
  const reply = await f.send(request);
  const slot = f.forwarder.flights.get(request.body.command_id);
  assert.equal(slot.promise, null); assert.equal(slot.reply.payload, undefined); assert.ok(slot.inline);
  assert.deepEqual(await f.send(request), reply);
  f.forwarder.results.clear();
  const retry = await f.send(request);
  assert.equal(retry.body.outcome, "completed"); assert.equal(retry.body.error_code, "browser_result_unavailable");
  assert.equal(f.calls.filter(row => row.action === "execute").length, 1);
});

test("failed terminal journal persistence keeps a visible unknown fence and releases owned execution", async t => {
  const f = await fixture(t); const b = binding(), lease = await f.acquireTask(b);
  f.forwarder.journal.finish = async () => { throw new Error("fixture disk unavailable"); };
  const request = command("execute", b, { lease, operation: "page.fill", arguments: { ref: "e2", text: "fixture" } });
  const reply = await f.send(request);
  assert.equal(reply.body.outcome, "unknown");
  assert.equal(f.forwarder.snapshot().unknown_writes[0].command_id, request.body.command_id);
  assert.equal(f.runtime.state, "stopped");
  assert.equal((await f.send(command("acquire", b, { wait_timeout_ms: 0, session_ttl_ms: 600000 }))).body.outcome, "not_dispatched");
});

test("presentation evidence comes from the local adapter rather than the request or page payload", async t => {
  const f = await fixture(t, { execute: async () => ({ surface_visible: true }) });
  const b = binding(), lease = await f.acquireTask(b);
  const reply = await f.send(command("execute", b, { lease, operation: "page.info", arguments: {} }));
  assert.equal(reply.body.payload.result.surface_visible, false);
  f.runtime.adapter.controllerSurfaceVisible = () => true;
  assert.equal((await f.send(command("execute", b, { lease, operation: "page.info", arguments: {} }))).body.payload.result.surface_visible, true);
});

for (const reconnect of [true, false]) for (const operation of ["page.read", "page.fill"]) {
  test(`late ${operation} failure cannot stop a replacement Controller after ${reconnect ? "ISCP reconnect" : "runtime retirement"}`, async t => {
    let dispatched, failOld;
    const entered = new Promise(resolve => { dispatched = resolve; });
    const held = new Promise((_, reject) => { failOld = reject; });
    const f = await fixture(t, { execute: async () => { dispatched(); return held; } });
    const oldBinding = binding(), oldLease = await f.acquireTask(oldBinding);
    const request = command("execute", oldBinding, { lease: oldLease, operation,
      arguments: operation === "page.fill" ? { ref: "e2", text: "fixture" } : {} });
    const pending = f.send(request);
    await entered;
    if (reconnect) {
      await f.forwarder.suspend();
      f.auth.transport.capabilities = { ...manifest(), session_id: "session-b" };
    } else await f.runtime.stop("controller_exited");
    const newBinding = binding("B", f.auth.transport.capabilities);
    await f.acquireTask(newBinding);
    const incarnation = f.runtime.incarnation, lease = f.forwarder.lease, stops = f.lifecycle.length;
    failOld(new Error("old process reply was lost"));
    const reply = await pending;
    assert.equal(reply.body.outcome, operation === "page.fill" ? "unknown" : "failed");
    if (operation === "page.fill") assert.equal(f.forwarder.journal.rows.get(request.body.command_id).state, "unknown");
    assert.equal(f.lifecycle.length, stops);
    assert.equal(f.runtime.incarnation, incarnation);
    assert.equal(f.runtime.state, "busy");
    assert.equal(f.forwarder.lease, lease);
    assert.equal((await f.send(command("release", newBinding, { lease: lease.value }))).body.outcome, "completed");
  });
}

test("local task cancellation removes only its queued acquire and fences later commands for that task", async t => {
  const f = await fixture(t), a = binding("A"), b = binding("B");
  const lease = await f.acquireTask(a);
  const queued = command("acquire", b, { wait_timeout_ms: 10000, session_ttl_ms: 600000 });
  const pending = f.send(queued);
  while (!f.forwarder.admission.queue.length) await new Promise(resolve => setImmediate(resolve));
  f.forwarder.cancelTask({ ...b, client_id: "foreign-client" });
  assert.equal(f.forwarder.admission.queue.length, 1);
  f.forwarder.cancelTask(b);
  assert.equal((await pending).body.outcome, "not_dispatched");
  assert.equal(f.forwarder.admission.queue.length, 0);
  assert.equal(f.forwarder.journal.rows.has(queued.body.command_id), false);
  assert.equal(f.forwarder.lease.binding, a);
  assert.equal(f.runtime.state, "busy");
  await f.send(command("release", a, { lease }));
  assert.equal((await f.send(command("acquire", b, { wait_timeout_ms: 0, session_ttl_ms: 600000 }))).body.outcome, "not_dispatched");
  assert.equal(f.calls.filter(row => row.action === "acquire").length, 1);
  await f.acquireTask({ ...b, local_task_id: "fresh-task-B", lease_id: "fresh-lease-B", page_id: "fresh-page-B" });
});

test("active task cancellation hands off the FIFO only after runtime cleanup has settled", async t => {
  const f = await fixture(t), a = binding("A"), b = binding("B");
  await f.acquireTask(a);
  let finishCleanup;
  const cleanup = new Promise(resolve => { finishCleanup = resolve; });
  const start = f.runtime.start;
  f.runtime.start = function() {
    if (this.stopping) throw new Error("Controller is stopping");
    return start.call(this);
  };
  f.runtime.stop = function(reason) {
    if (this.stopping) return this.stopping;
    this.state = "stopping";
    this.stopping = (async () => {
      await cleanup;
      this.incarnation = "";
      this.onStopped?.(reason, true);
      this.state = "stopped";
    })().finally(() => { this.stopping = null; });
    return this.stopping;
  };
  const queued = f.send(command("acquire", b, { wait_timeout_ms: 10000, session_ttl_ms: 600000 }));
  while (!f.forwarder.admission.queue.length) await new Promise(resolve => setImmediate(resolve));
  f.forwarder.cancelTask(a);
  assert.equal(f.forwarder.admission.queue.length, 1);
  finishCleanup();
  assert.equal((await queued).body.outcome, "completed");
  assert.equal(f.forwarder.lease.binding, b);
});

test("canceling a dispatched write preserves unknown while another task can acquire", async t => {
  let entered;
  const dispatched = new Promise(resolve => { entered = resolve; });
  const f = await fixture(t, { execute: (_body, { signal }) => new Promise((_, reject) => {
    entered(); signal.addEventListener("abort", () => reject(new Error("task canceled")), { once: true });
  }) });
  const a = binding("A"), lease = await f.acquireTask(a);
  const request = command("execute", a, { lease, operation: "page.fill", arguments: { ref: "e2", text: "fixture" } });
  const pending = f.send(request); await dispatched;
  await f.forwarder.cancelTask(a);
  const b = binding("B"); await f.acquireTask(b);
  const incarnation = f.runtime.incarnation;
  assert.equal((await pending).body.outcome, "unknown");
  assert.equal(f.forwarder.journal.rows.get(request.body.command_id).state, "unknown");
  assert.equal(f.forwarder.lease.binding, b);
  assert.equal(f.runtime.incarnation, incarnation);
});

test("durable local cancellation still refuses the same task after a fresh authority session", async t => {
  const f = await fixture(t);
  f.forwarder.isTaskCanceled = binding => binding.local_task_id === "task-B";
  await f.acquireTask(binding("A"));
  await f.forwarder.suspend();
  f.auth.transport.capabilities = { ...manifest(), session_id: "session-b" };
  const b = binding("B", f.auth.transport.capabilities);
  const commandCount = f.calls.length;
  assert.equal((await f.send(command("acquire", b, { wait_timeout_ms: 0, session_ttl_ms: 600000 }))).body.outcome,"not_dispatched");
  assert.equal(f.calls.length,commandCount);
  await f.acquireTask({ ...b, local_task_id: "fresh-B" });
});

test("a write the Controller proves was not applied fails without an unknown fence and keeps the session", async t => {
  const answers = [];
  const f = await fixture(t, { execute: async () => answers.shift() ?? { text: "fixture" } });
  const b = binding(); const lease = await f.acquireTask(b);
  const fill = (ref) => command("execute", b, { lease, operation: "page.fill", arguments: { ref, text: "en" } });
  const reject = (status, payload) => ({ [CONTROLLER_RESPONSE]: { status, payload: { error: "browser action was not applied to the page", retryable: false, ...payload } } });
  // A select element refused fill, and a ref from an old snapshot: nothing reached the page.
  answers.push(reject(422, { code: "browser_action_not_applied", not_applied: true }), reject(409, { code: "browser_page_stale", not_applied: true }),
    reject(400, { code: "invalid_request", not_applied: true }));
  for (const expected of ["browser_action_not_applied", "browser_page_stale", "browser_action_not_applied"]) {
    const request = fill("e5");
    const reply = await f.send(request);
    assert.equal(reply.body.outcome, "failed"); assert.equal(reply.body.error_code, expected);
    assert.equal(f.forwarder.journal.rows.get(request.body.command_id).state, "failed");
    // A duplicate delivery reports the settled failure without dispatching again.
    f.forwarder.flights.clear();
    assert.equal((await f.send(request)).body.outcome, "failed");
  }
  assert.deepEqual(f.forwarder.snapshot().unknown_writes, []);
  assert.ok(!f.lifecycle.includes("controller_call_failed")); assert.equal(f.runtime.state, "busy");
  // The model can retry on another target in the same session.
  const retried = fill("e6");
  const done = await f.send(retried);
  assert.equal(done.body.outcome, "completed");
  assert.equal(f.calls.filter(row => row.action === "execute").length, 4);

  // An error without the Controller's proof, even with the same code, stays unknown.
  answers.push(reject(422, { code: "browser_action_not_applied" }));
  const unproven = command("execute", b, { lease: f.forwarder.lease.value, operation: "page.fill", arguments: { ref: "e7", text: "en" } });
  const reply = await f.send(unproven);
  assert.equal(reply.body.outcome, "unknown"); assert.equal(f.forwarder.journal.rows.get(unproven.body.command_id).state, "unknown");
  assert.ok(f.lifecycle.includes("controller_call_failed"));
});

test("a local failure before dispatch reports unavailability, not a busy profile", async t => {
  const f = await fixture(t);
  // A local lookup that throws before anything is sent must not read as a
  // busy profile the Gateway would wait on.
  f.forwarder.isTaskCanceled = () => { throw new Error("Invalid local identifier"); };
  const response = await f.send(command("acquire", binding("A"), { wait_timeout_ms: 0, session_ttl_ms: 600000 }));
  assert.equal(response.body.outcome, "not_dispatched");
  assert.equal(response.body.error_code, "browser_controller_unavailable");
  assert.equal(f.calls.length, 0);
  f.forwarder.isTaskCanceled = () => false;
  await f.acquireTask(binding("A"));
  // Admission still reports a busy profile while another task holds it.
  const busy = await f.send(command("acquire", binding("B"), { wait_timeout_ms: 0, session_ttl_ms: 600000 }));
  assert.equal(busy.body.error_code, "browser_busy");
});

test("terminal facts are epoch-bound and late journal completion cannot publish old observations", async t => {
  const f = await fixture(t), b = binding(), lease = await f.acquireTask(b);
  let finishJournal, entered;
  const writing = new Promise(resolve => { entered = resolve; });
  const finish = f.forwarder.journal.finish.bind(f.forwarder.journal);
  f.forwarder.journal.finish = async (...args) => { entered(); await new Promise(resolve => { finishJournal = resolve; }); return finish(...args); };
  const request = command("execute", b, { lease, operation: "page.fill", arguments: { ref: "e2", text: "private" } });
  const pending = f.send(request); await writing;
  await f.forwarder.endTask({ ...b, connection_epoch: "stale-epoch" }, "completed");
  assert.equal(f.runtime.state, "busy");
  await f.forwarder.endTask(b, "completed");
  finishJournal(); const reply = await pending;
  assert.equal(reply.body.outcome, "completed", "the original receipt still settles");
  assert.equal(reply.body.payload, undefined);
  assert.equal(f.forwarder.results.entries.size, 0);
  assert.equal((await f.send(command("execute", b, { lease, operation: "page.read", arguments: {} }))).body.outcome, "not_dispatched");
});

test("failed task cleanup keeps its admission slot occupied and reports no handback", async t => {
  const f = await fixture(t), b = binding();
  await f.acquireTask(b);
  const slot = f.forwarder.admission.active;
  const completed = [];
  f.forwarder.registry.beginTaskEnd = () => [{ binding: b }];
  f.forwarder.registry.completeTaskEnd = groups => completed.push(groups);
  f.runtime.stop = async reason => { f.runtime.closed = true; f.runtime.state = "unavailable"; await f.runtime.onStopped(reason, false); throw new Error("unproved cleanup"); };
  await f.forwarder.endTask(b, "failed");
  assert.equal(f.forwarder.admission.active, slot);
  assert.equal(f.forwarder.state, "unavailable"); assert.equal(completed.length, 0);
  f.runtime.stop = async () => {}; // fixture teardown cannot prove production cleanup.
});

test("terminal fences expire after the lease window instead of exhausting browser availability", async t => {
  const f = await fixture(t), b = binding();
  await f.acquireTask(b);
  const now = Date.now; let offset = 0;
  t.mock.method(Date, "now", () => now.call(Date) + offset);
  const ended = id => ({ ...scope, local_conversation_id: "ended", local_task_id: `ended-${id}` });
  for (let i = 0; i < 4096; i++) await f.forwarder.endTask(ended(i), "completed");
  assert.equal(f.forwarder.state, "connected", "ordinary terminal facts fill the fence table without disabling the browser");
  offset = 16 * 60 * 1000;
  await f.forwarder.endTask(ended("late"), "completed");
  assert.equal(f.forwarder.state, "connected");
  assert.equal(f.forwarder.cancelledTasks.size, 1, "fences older than any admissible lease are retired");
  for (let i = 0; i < 4095; i++) await f.forwarder.endTask(ended(`burst-${i}`), "completed");
  assert.equal(f.forwarder.state, "connected");
  await f.forwarder.endTask(ended("overflow"), "completed");
  assert.equal(f.forwarder.state, "unavailable", "a burst inside the lease window still fails closed");
});

test("an owner takeover lets the write in flight finish, then refuses the task's commands as owner control", async t => {
  let entered, finish;
  const dispatched = new Promise(resolve => { entered = resolve; });
  const f = await fixture(t, { execute: body => body.operation !== "page.fill" ? { text: "fixture" } : new Promise(resolve => { entered(); finish = resolve; }) });
  const ended = [];
  // Only the task's own end counts; connecting the session suspends once with no task.
  f.forwarder.registry.beginTaskEnd = (b, reason) => { if (b) ended.push(reason); return []; };
  const a = binding("A"), lease = await f.acquireTask(a);
  const write = command("execute", a, { lease, operation: "page.fill", arguments: { ref: "e2", text: "fixture" } });
  const pending = f.send(write); await dispatched;
  const takeover = f.forwarder.takeOver(a);
  assert.equal(f.forwarder.ownerHolds(a), true);
  // A new command of the task is refused before dispatch while the write runs.
  const refused = await f.send(command("execute", a, { lease, operation: "page.snapshot", arguments: {} }));
  assert.equal(refused.body.outcome, "not_dispatched");
  assert.equal(refused.body.error_code, "browser_owner_control");
  assert.deepEqual(ended, [], "the task's browser work must not end before its write finishes");
  finish({ text: "filled" });
  assert.equal((await pending).body.outcome, "completed");
  assert.equal(await takeover, true);
  assert.deepEqual(ended, ["owner_takeover"]);
  assert.equal(f.forwarder.journal.rows.get(write.body.command_id).state, "completed");
  // After the pages went to the owner the task stays refused as owner control,
  // not as a canceled task, so the Gateway pauses its run.
  const later = await f.send(command("acquire", a, { wait_timeout_ms: 0, session_ttl_ms: 600000 }));
  assert.equal(later.body.error_code, "browser_owner_control");
  // Another task, and the run's continuation under the handoff's binding, are unaffected.
  await f.acquireTask({ ...a, local_task_id: "approval-A", lease_id: "lease-approval-A", page_id: "page-approval-A" });
});

test("an owner takeover outside the client scope is refused", async t => {
  const f = await fixture(t);
  assert.equal(await f.forwarder.takeOver({ ...binding("A"), client_id: "foreign-client" }), false);
  assert.equal(f.forwarder.ownerHolds(binding("A")), false);
});
