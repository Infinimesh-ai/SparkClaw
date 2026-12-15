import assert from "node:assert/strict";
import test from "node:test";

import {
  BACKGROUND_INPUT_EVALUATE_FUNCTION,
  CONTROL_EVALUATE_FUNCTION,
  HANDOFF_EVALUATE_FUNCTION,
  OWNER_CONTROL_EVALUATE_FUNCTION,
} from "../src/protocol.mjs";
import { RelayConnection } from "../src/relay-connection.mjs";

test("relay exposes only its initial task tab and rejects owner-tab control", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  relay.attachInitialTab(fixture.taskTab);
  assert.deepEqual(JSON.parse(fixture.webSocket.sent[0]), {
    method: "chrome.tabs.onCreated",
    params: [{ id: 2, windowId: 7, active: true, pinned: false, url: "chrome-extension://bridge/connect.html", title: "" }],
  });
  await assert.rejects(
    relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 1 }, "1.3"] }),
    /outside the task allowlist/,
  );
  await assert.rejects(
    relay.handleCommand({ id: 2, method: "chrome.tabs.remove", params: [1] }),
    /outside the task allowlist/,
  );
  assert.deepEqual(relay.connectedTabIds(), [2]);
});

test("relay creates inactive same-window tabs and bounds debugger commands to them", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  const tab = await relay.handleCommand({
    id: 1,
    method: "chrome.tabs.create",
    params: [{ url: "https://example.com/", active: true, windowId: 99, pinned: true }],
  });
  assert.equal(tab.id, 3);
  assert.deepEqual(fixture.calls.create[0], {
    url: "https://example.com/", active: false, pinned: false, windowId: 7,
  });
  await relay.handleCommand({ id: 2, method: "chrome.debugger.attach", params: [{ tabId: 3 }, "1.3"] });
  await relay.handleCommand({ id: 3, method: "chrome.debugger.sendCommand", params: [{ tabId: 3 }, "Runtime.evaluate", { expression: "1 + 1" }] });
  await assert.rejects(
    relay.handleCommand({ id: 4, method: "chrome.debugger.sendCommand", params: [{ tabId: 3 }, "Storage.getCookies", {}] }),
    /Browser-wide command is unavailable/,
  );
  assert.equal(fixture.calls.sendCommand.length, 1);
});

test("relay moves subsequent task creation to the explicit handoff window", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);

  relay.moveTaskWindow(2, 8);
  const tab = await relay.handleCommand({
    id: 1,
    method: "chrome.tabs.create",
    params: [{ url: "https://example.com/next" }],
  });

  assert.equal(tab.windowId, 8);
  assert.equal(fixture.calls.create[0].windowId, 8);
});

