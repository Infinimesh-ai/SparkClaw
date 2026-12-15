// Derived from Microsoft Playwright packages/extension/src/relayConnection.ts
// at 260eae31113073927b93c5c7591b5ae039952dd0. Apache-2.0.

import {
  BACKGROUND_INPUT_EVALUATE_FUNCTION,
  CONTROL_EVALUATE_FUNCTION,
  HANDOFF_EVALUATE_FUNCTION,
  HANDOFF_MARKER,
  OWNER_CONTROL_EVALUATE_FUNCTION,
} from "./protocol.mjs";
import { TaskDownloads } from "./downloads.mjs";

const WEBSOCKET_OPEN = 1;

const ALLOWED_COMMANDS = new Set([
  "chrome.debugger.attach",
  "chrome.debugger.detach",
  "chrome.debugger.sendCommand",
  "chrome.tabs.create",
  "chrome.tabs.remove",
  "sparkclaw.downloads.configure",
  "sparkclaw.downloads.cancel",
  "sparkclaw.downloads.release",
]);
const EVENT_METHODS = [
  "chrome.debugger.onEvent",
  "chrome.debugger.onDetach",
  "chrome.tabs.onCreated",
  "chrome.tabs.onRemoved",
];
const BLOCKED_CDP_METHODS = new Set([
  "Browser.close",
  "Network.clearBrowserCache",
  "Network.clearBrowserCookies",
  "Network.deleteCookies",
  "Network.getAllCookies",
  "Network.getCookies",
  "Network.setCookie",
  "Network.setCookies",
  "Storage.clearCookies",
  "Storage.getCookies",
  "Storage.setCookies",
  "Target.getBrowserContexts",
  "Target.getTargets",
  "Target.createBrowserContext",
  "Target.disposeBrowserContext",
  "Target.createTarget",
  "Target.closeTarget",
  "Target.setDiscoverTargets",
]);

export class RelayConnection {
  constructor({ webSocket, chromeAPI = chrome, initialTab, taskWindowID = initialTab?.windowId,
    allowTaskHandoff = true }) {
    if (!webSocket || !validTab(initialTab) || !Number.isInteger(taskWindowID)) {
      throw new TypeError("Relay connection requires one initial task tab");
    }
    this.webSocket = webSocket;
    this.chrome = chromeAPI;
    this.taskWindowID = taskWindowID;
    this.allowTaskHandoff = allowTaskHandoff;
    this.allowedTabs = new Set([initialTab.id]);
    this.attachedTabs = new Set();
    this.handoffGrants = new Set();
    this.eventListeners = [];
    this.closed = false;
    this.onclose = null;
    this.ontaballowed = null;
    this.ontabattached = null;
    this.ontabdetached = null;
    this.onhandoff = null;
    this.onhandoffcomplete = null;
    this.ontabselected = null;
    // ownerHolds() says whether the owner holds this task's pages; the
    // Controller's control marker then evaluates the owner control marker. oninputcommand(tabId,
    // open) brackets each relayed Input command so the page's input lock lets
    // the task's own trusted input through.
    this.ownerHolds = null;
    this.oninputcommand = null;
    this.ontabkept = null;
    this.commandsInFlight = 0;
    this.lastCommandAt = 0;
    this.downloads = new TaskDownloads({ chromeAPI, send: message => this.#send(message),
      ownsTab: tabId => this.allowedTabs.has(tabId) && this.attachedTabs.has(tabId) });
    this.#installEventForwarders();
    this.webSocket.onmessage = (event) => {
      void this.#onMessage(event);
    };
    this.webSocket.onclose = () => this.#onClose();
  }

  didInitialize() {
    this.#send({ method: "extension.initialized", params: [] });
  }

  attachInitialTab(tab) {
    if (!validTab(tab) || !this.allowedTabs.has(tab.id)) throw new Error("Task tab is not allowed");
    this.#send({ method: "chrome.tabs.onCreated", params: [publicTab(tab)] });
  }

  connectedTabIds() {
    return [...this.allowedTabs];
  }

  moveTaskWindow(tabId, windowId) {
    if (!this.allowedTabs.has(tabId) || !Number.isInteger(windowId)) {
      throw new Error("Task window move is invalid");
    }
    this.taskWindowID = windowId;
  }

