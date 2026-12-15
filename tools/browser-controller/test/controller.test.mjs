import assert from "node:assert/strict";
import test from "node:test";

import { aiPlatformURL } from "../src/ai-platform-login.mjs";
import { BrowserController } from "../src/controller.mjs";
import { publicError } from "../src/errors.mjs";
import { actionNotApplied } from "../src/mcp-errors.mjs";

const token = "qualification-token-value";

test("validateToken opens and closes one ephemeral task page", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({
    profileID: "default",
    clientFactory: factory,
    controllerGeneration: 101,
  });

  const input = { profile_id: "default", token };
  const result = await controller.validateToken(input);

  assert.equal(result.state, "ready");
  assert.equal(result.controller_generation, 101);
  assert.equal(result.session_generation, 1);
  assert.equal(result.page_generation, 1);
  assert.equal(input.token, "");
  assert.deepEqual(factory.clients[0].events, ["page:new", "page:close", "client:close"]);
  assert.equal(controller.health().active_session, false);
});

test("acquire serializes one profile and returns stable generations", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({
    profileID: "daily",
    clientFactory: factory,
    controllerGeneration: 202,
  });

  const first = await controller.acquire(acquireInput({ profile_id: "daily", task_id: "task-1", credential_generation: 7 }));
  assert.equal(first.controller_generation, 202);
  assert.equal(first.credential_generation, 7);
  assert.equal(first.session_generation, 1);
  assert.equal(first.page_generation, 1);

  await assert.rejects(
    controller.acquire(acquireInput({ profile_id: "daily", task_id: "task-2", credential_generation: 7 })),
    (error) => error.code === "browser_busy" && error.status === 409 && error.retryable,
  );

  await controller.release({
    session_id: first.session_id,
    controller_generation: first.controller_generation,
    session_generation: first.session_generation,
  });
  assert.equal(controller.health().state, "ready");

  const second = await controller.acquire(acquireInput({ profile_id: "daily", task_id: "task-2", credential_generation: 8 }));
  assert.equal(second.session_generation, 2);
  await controller.release({
    session_id: second.session_id,
    controller_generation: second.controller_generation,
    session_generation: second.session_generation,
  });
});

test("release rejects stale generations without closing the active lease", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({
    profileID: "default",
    clientFactory: factory,
    controllerGeneration: 303,
  });
  const lease = await controller.acquire(acquireInput());

  await assert.rejects(
    controller.release({
      session_id: lease.session_id,
      controller_generation: 302,
      session_generation: lease.session_generation,
    }),
    (error) => error.code === "browser_controller_stale",
  );
  assert.equal(controller.health().active_session, true);

  await assert.rejects(
    controller.release({
      session_id: lease.session_id,
      controller_generation: lease.controller_generation,
      session_generation: lease.session_generation + 1,
    }),
    (error) => error.code === "browser_session_stale",
  );
  assert.equal(controller.health().active_session, true);

  await controller.release({
    session_id: lease.session_id,
    controller_generation: lease.controller_generation,
    session_generation: lease.session_generation,
  });
});

test("execute binds operations to the active session generations", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({
    profileID: "default",
    clientFactory: factory,
    controllerGeneration: 404,
  });
  const lease = await controller.acquire(acquireInput({ credential_generation: 9 }));

  const listed = await controller.execute(executeInput(lease, "tabs.list", {}));
  assert.equal(listed.state, "completed");
  assert.equal(listed.credential_generation, 9);
  assert.deepEqual(listed.result, { operation: "tabs.list", arguments: {} });

  const created = await controller.execute(executeInput(lease, "tabs.new", { url: "https://example.test" }));
  assert.equal(created.page_generation, lease.page_generation + 1);
  await assert.rejects(
    controller.execute(executeInput(lease, "page.info", {})),
    (error) => error.code === "browser_page_stale",
  );

  const current = { ...lease, page_generation: created.page_generation };
  const selected = await controller.execute(executeInput(current, "page.info", { page_id: "page_1" }));
  assert.equal(selected.page_generation, current.page_generation);
  const latest = { ...current, page_generation: selected.page_generation };
  const handedOff = await controller.execute(executeInput(latest, "tabs.handoff", { page_id: "page_1" }));
  assert.equal(handedOff.page_generation, latest.page_generation + 1);
  const handedOffLease = { ...latest, page_generation: handedOff.page_generation };
  await assert.rejects(
    controller.execute(executeInput(handedOffLease, "page.evaluate", {})),
    (error) => error.code === "browser_operation_unavailable",
  );
  await controller.release({
    session_id: handedOffLease.session_id,
    controller_generation: handedOffLease.controller_generation,
    session_generation: handedOffLease.session_generation,
  });
});