test("foreground activation requires and consumes the exact handoff marker", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  const handoffs = [];
  const completed = [];
  relay.onhandoff = (tabId) => handoffs.push(tabId);
  relay.onhandoffcomplete = (tabId) => completed.push(tabId);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({ id: 2, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Page.bringToFront", {}] });
  assert.equal(fixture.calls.sendCommand.length, 0);
  await relay.handleCommand({
    id: 3,
    method: "chrome.debugger.sendCommand",
    params: [{ tabId: 2 }, "Runtime.callFunctionOn", {
      functionDeclaration: "(utilityScript, ...args) => utilityScript.evaluate(...args)",
      objectId: "utility",
      arguments: [
        { objectId: "utility" },
        { value: true },
        { value: true },
        { value: `async (expr) => {
              const value = eval(\`(\${expr})\`);
              const isFunction = typeof value === "function";
              const result = await (isFunction ? value() : value);
              return { result, isFunction };
            }` },
        { value: 1 },
        { value: JSON.stringify({ s: HANDOFF_EVALUATE_FUNCTION }) },
      ],
      returnByValue: true,
      awaitPromise: true,
      userGesture: true,
    }],
  });
  await relay.handleCommand({ id: 4, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Page.bringToFront", {}] });
  await relay.handleCommand({ id: 5, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Page.bringToFront", {}] });
  assert.deepEqual(fixture.calls.sendCommand.map((call) => call[1]), ["Runtime.callFunctionOn", "Page.bringToFront"]);
  assert.deepEqual(handoffs, [2, 2]);
  assert.deepEqual(completed, [2, 2]);
});

test("Electron task mode rejects handoff while keeping background page selection inert", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection({ ...fixture.options, allowTaskHandoff: false });
  const selected = [];
  relay.ontabselected = tabID => selected.push(tabID);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await assert.rejects(relay.handleCommand({
    id: 2,
    method: "chrome.debugger.sendCommand",
    params: [{ tabId: 2 }, "Runtime.evaluate", { expression: HANDOFF_EVALUATE_FUNCTION }],
  }), /Task handoff is unavailable/);
  assert.deepEqual(await relay.handleCommand({
    id: 3,
    method: "chrome.debugger.sendCommand",
    params: [{ tabId: 2 }, "Page.bringToFront", {}],
  }), {});
  assert.deepEqual(fixture.calls.sendCommand, []);
  assert.deepEqual(selected, [2]);
});

test("background input enables only the owned renderer and never grants window handoff", async () => {
  for (const wrapped of [false, true]) {
    const fixture = createFixture();
    const relay = new RelayConnection(fixture.options);
    const handoffs = [];
    relay.onhandoff = tabId => handoffs.push(tabId);
    relay.onhandoffcomplete = tabId => handoffs.push(tabId);
    await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
    const method = wrapped ? "Runtime.callFunctionOn" : "Runtime.evaluate";
    const params = wrapped ? {
      functionDeclaration: "(utilityScript, ...args) => utilityScript.evaluate(...args)", objectId: "utility",
      arguments: [{ objectId: "utility" }, { value: true }, { value: true }, { value: "wrapper" },
        { value: 1 }, { value: JSON.stringify({ s: BACKGROUND_INPUT_EVALUATE_FUNCTION }) }],
      returnByValue: true, awaitPromise: true, userGesture: true,
    } : { expression: BACKGROUND_INPUT_EVALUATE_FUNCTION };
    await relay.handleCommand({ id: 2, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, method, params] });
    await relay.handleCommand({ id: 3, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Page.bringToFront", {}] });
    await assert.rejects(relay.handleCommand({ id: 4, method: "chrome.debugger.sendCommand",
      params: [{ tabId: 1 }, method, params] }), /not attached/);
    assert.deepEqual(fixture.calls.sendCommand, [
      [{ tabId: 2 }, "Emulation.setFocusEmulationEnabled", { enabled: true }],
      [{ tabId: 2 }, method, params],
    ]);
    assert.deepEqual(handoffs, []);
    assert.deepEqual(fixture.calls.create, []);
    assert.deepEqual(fixture.calls.update, []);
  }
});

test("background input requires an exact marker and propagates initialization failure", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({ id: 2, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Runtime.evaluate",
    { expression: BACKGROUND_INPUT_EVALUATE_FUNCTION + ";" }] });
  assert.deepEqual(fixture.calls.sendCommand.map(call => call[1]), ["Runtime.evaluate"]);
  fixture.chromeAPI.debugger.sendCommand = async () => { throw new Error("initialization failed"); };
  await assert.rejects(relay.handleCommand({ id: 3, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Runtime.evaluate",
    { expression: BACKGROUND_INPUT_EVALUATE_FUNCTION }] }), /initialization failed/);
});

test("marker text in an unrelated debugger command cannot authorize focus", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({
    id: 2,
    method: "chrome.debugger.sendCommand",
    params: [{ tabId: 2 }, "Runtime.callFunctionOn", {
      functionDeclaration: "(utilityScript, ...args) => utilityScript.evaluate(...args)",
      objectId: "utility",
      arguments: [{ objectId: "utility" }, { value: HANDOFF_EVALUATE_FUNCTION }],
      returnByValue: true,
      awaitPromise: true,
      userGesture: true,
    }],
  });
  await relay.handleCommand({ id: 3, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Page.bringToFront", {}] });
  assert.deepEqual(fixture.calls.sendCommand.map((call) => call[1]), ["Runtime.callFunctionOn"]);
});

test("only same-window children of allowed tabs enter the task allowlist", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  fixture.events.tabsCreated.emit({ id: 4, windowId: 7, openerTabId: 2, active: true, url: "https://example.com/popup" });
  fixture.events.tabsCreated.emit({ id: 5, windowId: 8, openerTabId: 2, active: true, url: "https://example.com/window" });
  fixture.events.tabsCreated.emit({ id: 6, windowId: 7, openerTabId: 1, active: false, url: "https://owner.example/" });
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(relay.connectedTabIds().sort((a, b) => a - b), [2, 4]);
  assert.deepEqual(fixture.calls.update, [[4, { active: false }]]);
  assert.deepEqual(fixture.calls.remove, [5]);
});

test("closing a controlled task tab cancels only its control and closes an empty connection", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  const detached = [];
  relay.ontabdetached = tabId => detached.push(tabId);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({ id: 2, method: "chrome.tabs.create", params: [{ url: "https://example.com/task" }] });
  await relay.handleCommand({ id: 3, method: "chrome.debugger.attach", params: [{ tabId: 3 }, "1.3"] });

  fixture.events.tabsRemoved.emit(3, { windowId: 7, isWindowClosing: false });

  assert.deepEqual(detached, [3]);
  assert.deepEqual(relay.connectedTabIds(), [2]);
  assert.equal(relay.closed, false);
  await assert.rejects(relay.handleCommand({ id: 4, method: "chrome.debugger.sendCommand",
    params: [{ tabId: 3 }, "Runtime.evaluate", { expression: "1" }] }), /not attached/);
  await relay.handleCommand({ id: 5, method: "chrome.debugger.sendCommand",
    params: [{ tabId: 2 }, "Runtime.evaluate", { expression: "1" }] });

  fixture.events.tabsRemoved.emit(2, { windowId: 7, isWindowClosing: false });

  assert.deepEqual(detached, [3, 2]);
  assert.deepEqual(relay.connectedTabIds(), []);
  assert.equal(relay.closed, true);
  assert.equal(fixture.webSocket.readyState, 3);
  assert.deepEqual(fixture.calls.detach, [], "Chrome already detached the debugger when the tab disappeared");
});

test("successful task removal delivers closure whether Chrome events precede or follow its reply", async () => {
  for (const order of ["events-first", "reply-first"]) {
    const fixture = createFixture();
    const relay = new RelayConnection(fixture.options);
    const detached = [];
    relay.ontabdetached = tabId => detached.push(tabId);
    await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
    await relay.handleCommand({ id: 2, method: "chrome.tabs.create", params: [{ url: "https://example.com/task" }] });
    await relay.handleCommand({ id: 3, method: "chrome.debugger.attach", params: [{ tabId: 3 }, "1.3"] });
    const removedEvents = id => {
      fixture.events.debuggerDetach.emit({ tabId: id }, "target_closed");
      fixture.events.tabsRemoved.emit(id, { windowId: 7, isWindowClosing: false });
    };
    fixture.chromeAPI.tabs.remove = async id => {
      fixture.calls.remove.push(id);
      if (order === "events-first") removedEvents(id);
    };

    for (const id of [3, 2]) {
      await relay.handleCommand({ id: id + 10, method: "chrome.tabs.remove", params: [id] });
      if (order === "reply-first") removedEvents(id);
      const removals = fixture.webSocket.sent.map(JSON.parse).filter(message => message.method === "chrome.tabs.onRemoved");
      assert.equal(removals.filter(message => message.params[0] === id).length, 1,
        `${order}: Playwright must observe every removed target exactly once`);
      assert.deepEqual(detached, id === 3 ? [3] : [3, 2]);
      assert.equal(relay.closed, id === 2, `${order}: close only after the last owned tab`);
    }
    assert.deepEqual(fixture.calls.remove, [3, 2]);
    assert.deepEqual(fixture.calls.detach, [], "a removed tab needs no second debugger detach");
  }
});

test("failed removal keeps ownership and cannot invent a closed target", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  fixture.chromeAPI.tabs.remove = async () => { throw new Error("Chrome removal failed"); };
  await assert.rejects(relay.handleCommand({ id: 2, method: "chrome.tabs.remove", params: [2] }), /removal failed/);
  assert.deepEqual(relay.connectedTabIds(), [2]);
  assert.deepEqual([...relay.attachedTabs], [2]);
  assert.deepEqual(fixture.webSocket.sent, []);
  assert.equal(relay.closed, false);
  relay.close("test finished");
});