  close(message) {
    if (this.webSocket.readyState === WEBSOCKET_OPEN) this.webSocket.close(1000, message);
    this.#onClose();
  }

  releaseTab(tabId) {
    if (!this.allowedTabs.has(tabId)) return;
    if (this.attachedTabs.has(tabId)) {
      void this.chrome.debugger.detach({ tabId }).catch(() => {});
      this.#markDetached(tabId);
      this.#send({ method: "chrome.debugger.onDetach", params: [{ tabId }, "canceled_by_user"] });
    }
    this.allowedTabs.delete(tabId);
    this.handoffGrants.delete(tabId);
    this.#checkEmpty();
  }

  async handleCommand(message) {
    if (!message || typeof message !== "object" || !Number.isSafeInteger(message.id) ||
        !ALLOWED_COMMANDS.has(message.method) ||
        (message.params !== undefined && !Array.isArray(message.params))) {
      throw new Error("Invalid bridge command");
    }
    const args = message.params ?? [];
    if (message.method.startsWith("sparkclaw.downloads.")) return this.downloads.command(message.method, args);
    switch (message.method) {
      case "chrome.tabs.create":
        return this.#createTaskTab(args);
      case "chrome.tabs.remove":
        return this.#removeTaskTabs(args);
      case "chrome.debugger.attach":
        return this.#attachDebugger(args);
      case "chrome.debugger.detach":
        return this.#detachDebugger(args);
      case "chrome.debugger.sendCommand":
        return this.#sendDebuggerCommand(args);
      default:
        throw new Error("Unknown bridge command");
    }
  }