test("execute reports failures that never reached the browser as not applied", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({ profileID: "default", clientFactory: factory, controllerGeneration: 404 });
  const lease = await controller.acquire(acquireInput());
  const fill = (input = lease) => controller.execute(executeInput(input, "page.fill", { ref: "e5", text: "en" }));
  const notApplied = (code) => (error) => error.code === code && error.notApplied === true &&
    publicError(error).not_applied === true;
  await assert.rejects(fill({ ...lease, page_generation: lease.page_generation + 1 }), notApplied("browser_page_stale"));
  await assert.rejects(fill({ ...lease, session_generation: lease.session_generation + 1 }), notApplied("browser_session_stale"));
  await assert.rejects(controller.execute(executeInput(lease, "page.evaluate", {})), notApplied("browser_operation_unavailable"));
  await assert.rejects(controller.execute({ ...executeInput(lease, "page.fill", {}), extra: true }), notApplied("invalid_request"));

  // A client failure keeps its own classification and never advances the page.
  const [client] = factory.clients;
  client.execute = async () => { throw actionNotApplied(); };
  await assert.rejects(fill(), notApplied("browser_action_not_applied"));
  client.execute = async () => { throw new Error("socket hang up"); };
  await assert.rejects(fill(), (error) => error.code === "browser_extension_unavailable" && error.notApplied !== true &&
    !Object.hasOwn(publicError(error), "not_applied"));
  delete client.execute;
  const filled = await fill();
  assert.equal(filled.page_generation, lease.page_generation + 1);
});

test("no operation starts while the owner holds the task's pages; control.status still answers", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({ profileID: "default", clientFactory: factory, controllerGeneration: 405 });
  const lease = await controller.acquire(acquireInput());
  const [client] = factory.clients;
  let owner = true;
  client.ownerHoldsControl = async () => owner;
  await assert.rejects(
    controller.execute(executeInput(lease, "page.fill", { ref: "e5", text: "en" })),
    (error) => error.code === "browser_owner_control" && error.notApplied === true && publicError(error).not_applied === true,
  );
  await assert.rejects(controller.execute(executeInput(lease, "page.snapshot", {})), (error) => error.code === "browser_owner_control");
  assert.deepEqual(client.events.filter((event) => event.startsWith("execute:")), []);
  const status = await controller.execute(executeInput(lease, "control.status", {}));
  assert.equal(status.page_generation, lease.page_generation);
  owner = false;
  await controller.execute(executeInput(lease, "page.snapshot", {}));
  assert.deepEqual(client.events.filter((event) => event.startsWith("execute:")), ["execute:control.status", "execute:page.snapshot"]);
});

test("execute advances page generation for every ref-invalidating operation", async () => {
  const controller = new BrowserController({
    profileID: "default",
    clientFactory: new FakeFactory(),
    controllerGeneration: 405,
  });
  let lease = await controller.acquire(acquireInput());

  for (const operation of [
    "page.info",
    "page.read",
    "page.screenshot",
    "page.snapshot",
    "page.wait",
    "tabs.list",
  ]) {
    const result = await controller.execute(executeInput(lease, operation, {}));
    assert.equal(result.page_generation, lease.page_generation, operation);
  }

  for (const operation of [
    "page.click",
    "page.fill",
    "page.navigate",
    "page.select",
    "page.type",
    "tabs.close",
    "tabs.handoff",
    "tabs.new",
  ]) {
    const result = await controller.execute(executeInput(lease, operation, {}));
    assert.equal(result.page_generation, lease.page_generation + 1, operation);
    lease = { ...lease, page_generation: result.page_generation };
  }

  await controller.release({
    session_id: lease.session_id,
    controller_generation: lease.controller_generation,
    session_generation: lease.session_generation,
  });
});