test("removal completion never admits foreign events or revives handed-off ownership", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({ id: 2, method: "chrome.tabs.create", params: [{ url: "https://example.com/task" }] });
  let complete;
  fixture.chromeAPI.tabs.remove = () => new Promise(resolve => { complete = resolve; });
  const removal = relay.handleCommand({ id: 3, method: "chrome.tabs.remove", params: [3] });
  relay.releaseTab(3);
  fixture.events.debuggerDetach.emit({ tabId: 1 }, "target_closed");
  fixture.events.tabsRemoved.emit(1, { windowId: 7, isWindowClosing: false });
  complete();
  await removal;
  fixture.events.tabsRemoved.emit(3, { windowId: 7, isWindowClosing: false });
  assert.deepEqual(fixture.webSocket.sent, []);
  assert.deepEqual(relay.connectedTabIds(), [2]);
  assert.equal(relay.closed, false);
  await assert.rejects(relay.handleCommand({ id: 4, method: "chrome.tabs.remove", params: [[2, 1]] }), /outside the task allowlist/);
  relay.close("test finished");
});

test("concurrent relay groups isolate events, popups and disconnect cleanup", async () => {
  const fixture = createFixture();
  const first = new RelayConnection(fixture.options);
  const socket = createFixture().webSocket;
  const second = new RelayConnection({ ...fixture.options, webSocket: socket,
    initialTab: { ...fixture.taskTab, id: 20 } });
  await first.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await second.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 20 }, "1.3"] });
  fixture.events.debuggerEvent.emit({ tabId: 2 }, "Page.loadEventFired", { timestamp: 1 });
  fixture.events.debuggerEvent.emit({ tabId: 20 }, "Page.loadEventFired", { timestamp: 2 });
  assert.deepEqual(fixture.webSocket.sent.map(JSON.parse).map(item => item.params[0].tabId), [2]);
  assert.deepEqual(socket.sent.map(JSON.parse).map(item => item.params[0].tabId), [20]);
  fixture.events.tabsCreated.emit({ id: 21, windowId: 7, openerTabId: 20, active: false });
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(first.connectedTabIds(), [2]);
  assert.deepEqual(second.connectedTabIds(), [20, 21]);
  await assert.rejects(first.handleCommand({ id: 2, method: "chrome.tabs.remove", params: [20] }), /outside the task allowlist/);
  first.close("first mailbox stopped");
  assert.deepEqual(fixture.calls.detach, [[{ tabId: 2 }]]);
  assert.equal(second.closed, false);
  await second.handleCommand({ id: 2, method: "chrome.debugger.sendCommand", params: [{ tabId: 20 }, "Runtime.evaluate", { expression: "1" }] });
  assert.equal(fixture.calls.sendCommand.length, 1);
  fixture.events.debuggerEvent.emit({ tabId: 20 }, "Page.loadEventFired", { timestamp: 3 });
  assert.equal(socket.sent.map(JSON.parse).at(-1).params[2].timestamp, 3);
  second.close("finished");
});