  async #createTaskTab(args) {
    if (args.length !== 1 || !plainObject(args[0])) throw new Error("Invalid tab creation");
    const rawURL = args[0].url;
    if (rawURL !== undefined && (typeof rawURL !== "string" || rawURL.length > 16384)) {
      throw new Error("Invalid task URL");
    }
    const tab = await this.chrome.tabs.create({
      ...(rawURL === undefined ? {} : { url: rawURL }),
      active: false,
      pinned: false,
      windowId: this.taskWindowID,
    });
    if (!validTab(tab) || tab.windowId !== this.taskWindowID) throw new Error("Task tab creation failed");
    this.#allowTab(tab);
    return publicTab(tab);
  }

  async #removeTaskTabs(args) {
    if (args.length !== 1) throw new Error("Invalid tab removal");
    const ids = Array.isArray(args[0]) ? args[0] : [args[0]];
    if (ids.length === 0 || ids.some((id) => !Number.isInteger(id) || !this.allowedTabs.has(id))) {
      throw new Error("Tab is outside the task allowlist");
    }
    if (this.ownerHolds?.()) {
      // The owner holds these pages: closing the task leaves them open as the
      // owner's own tabs. Playwright still sees them closed.
      for (const id of ids) {
        if (this.attachedTabs.has(id)) await this.chrome.debugger.detach({ tabId: id }).catch(() => {});
        await this.#onChromeEvent("chrome.tabs.onRemoved", [id]);
        this.ontabkept?.(id);
      }
      return {};
    }
    await this.chrome.tabs.remove(args[0]);
    // Chrome may resolve removal before delivering onRemoved/onDetach. If we
    // forget ownership first, those later events are filtered and Playwright
    // waits forever for its page's closed notification. Successful removal is
    // closure proof for these exact owned IDs; use the same forwarding path,
    // which also deduplicates earlier events and ignores released ownership.
    for (const id of ids) await this.#onChromeEvent("chrome.tabs.onRemoved", [id]);
    return {};
  }

  async #attachDebugger(args) {
    const tabId = targetTabID(args[0]);
    if (args.length !== 2 || !this.allowedTabs.has(tabId) || typeof args[1] !== "string") {
      throw new Error("Tab is outside the task allowlist");
    }
    const result = await this.chrome.debugger.attach(args[0], args[1]);
    this.attachedTabs.add(tabId);
    this.ontabattached?.(tabId);
    return result ?? {};
  }

  async #detachDebugger(args) {
    const tabId = targetTabID(args[0]);
    if (args.length !== 1 || !this.attachedTabs.has(tabId)) throw new Error("Task tab is not attached");
    const result = await this.chrome.debugger.detach(args[0]);
    this.#markDetached(tabId);
    this.#checkEmpty();
    return result ?? {};
  }

  async #sendDebuggerCommand(args) {
    const tabId = targetTabID(args[0]);
    const method = args[1];
    if (args.length < 2 || args.length > 3 || !this.attachedTabs.has(tabId) || typeof method !== "string") {
      throw new Error("Task tab is not attached");
    }
    if (BLOCKED_CDP_METHODS.has(method)) throw new Error("Browser-wide command is unavailable");
    const params = args[2];
    if (isRuntimeMarker(method, params, CONTROL_EVALUATE_FUNCTION) && this.ownerHolds?.()) {
      args = [args[0], method, ownerControlParams(method, params)];
    }
    const grantsHandoff = isRuntimeMarker(method, params, HANDOFF_EVALUATE_FUNCTION);
    if (!this.allowTaskHandoff && grantsHandoff) throw new Error("Task handoff is unavailable");
    if (isRuntimeMarker(method, params, BACKGROUND_INPUT_EVALUATE_FUNCTION)) {
      // Keep this task's renderer responsive without activating its tab or window.
      await this.chrome.debugger.sendCommand(args[0], "Emulation.setFocusEmulationEnabled", { enabled: true });
    }
    if (method === "Page.bringToFront") {
      this.ontabselected?.(tabId);
      if (!this.allowTaskHandoff) return {};
      if (!this.handoffGrants.delete(tabId)) return {};
      this.onhandoff?.(tabId);
    }
    const input = method.startsWith("Input.");
    if (input) await this.oninputcommand?.(tabId, true);
    let result;
    try {
      result = await this.chrome.debugger.sendCommand(...args) ?? {};
    } finally {
      if (input) this.oninputcommand?.(tabId, false);
    }
    if (method === "Page.bringToFront") await this.onhandoffcomplete?.(tabId);
    if (grantsHandoff) {
      this.onhandoff?.(tabId);
      await this.onhandoffcomplete?.(tabId);
      this.handoffGrants.add(tabId);
    }
    return result;
  }

  #allowTab(tab) {
    if (this.allowedTabs.has(tab.id)) return;
    this.allowedTabs.add(tab.id);
    this.ontaballowed?.(tab.id);
  }

  #forgetTab(tabId) {
    this.allowedTabs.delete(tabId);
    this.#markDetached(tabId);
    this.handoffGrants.delete(tabId);
  }

  #markDetached(tabId) {
    if (!this.attachedTabs.delete(tabId)) return;
    this.ontabdetached?.(tabId);
  }

  #installEventForwarders() {
    for (const fullMethod of EVENT_METHODS) {
      const target = resolveChromeMember(this.chrome, fullMethod);
      const listener = (...args) => {
        void this.#onChromeEvent(fullMethod, args);
      };
      target.obj[target.name].addListener(listener);
      this.eventListeners.push(() => target.obj[target.name].removeListener(listener));
    }
  }

  async #onChromeEvent(fullMethod, args) {
    if (this.closed) return;
    if (fullMethod === "chrome.tabs.onCreated") {
      const tab = args[0];
      if (!validTab(tab) || !this.allowedTabs.has(tab.openerTabId)) return;
      if (tab.windowId !== this.taskWindowID) {
        await this.chrome.tabs.remove(tab.id).catch(() => {});
        return;
      }
      this.#allowTab(tab);
      await this.chrome.tabs.update(tab.id, { active: false }).catch(() => {});
      this.#send({ method: fullMethod, params: [publicTab(tab)] });
      return;
    }
    const tabId = fullMethod === "chrome.tabs.onRemoved" ? args[0] : targetTabID(args[0]);
    if (!Number.isInteger(tabId) || !this.allowedTabs.has(tabId)) return;
    if (fullMethod.startsWith("chrome.debugger.") && !this.attachedTabs.has(tabId)) return;
    if (fullMethod === "chrome.debugger.onEvent" && this.downloads.onPageEvent(args[0], args[1], args[2])) return;
    this.#send({ method: fullMethod, params: args });
    if (fullMethod === "chrome.debugger.onDetach") this.#markDetached(tabId);
    if (fullMethod === "chrome.tabs.onRemoved") this.#forgetTab(tabId);
    this.#checkEmpty();
  }

  // How long the task has sent no command, 0 while one is in flight. A
  // takeover waits for the Controller's operation to finish this way.
  idleMS(now = Date.now()) {
    return this.commandsInFlight > 0 ? 0 : now - this.lastCommandAt;
  }

  async #onMessage(event) {
    let message;
    this.commandsInFlight++;
    try {
      message = JSON.parse(event.data);
      const result = await this.handleCommand(message);
      this.#send({ id: message.id, result });
    } catch (error) {
      this.#send({ id: message?.id, error: error instanceof Error ? error.message : "Bridge command failed" });
    } finally {
      this.commandsInFlight--;
      this.lastCommandAt = Date.now();
    }
  }

  #send(message) {
    if (!this.closed && this.webSocket.readyState === WEBSOCKET_OPEN) {
      this.webSocket.send(JSON.stringify(message));
    }
  }

  #checkEmpty() {
    if (this.allowedTabs.size === 0) this.close("All task tabs released");
  }

  #onClose() {
    if (this.closed) return;
    this.closed = true;
    this.downloads.close();
    for (const remove of this.eventListeners) remove();
    this.eventListeners = [];
    for (const tabId of [...this.attachedTabs]) {
      void this.chrome.debugger.detach({ tabId }).catch(() => {});
      this.#markDetached(tabId);
    }
    this.allowedTabs.clear();
    this.handoffGrants.clear();
    this.onclose?.();
  }
}