test("failed client startup releases the reservation", async () => {
  const factory = new FakeFactory({ failOpen: true });
  const controller = new BrowserController({ profileID: "default", clientFactory: factory });

  await assert.rejects(
    controller.acquire(acquireInput()),
    (error) => error.code === "browser_extension_unavailable" && error.retryable,
  );
  assert.equal(controller.health().state, "ready");
});

test("session TTL reaps the client and admits the next task", async () => {
  const factory = new FakeFactory();
  const controller = new BrowserController({
    profileID: "default",
    clientFactory: factory,
    defaultSessionTTLMS: 25,
  });
  await controller.acquire(acquireInput({ session_ttl_ms: 25 }));
  await waitFor(() => controller.health().state === "ready", 500);
  assert.deepEqual(factory.clients[0].events, ["page:new", "page:close", "client:close"]);

  const next = await controller.acquire(acquireInput({ task_id: "task-2", session_ttl_ms: 25 }));
  assert.equal(next.session_generation, 2);
  await controller.shutdown();
});

test("acquire rejects unsupported lanes and strict unknown fields", async () => {
  const controller = new BrowserController({ profileID: "default", clientFactory: new FakeFactory() });
  await assert.rejects(
    controller.acquire(acquireInput({ lane: "cli" })),
    (error) => error.code === "browser_lane_unavailable",
  );
  await assert.rejects(
    controller.validateToken({ profile_id: "default", token, extra: true }),
    (error) => error.code === "invalid_request",
  );
});

test("openProviderLogin shares the profile reservation and exposes no URL", async () => {
  const loginLauncher = new FakeLoginLauncher();
  const controller = new BrowserController({
    profileID: "default",
    clientFactory: new FakeFactory(),
    loginLauncher,
    controllerGeneration: 606,
  });

  const result = await controller.openProviderLogin({
    profile_id: "default",
    task_id: "login-task",
    provider: "chatgpt",
  });

  assert.deepEqual(result, {
    schema_version: 1,
    state: "opened",
    profile_id: "default",
    provider: "chatgpt",
    controller_generation: 606,
    session_generation: 1,
  });
  assert.deepEqual(loginLauncher.opened, ["https://chatgpt.com/"]);
  assert.equal(controller.health().state, "ready");
});

test("openProviderLogin rejects mail and unknown providers before reserving the profile", async () => {
  const loginLauncher = new FakeLoginLauncher();
  const controller = new BrowserController({ clientFactory: new FakeFactory(), loginLauncher });
  for (const provider of ["qq_mail", "gmail", "outlook", "unknown"]) {
    await assert.rejects(
      controller.openProviderLogin({ profile_id: "default", task_id: "login-task", provider }),
      (error) => error.code === "invalid_request" && error.status === 400,
      provider,
    );
  }
  assert.deepEqual(loginLauncher.opened, []);
  const next = await controller.acquire(acquireInput());
  assert.equal(next.session_generation, 1);
  await controller.shutdown();
});

test("openProviderLogin is unavailable without a launcher", async () => {
  const controller = new BrowserController({ clientFactory: new FakeFactory() });
  await assert.rejects(
    controller.openProviderLogin({ profile_id: "default", task_id: "login-task", provider: "claude" }),
    (error) => error.code === "browser_script_unavailable" && error.status === 503,
  );
});

test("login and validation cannot overlap an MCP session", async () => {
  const controller = new BrowserController({ clientFactory: new FakeFactory(), loginLauncher: new FakeLoginLauncher() });
  const lease = await controller.acquire(acquireInput());
  for (const action of [
    () => controller.acquire(acquireInput({ task_id: "task-2" })),
    () => controller.validateToken({ profile_id: "default", token }),
    () => controller.openProviderLogin({ profile_id: "default", task_id: "login", provider: "gemini" }),
  ]) await assert.rejects(action(), (error) => error.code === "browser_busy");
  await controller.release({
    session_id: lease.session_id,
    controller_generation: lease.controller_generation,
    session_generation: lease.session_generation,
  });
  await controller.openProviderLogin({ profile_id: "default", task_id: "login", provider: "gemini" });
});