test("the control marker evaluates the owner control marker while the owner holds the task's pages", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  let owner = false;
  relay.ownerHolds = () => owner;
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  const marker = { id: 2, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Runtime.evaluate", { expression: CONTROL_EVALUATE_FUNCTION }] };
  await relay.handleCommand(marker);
  assert.equal(fixture.calls.sendCommand.length, 1);
  owner = true;
  await relay.handleCommand(marker);
  // The page evaluates the owner control function in the marker's place.
  assert.deepEqual(fixture.calls.sendCommand[1][2], { expression: OWNER_CONTROL_EVALUATE_FUNCTION });
  const serialized = (value) => ({ id: 4, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Runtime.callFunctionOn", {
    functionDeclaration: "(utilityScript, ...args) => utilityScript.evaluate(...args)", objectId: "utility",
    returnByValue: true, awaitPromise: true, userGesture: true,
    arguments: [{ objectId: "utility" }, { value: true }, { value: true }, { value: "" }, { value: 1 }, { value }],
  }] });
  await relay.handleCommand(serialized(JSON.stringify({ s: CONTROL_EVALUATE_FUNCTION })));
  assert.equal(fixture.calls.sendCommand[2][2].arguments[5].value, JSON.stringify({ s: OWNER_CONTROL_EVALUATE_FUNCTION }));
  assert.equal(fixture.calls.sendCommand[2][2].arguments[4].value, 1);
  // Other commands still pass: Playwright keeps its page state while the owner works.
  await relay.handleCommand({ id: 3, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Runtime.evaluate", { expression: "1" }] });
  assert.equal(fixture.calls.sendCommand.length, 4);
});