function isRuntimeMarker(method, params, expression) {
  if (!new Set(["Runtime.callFunctionOn", "Runtime.evaluate"]).has(method) || !plainObject(params)) return false;
  if (method === "Runtime.evaluate") return params.expression === expression;
  if (typeof params.functionDeclaration !== "string" || typeof params.objectId !== "string" ||
      !params.functionDeclaration.includes("utilityScript") || !params.functionDeclaration.includes(".evaluate(") ||
      params.returnByValue !== true || params.awaitPromise !== true || params.userGesture !== true ||
      !Array.isArray(params.arguments) || params.arguments.length !== 6 ||
      typeof params.arguments[0]?.objectId !== "string") return false;
  return serializedMarkerFunction(params.arguments[5]?.value, expression);
}

// The control marker's parameters with the owner control function in place
// of the marker function, in the same serialization.
function ownerControlParams(method, params) {
  if (method === "Runtime.evaluate") return { ...params, expression: OWNER_CONTROL_EVALUATE_FUNCTION };
  const serialized = params.arguments[5].value;
  const value = serialized === CONTROL_EVALUATE_FUNCTION
    ? OWNER_CONTROL_EVALUATE_FUNCTION
    : JSON.stringify({ s: OWNER_CONTROL_EVALUATE_FUNCTION });
  const argumentsList = params.arguments.map((argument, index) =>
    index === 5 ? { ...argument, value } : argument);
  return { ...params, arguments: argumentsList };
}

function serializedMarkerFunction(value, expression) {
  if (typeof value !== "string") return false;
  if (value === expression) return true;
  let parsed;
  try {
    parsed = JSON.parse(value);
  } catch {
    return false;
  }
  return plainObject(parsed) && Object.keys(parsed).length === 1 &&
    parsed.s === expression;
}

function targetTabID(value) {
  return plainObject(value) && Number.isInteger(value.tabId) ? value.tabId : undefined;
}

function validTab(tab) {
  return plainObject(tab) && Number.isInteger(tab.id) && Number.isInteger(tab.windowId);
}

function publicTab(tab) {
  return {
    id: tab.id,
    windowId: tab.windowId,
    active: Boolean(tab.active),
    pinned: Boolean(tab.pinned),
    url: typeof tab.url === "string" ? tab.url : "",
    title: typeof tab.title === "string" ? tab.title : "",
    ...(Number.isInteger(tab.openerTabId) ? { openerTabId: tab.openerTabId } : {}),
  };
}

function plainObject(value) {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function resolveChromeMember(chromeAPI, fullMethod) {
  const parts = fullMethod.split(".");
  let object = chromeAPI;
  for (let index = 1; index < parts.length - 1; index++) object = object?.[parts[index]];
  const name = parts.at(-1);
  if (!object?.[name]?.addListener) throw new Error(`Chrome event is unavailable: ${fullMethod}`);
  return { obj: object, name };
}