test("a waiting acquire is admitted once the active session is released", async () => {
  const controller = new BrowserController({ clientFactory: new FakeFactory() });
  const first = await controller.acquire(acquireInput());
  const second = controller.acquire(acquireInput({ task_id: "task-2", wait_timeout_ms: 1000 }));
  await new Promise((resolve) => setTimeout(resolve, 10));
  await controller.release({
    session_id: first.session_id,
    controller_generation: first.controller_generation,
    session_generation: first.session_generation,
  });
  assert.equal((await second).session_generation, 2);
  await controller.shutdown();
  assert.equal(controller.health().active_session, false);
});

test("login launchers must expose loginURL and open", () => {
  for (const missing of ["loginURL", "open"]) {
    const launcher = new FakeLoginLauncher();
    launcher[missing] = undefined;
    assert.throws(() => new BrowserController({ clientFactory: new FakeFactory(), loginLauncher: launcher }), /loginLauncher is invalid/);
  }
});

function acquireInput(overrides = {}) {
  return {
    profile_id: "default",
    lane: "mcp",
    task_id: "task-1",
    credential_generation: 1,
    token,
    ...overrides,
  };
}

function executeInput(lease, operation, args) {
  return {
    session_id: lease.session_id,
    controller_generation: lease.controller_generation,
    session_generation: lease.session_generation,
    page_generation: lease.page_generation,
    operation,
    arguments: args,
  };
}

class FakeFactory {
  constructor({ failOpen = false } = {}) {
    this.failOpen = failOpen;
    this.clients = [];
  }

  info() {
    return { client: "fake", client_version: "1" };
  }

  async open({ token: candidate }) {
    assert.equal(candidate, token);
    if (this.failOpen) throw new Error("private startup detail");
    const client = new FakeClient();
    this.clients.push(client);
    return client;
  }
}

class FakeClient {
  constructor() {
    this.events = [];
    this.closedSignal = deferred();
    this.closed = this.closedSignal.promise;
  }

  async createTaskPage() {
    this.events.push("page:new");
  }

  async closeTaskPage() {
    if (this.events.at(-1) !== "page:close") this.events.push("page:close");
  }

  async execute(operation, args) {
    this.events.push(`execute:${operation}`);
    return { operation, arguments: args };
  }

  async close() {
    if (this.events.at(-1) !== "client:close") this.events.push("client:close");
    this.closedSignal.resolve({ code: 0, signal: null });
  }
}

class FakeLoginLauncher {
  constructor() {
    this.opened = [];
  }

  loginURL(provider) {
    return aiPlatformURL(provider);
  }

  async open(url) {
    this.opened.push(url);
  }
}

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

async function waitFor(predicate, timeoutMS) {
  const deadline = Date.now() + timeoutMS;
  while (!predicate()) {
    if (Date.now() >= deadline) throw new Error("condition timed out");
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
}

test("shutdown waits for MCP startup and closes its late task page", async () => {
  const opened = deferred();
  const factory = new FakeFactory();
  const originalOpen = factory.open.bind(factory);
  factory.open = async options => { await opened.promise; return originalOpen(options); };
  const controller = new BrowserController({ clientFactory: factory });
  const acquiring = assert.rejects(controller.acquire(acquireInput()), error => error.code === "browser_controller_stopping");
  await waitFor(() => controller.health().active_session, 500);
  let stopped = false;
  const stop = controller.shutdown().then(() => { stopped = true; });
  assert.equal(stopped, false);
  opened.resolve();
  await Promise.all([acquiring, stop]);
  assert.deepEqual(factory.clients[0].events, ["page:new", "page:close", "client:close"]);
  assert.equal(controller.health().active_session, false);
});