test("relayed Input commands are bracketed so the page lock lets the task's input through", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  const order = [];
  relay.oninputcommand = async (tabId, open) => { order.push(`${open ? "open" : "close"}:${tabId}`); };
  fixture.chromeAPI.debugger.sendCommand = async (_target, method) => { order.push(method); return {}; };
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({ id: 2, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "Input.insertText", { text: "x" }] });
  await relay.handleCommand({ id: 3, method: "chrome.debugger.sendCommand", params: [{ tabId: 2 }, "DOM.focus", {}] });
  assert.deepEqual(order, ["open:2", "Input.insertText", "close:2", "DOM.focus"]);
});

test("closing the task leaves the pages the owner holds open as the owner's tabs", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  const kept = [];
  relay.ownerHolds = () => true;
  relay.ontabkept = (tabId) => kept.push(tabId);
  await relay.handleCommand({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] });
  await relay.handleCommand({ id: 2, method: "chrome.tabs.remove", params: [2] });
  assert.deepEqual(fixture.calls.remove, []);
  assert.deepEqual(fixture.calls.detach, [[{ tabId: 2 }]]);
  assert.deepEqual(kept, [2]);
  assert.ok(fixture.webSocket.sent.some((raw) => JSON.parse(raw).method === "chrome.tabs.onRemoved"));
});

test("idle time counts from the task's last command and is zero while one is in flight", async () => {
  const fixture = createFixture();
  const relay = new RelayConnection(fixture.options);
  let finish;
  fixture.chromeAPI.debugger.attach = () => new Promise((resolve) => { finish = resolve; });
  relay.webSocket.onmessage({ data: JSON.stringify({ id: 1, method: "chrome.debugger.attach", params: [{ tabId: 2 }, "1.3"] }) });
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(relay.idleMS(), 0);
  finish();
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(relay.idleMS(Date.now() + 500) >= 500);
});

function createFixture() {
  const events = {
    debuggerEvent: event(), debuggerDetach: event(), tabsCreated: event(), tabsRemoved: event(),
  };
  const calls = { attach: [], detach: [], sendCommand: [], create: [], remove: [], update: [] };
  const chromeAPI = {
    downloads: { onCreated: event() },
    debugger: {
      onEvent: events.debuggerEvent,
      onDetach: events.debuggerDetach,
      attach: async (...args) => { calls.attach.push(args); },
      detach: async (...args) => { calls.detach.push(args); },
      sendCommand: async (...args) => { calls.sendCommand.push(args); return {}; },
    },
    tabs: {
      onCreated: events.tabsCreated,
      onRemoved: events.tabsRemoved,
      create: async (options) => { calls.create.push(options); return { id: 3, windowId: options.windowId, active: false, url: options.url }; },
      remove: async (ids) => { calls.remove.push(ids); },
      update: async (...args) => { calls.update.push(args); },
    },
  };
  const webSocket = {
    readyState: 1,
    sent: [],
    send(value) { this.sent.push(value); },
    close() { this.readyState = 3; this.onclose?.(); },
  };
  const taskTab = { id: 2, windowId: 7, active: true, pinned: false, url: "chrome-extension://bridge/connect.html" };
  return { options: { webSocket, chromeAPI, initialTab: taskTab }, webSocket, chromeAPI, taskTab, calls, events };
}

function event() {
  const listeners = new Set();
  return {
    addListener(listener) { listeners.add(listener); },
    removeListener(listener) { listeners.delete(listener); },
    emit(...args) { for (const listener of listeners) listener(...args); },
  };
}
