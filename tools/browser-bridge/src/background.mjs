// Derived from Microsoft Playwright packages/extension/src/background.ts and
// connectedTabGroup.ts at 260eae31113073927b93c5c7591b5ae039952dd0.
// Apache-2.0.

import {
  BRIDGE_EXTENSION_ID,
  BRIDGE_VERSION,
  NATIVE_HOST_NAME,
  SUPPORTED_PROTOCOL_VERSION,
  boundedClientName,
  exactKeys,
  parseConnectionPageURL,
  parseRelayURL,
} from "./protocol.mjs";
import { RelayConnection } from "./relay-connection.mjs";

const GROUP_TITLE_PREFIX = "SparkClaw task";
const GROUP_COLORS = ["green", "blue", "cyan", "yellow", "purple", "orange"];
const MAX_OWNER_TAB_HISTORY = 16;
const PENDING_CONNECTION_TTL_MS = 6500;
const RELAY_CONNECT_TIMEOUT_MS = 5000;
const OWNED_GROUP_IDS_KEY = "sparkclawTaskGroupIDs";
const OWNED_GROUP_TOKENS_KEY = "sparkclawTaskGroupTokens";
const BACKGROUND_TASK_WINDOW_ID_KEY = "sparkclawBackgroundTaskWindowID";
const OWNERSHIP_TITLE_MARKER = " · sc:";
const OWNERSHIP_TOKEN_PATTERN = /^[0-9a-f]{32}$/u;
// Control swap: a takeover waits until the task has sent no command for
// CONTROL_IDLE_MS (its operation in flight has finished), at most
// CONTROL_SWITCH_CAP_MS. The task's own input passes the page lock for
// INPUT_BYPASS_TAIL_MS after its last Input command.
const CONTROL_IDLE_MS = 400;
const CONTROL_SWITCH_CAP_MS = 30_000;
const INPUT_BYPASS_TAIL_MS = 150;
const ATTENTION_INTERVAL_MS = 1500;
const DEFAULT_ACTION_TITLE = "SparkClaw Browser Bridge";
const CONTROL_LOOK = Object.freeze({
  agent: { badge: "AI", color: "#1a73e8", title: "SparkX 正在使用浏览器 · 点击接管" },
  switching: { badge: "…", color: "#80868b", title: "正在交接控制权…" },
  owner: { badge: "你", color: "#188038", title: "你正在使用浏览器 · 点击交还" },
});
const ATTENTION_COLOR = "#e37400";

export class SparkClawBrowserBridge {
  constructor({
    chromeAPI = chrome,
    WebSocketClass = WebSocket,
    setTimeoutFn = globalThis.setTimeout.bind(globalThis),
    clearTimeoutFn = globalThis.clearTimeout.bind(globalThis),
    pendingConnectionTTLMS = PENDING_CONNECTION_TTL_MS,
    staleCleanupDelays = [1000, 10_000],
  } = {}) {
    this.chrome = chromeAPI;
    this.WebSocketClass = WebSocketClass;
    this.setTimeout = setTimeoutFn;
    this.clearTimeout = clearTimeoutFn;
    this.pendingConnectionTTLMS = pendingConnectionTTLMS;
    this.connections = new Map();
    this.pending = new Map();
    this.connectionPages = new Map();
    this.nextConnectionID = 0;
    this.nativePort = null;
    this.nativeReconnectTimer = null;
    this.staleCleanupQueue = Promise.resolve();
    this.focus = new FocusTracker(chromeAPI);
    this.ownedGroups = new OwnedGroupRegistry(chromeAPI);
    this.controlTabs = new Map();
    this.inputBypass = new Map();
    this.attentionAt = new Map();
    this.chrome.runtime.onMessage.addListener((message, sender, respond) =>
      this.#onMessage(message, sender, respond));
    this.chrome.action.onClicked.addListener(() => {
      void this.chrome.tabs.create({ url: this.chrome.runtime.getURL("status.html"), active: true });
    });
    this.chrome.tabs.onRemoved.addListener((tabId) => {
      this.#clearPending(tabId);
      this.controlTabs.delete(tabId);
      this.inputBypass.delete(tabId);
      this.attentionAt.delete(tabId);
    });
    // A navigation may reset the tab's toolbar look; paint it again.
    this.chrome.tabs.onUpdated.addListener((tabId, changeInfo) => {
      const group = this.controlTabs.get(tabId);
      if (group && changeInfo.status === "loading") void this.#paintControl(tabId, group.control);
    });
    this.chrome.runtime.onStartup.addListener(() => this.#scheduleStaleTaskCleanup(1000));
    for (const delayMS of staleCleanupDelays) this.#scheduleStaleTaskCleanup(delayMS);
    this.#connectNativeHost();
  }

  #onMessage(message, sender, respond) {
    const control = this.#onControlMessage(message, sender, respond);
    if (control !== undefined) return control;
    if (!sender?.tab?.id || !this.#isBridgePage(sender)) {
      respond({ success: false, error: "Bridge page is required" });
      return false;
    }
    switch (message?.type) {
      case "connectionRequested":
        if (!this.#isBridgePage(sender, "connect.html")) {
          respond({ success: false, error: "Task connection page is invalid" });
          return false;
        }
        void this.#requestConnection(message, sender).then(
          () => respond({ success: true }),
          (error) => respond({ success: false, error: safeError(error) }),
        );
        return true;
      case "connectToTask":
        if (!this.#isBridgePage(sender, "connect.html")) {
          respond({ success: false, error: "Task connection page is invalid" });
          return false;
        }
        void this.#connectToTask(message, sender).then(
          () => respond({ success: true }),
          (error) => respond({ success: false, error: safeError(error) }),
        );
        return true;
      case "discardConnectionPage":
        if (!this.#isBridgePage(sender, "connect.html") || !exactKeys(message, ["type"])) {
          respond({ success: false, error: "Task connection page is invalid" });
          return false;
        }
        this.#clearPending(sender.tab.id);
        this.#releaseTab(sender.tab.id);
        respond({ success: true });
        void this.focus.closeTaskTabs([sender.tab.id]).catch(() => this.#scheduleStaleTaskCleanup(1000));
        return false;
      case "getConnectionStatus":
        if (!this.#isBridgePage(sender, "status.html")) {
          respond({ success: false, error: "Status page is required" });
          return false;
        }
        if (!exactKeys(message, ["type"])) {
          respond({ success: false, error: "Invalid request" });
          return false;
        }
        respond({
          success: true,
          connections: [...this.connections].map(([id, group]) => ({
            id,
            clientName: group.clientName,
            connectedTabIds: group.connectedTabIds(),
          })),
        });
        this.#scheduleStaleTaskCleanup(0);
        return false;
      case "disconnect":
        if (!this.#isBridgePage(sender, "status.html")) {
          respond({ success: false, error: "Status page is required" });
          return false;
        }
        if (!exactKeys(message, ["type", "connectionId"]) || !Number.isInteger(message.connectionId)) {
          respond({ success: false, error: "Invalid request" });
          return false;
        }
        this.connections.get(message.connectionId)?.close("Owner disconnected task");
        respond({ success: true });
        return false;
      case "keepalive":
        respond({ success: true });
        return false;
      default:
        respond({ success: false, error: "Unknown request" });
        return false;
    }
  }

  async #requestConnection(message, sender) {
    if (!exactKeys(message, ["type", "mcpRelayUrl"])) throw new Error("Invalid request");
    const tabId = sender.tab.id;
    const relayURL = parseRelayURL(message.mcpRelayUrl);
    // Only a fresh page issued by this worker's native broker may attach. A
    // restored/reloaded connect URL still carries credentials, but is not a
    // new task and must never be adopted from an owner/login window.
    const admission = this.connectionPages.get(sender.url);
    if (!admission || await admission.opened !== tabId || this.connectionPages.get(sender.url) !== admission) {
      throw new Error("Task connection page expired");
    }
    this.connectionPages.delete(sender.url);
    if (admission.timer) this.clearTimeout(admission.timer);
    this.#clearPending(tabId);
    this.#releaseTab(tabId);
    await ungroupTabs(this.chrome, [tabId]);
    this.focus.allowTaskTab(tabId);
    const pending = { relayURL, timer: null };
    this.pending.set(tabId, pending);
    pending.timer = this.setTimeout(() => {
      pending.timer = null;
      if (!this.#clearPending(tabId, pending)) return;
      this.#releaseTab(tabId);
      void this.focus.closeTaskTabs([tabId]).catch(() => this.#scheduleStaleTaskCleanup(1000));
    }, this.pendingConnectionTTLMS);
    await this.focus.restoreAfterConnectionPage(sender.tab);
  }

  async #connectToTask(message, sender) {
    if (!exactKeys(message, ["type"], ["clientName"])) throw new Error("Invalid request");
    const selectorTab = await this.chrome.tabs.get(sender.tab.id);
    if (!this.#isConnectTab(selectorTab)) throw new Error("Task connection page is invalid");
    const pending = this.pending.get(selectorTab.id);
    if (!pending) throw new Error("Pending client connection closed");
    const webSocket = await openRelayConnection(this.WebSocketClass, pending.relayURL, this);
    if (!this.#clearPending(selectorTab.id, pending)) {
      webSocket.close(1000, "Pending client connection closed");
      throw new Error("Pending client connection closed");
    }
    const relay = new RelayConnection({
      webSocket,
      chromeAPI: this.chrome,
      initialTab: selectorTab,
      taskWindowID: selectorTab.windowId,
    });
    this.focus.allowTaskTab(selectorTab.id);
    relay.ontaballowed = (tabId) => this.focus.allowTaskTab(tabId);
    relay.ontabdetached = (tabId) => this.focus.releaseTaskTab(tabId);
    const id = ++this.nextConnectionID;
    const ownershipToken = createOwnershipToken();
    const group = new TaskTabGroup({
      chromeAPI: this.chrome,
      relay,
      initialTab: selectorTab,
      clientName: boundedClientName(message.clientName),
      style: uniqueGroupStyle(message.clientName, [...this.connections.values()], ownershipToken),
      focus: this.focus,
      ownedGroups: this.ownedGroups,
      ownershipToken,
    });
    relay.onhandoff = (tabId) => {
      group.beginHandoff(tabId);
      this.focus.grantHandoff(tabId);
    };
    relay.onhandoffcomplete = async (tabId) => {
      const windowId = await this.focus.focusHandoffWindow(tabId);
      if (Number.isInteger(windowId)) relay.moveTaskWindow(tabId, windowId);
      await group.completeHandoff(tabId);
      this.#focusNativeHandoffWindow();
    };
    group.onclose = () => {
      this.connections.delete(id);
      this.#presentControl(group);
      this.#scheduleStaleTaskCleanup(1000);
    };
    relay.ownerHolds = () => group.control !== "agent";
    relay.oninputcommand = (tabId, open) => this.#inputBypassCommand(tabId, open);
    group.oncontrolchange = () => this.#presentControl(group);
    this.connections.set(id, group);
    this.#presentControl(group);
    relay.attachInitialTab(selectorTab);
    relay.didInitialize();
  }

  #releaseTab(tabId) {
    for (const group of this.connections.values()) group.releaseTab(tabId);
  }

  // Messages of the control swap: the page input lock (content script) and
  // the toolbar popup. Returns undefined for any other message.
  #onControlMessage(message, sender, respond) {
    const type = message?.type;
    if (!["sparkclawInputLockState", "sparkclawInputAttempt", "sparkclawGetControl", "sparkclawSwapControl"].includes(type)) {
      return undefined;
    }
    if (sender?.id !== this.chrome.runtime.id) {
      respond({ success: false });
      return false;
    }
    if (type === "sparkclawInputLockState" || type === "sparkclawInputAttempt") {
      const tabId = sender.tab?.id;
      if (!Number.isInteger(tabId) || !exactKeys(message, ["type"])) {
        respond({ success: false });
        return false;
      }
      if (type === "sparkclawInputAttempt") this.#attention(tabId);
      respond(this.#inputLockMessage(tabId));
      return false;
    }
    if (!this.#isBridgePage(sender, "control.html") || !exactKeys(message, ["type", "tabId"]) ||
        (message.tabId !== null && !Number.isInteger(message.tabId))) {
      respond({ success: false });
      return false;
    }
    const group = this.controlTabs.get(message.tabId);
    if (!group || group.closed) {
      respond({ success: true, state: "none" });
      return false;
    }
    if (type === "sparkclawSwapControl") {
      if (group.control === "agent") void group.takeControl();
      else if (group.control === "owner") group.returnControl();
    }
    respond({ success: true, state: group.control });
    return false;
  }

  // Paints the toolbar of every tab the group holds and pushes the page
  // input lock; tabs that left the group go back to the plain toolbar.
  #presentControl(group) {
    const tabs = new Set(group.closed ? [] : group.connectedTabIds());
    for (const [tabId, holder] of this.controlTabs) {
      if (holder !== group || tabs.has(tabId)) continue;
      this.controlTabs.delete(tabId);
      void this.#paintControl(tabId, null);
      void this.#sendInputLock(tabId);
    }
    for (const tabId of tabs) {
      this.controlTabs.set(tabId, group);
      void this.#paintControl(tabId, group.control);
      void this.#sendInputLock(tabId);
    }
  }

  async #paintControl(tabId, state, color) {
    const action = this.chrome.action;
    const look = CONTROL_LOOK[state];
    try {
      await action.setPopup?.({ tabId, popup: look ? "control.html" : "" });
      await action.setBadgeText?.({ tabId, text: look?.badge ?? "" });
      if (look) await action.setBadgeBackgroundColor?.({ tabId, color: color ?? look.color });
      await action.setTitle?.({ tabId, title: look?.title ?? DEFAULT_ACTION_TITLE });
    } catch {
      // The toolbar is presentation only; the page lock and the relay decide.
    }
  }

  #tabLocked(tabId) {
    const group = this.controlTabs.get(tabId);
    return Boolean(group && !group.closed && group.control !== "owner");
  }

  #inputLockMessage(tabId) {
    const bypass = this.inputBypass.get(tabId);
    return {
      type: "sparkclawInputLock",
      locked: this.#tabLocked(tabId),
      bypass: Boolean(bypass && (bypass.count > 0 || bypass.timer !== null)),
    };
  }

  #sendInputLock(tabId, waitMS = 0) {
    let sent;
    try {
      sent = Promise.resolve(this.chrome.tabs.sendMessage?.(tabId, this.#inputLockMessage(tabId))).catch(() => {});
    } catch {
      sent = Promise.resolve();
    }
    if (!waitMS) return sent;
    return Promise.race([sent, new Promise((resolve) => this.setTimeout(resolve, waitMS))]);
  }

  // Brackets one relayed Input command: the page lets trusted input through
  // from the first command until shortly after the last one.
  async #inputBypassCommand(tabId, open) {
    let entry = this.inputBypass.get(tabId);
    if (!entry) {
      entry = { count: 0, timer: null };
      this.inputBypass.set(tabId, entry);
    }
    if (open) {
      if (entry.timer !== null) {
        this.clearTimeout(entry.timer);
        entry.timer = null;
      }
      entry.count++;
      if (entry.count === 1 && this.#tabLocked(tabId)) await this.#sendInputLock(tabId, 200);
      return;
    }
    entry.count = Math.max(0, entry.count - 1);
    if (entry.count > 0) return;
    entry.timer = this.setTimeout(() => {
      if (this.inputBypass.get(tabId) !== entry || entry.count > 0) return;
      this.inputBypass.delete(tabId);
      void this.#sendInputLock(tabId);
    }, INPUT_BYPASS_TAIL_MS);
  }

  // The owner tried to use a page the task holds: the toolbar badge blinks
  // and the control popup opens to say who uses the browser and offer the swap.
  #attention(tabId) {
    if (!this.#tabLocked(tabId)) return;
    const now = Date.now();
    if (now - (this.attentionAt.get(tabId) ?? 0) < ATTENTION_INTERVAL_MS) return;
    this.attentionAt.set(tabId, now);
    let flashes = 0;
    const flash = () => {
      const group = this.controlTabs.get(tabId);
      if (!group || !this.#tabLocked(tabId)) return;
      const look = CONTROL_LOOK[group.control];
      void Promise.resolve(this.chrome.action.setBadgeBackgroundColor?.({
        tabId, color: flashes % 2 === 0 ? ATTENTION_COLOR : look.color,
      })).catch(() => {});
      if (++flashes < 6) this.setTimeout(flash, 250);
    };
    flash();
    void Promise.resolve(this.chrome.tabs.get(tabId)).then((tab) => {
      if (tab?.active && Number.isInteger(tab.windowId)) return this.chrome.action.openPopup?.({ windowId: tab.windowId });
      return undefined;
    }).catch(() => {});
  }

  #clearPending(tabId, expected) {
    const pending = this.pending.get(tabId);
    if (!pending || (expected && pending !== expected)) return false;
    this.pending.delete(tabId);
    if (pending.timer !== null) this.clearTimeout(pending.timer);
    return true;
  }

  #protectedTaskTabIDs() {
    const tabIDs = new Set(this.pending.keys());
    for (const admission of this.connectionPages.values()) {
      if (Number.isInteger(admission.tabID)) tabIDs.add(admission.tabID);
    }
    for (const group of this.connections.values()) {
      for (const tabId of group.connectedTabIds()) tabIDs.add(tabId);
    }
    return tabIDs;
  }

  #scheduleStaleTaskCleanup(delayMS, retries = 2) {
    const timer = this.setTimeout(() => {
      void this.#cleanupStaleTaskTabs().catch(() => {
        if (retries > 0) this.#scheduleStaleTaskCleanup(10_000, retries - 1);
      });
    }, delayMS);
    timer?.unref?.();
  }

  #cleanupStaleTaskTabs() {
    const cleanup = this.staleCleanupQueue.then(() => cleanupStaleTaskTabs(
      this.chrome,
      this.focus,
      this.ownedGroups,
      () => this.#protectedTaskTabIDs(),
      tab => this.connectionPages.has(tab.url) || this.connectionPages.has(tab.pendingUrl),
    ));
    this.staleCleanupQueue = cleanup.catch(() => {});
    return cleanup;
  }

  #connectNativeHost() {
    if (typeof this.chrome.runtime.connectNative !== "function" || this.nativePort) return;
    let port;
    try {
      port = this.chrome.runtime.connectNative(NATIVE_HOST_NAME);
    } catch {
      this.#scheduleNativeReconnect();
      return;
    }
    this.nativePort = port;
    port.postMessage({
      type: "bridgeReady",
      extension_id: BRIDGE_EXTENSION_ID,
      version: BRIDGE_VERSION,
      protocol_version: SUPPORTED_PROTOCOL_VERSION,
    });
    port.onMessage.addListener((message) => void this.#onNativeMessage(port, message));
    port.onDisconnect.addListener(() => {
      if (this.nativePort === port) this.nativePort = null;
      this.#scheduleNativeReconnect();
    });
  }

  #scheduleNativeReconnect() {
    if (this.nativeReconnectTimer !== null) return;
    this.nativeReconnectTimer = this.setTimeout(() => {
      this.nativeReconnectTimer = null;
      this.#connectNativeHost();
    }, 1000);
  }

  async #onNativeMessage(port, message) {
    if (exactKeys(message, ["type", "id"]) && message.type === "taskStatus" &&
        Number.isSafeInteger(message.id) && message.id > 0) {
      try {
        const tabs = await this.chrome.tabs.query({});
        const groups = await this.ownedGroups.ownership();
        const ownedGroupIDs = new Set((await this.chrome.tabGroups.query({}))
          .filter(group => groups.groupIDs.has(group.id) || groups.tokens.has(ownershipTokenFromTitle(group.title)))
          .map(group => group.id));
        const active = this.#protectedTaskTabIDs();
        const windows = [];
        for (const windowID of new Set(tabs.map(tab => tab.windowId))) {
          const window = await this.chrome.windows.get(windowID);
          const members = tabs.filter(tab => tab.windowId === windowID);
          windows.push({
            window_id: windowID,
            focused: window.focused === true,
            task_tabs: members.filter(tab => active.has(tab.id)).length,
            stale_task_tabs: members.filter(tab => !active.has(tab.id) && ownedGroupIDs.has(tab.groupId)).length,
            other_tabs: members.filter(tab => !active.has(tab.id) && !ownedGroupIDs.has(tab.groupId)).length,
          });
        }
        port.postMessage({ type: "taskStatusResult", id: message.id, windows });
      } catch {
        port.postMessage({ type: "taskStatusResult", id: message.id, windows: null });
      }
      return;
    }
    if (!exactKeys(message, ["type", "id", "url"]) || message.type !== "openConnection" ||
        !Number.isSafeInteger(message.id) || message.id < 1) {
      return;
    }
    let success = false;
    try {
      const url = parseConnectionPageURL(message.url);
      // Reconcile durable ownership before adding another task page. A browser
      // restart may preserve groups while assigning them new numeric IDs.
      await this.#cleanupStaleTaskTabs();
      if (this.connectionPages.has(url)) throw new Error("Connection page already pending");
      const admission = {};
      this.connectionPages.set(url, admission);
      admission.opened = this.focus.openBackgroundConnectionPage(url);
      try {
        admission.tabID = await admission.opened;
        if (this.connectionPages.get(url) === admission) {
          admission.timer = this.setTimeout(() => {
            if (this.connectionPages.get(url) !== admission) return;
            this.connectionPages.delete(url);
            void this.focus.closeTaskTabs([admission.tabID]).catch(() => this.#scheduleStaleTaskCleanup(1000));
          }, this.pendingConnectionTTLMS);
          admission.timer?.unref?.();
        }
      } catch (error) {
        if (this.connectionPages.get(url) === admission) this.connectionPages.delete(url);
        throw error;
      }
      success = true;
    } catch {
      // The native host receives only a fixed result; connection details remain in-browser.
    }
    if (this.nativePort === port) {
      port.postMessage({ type: "openConnectionResult", id: message.id, success });
    }
  }

  #focusNativeHandoffWindow() {
    if (!this.nativePort) return;
    try {
      this.nativePort.postMessage({ type: "focusHandoff" });
    } catch {
      // Browser focus remains best-effort after the in-browser handoff completes.
    }
  }

  #isBridgePage(sender, expectedPath = "") {
    if (sender.id !== this.chrome.runtime.id || typeof sender.url !== "string") return false;
    try {
      const url = new URL(sender.url);
      return url.protocol === "chrome-extension:" && url.hostname === this.chrome.runtime.id &&
        (!expectedPath || url.pathname === `/${expectedPath}`);
    } catch {
      return false;
    }
  }

  #isConnectTab(tab) {
    return typeof tab?.url === "string" &&
      tab.url.startsWith(`chrome-extension://${this.chrome.runtime.id}/connect.html?`);
  }
}

export class TaskTabGroup {
  constructor({
    chromeAPI,
    relay,
    initialTab,
    clientName,
    style,
    focus,
    ownedGroups = new OwnedGroupRegistry(chromeAPI),
    ownershipToken = createOwnershipToken(),
    sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
  }) {
    this.chrome = chromeAPI;
    this.relay = relay;
    this.clientName = clientName;
    this.ownershipToken = ownershipToken;
    this.style = withOwnershipToken(style, ownershipToken);
    this.focus = focus;
    this.ownedGroups = ownedGroups;
    this.groupID = null;
    this.groupingQueue = Promise.resolve();
    this.groupingTabs = new Set();
    this.groupChanges = new Map();
    this.closed = false;
    this.createdGroupIDs = new Set();
    this.ownedTabs = new Set([initialTab.id]);
    this.handoffTabs = new Set();
    this.onclose = null;
    // Who uses the task's pages: the task ("agent"), the owner ("owner"), or
    // a takeover waiting for the task's operation in flight ("switching").
    this.control = "agent";
    this.oncontrolchange = null;
    this.sleep = sleep;
    this.onUpdated = (tabId, changeInfo) => {
      if (changeInfo.groupId !== undefined) void this.#groupChanged(tabId, changeInfo.groupId);
    };
    this.onRemoved = (tabId) => this.ownedTabs.delete(tabId);
    this.chrome.tabs.onUpdated.addListener(this.onUpdated);
    this.chrome.tabs.onRemoved.addListener(this.onRemoved);
    const relayTabAllowed = this.relay.ontaballowed;
    this.relay.ontaballowed = (tabId) => {
      if (this.closed) return;
      relayTabAllowed?.(tabId);
      this.ownedTabs.add(tabId);
      if (this.control === "owner") this.focus.holdForOwner(tabId);
      this.oncontrolchange?.();
    };
    this.relay.ontabattached = (tabId) => {
      if (this.closed) return;
      this.ownedTabs.add(tabId);
      void this.#addToGroup(tabId);
      this.oncontrolchange?.();
    };
    this.relay.ontabkept = (tabId) => this.#keepForOwner([tabId]);
    this.relay.onclose = () => this.#closed();
  }

  connectedTabIds() {
    return [...new Set([...this.relay.connectedTabIds(), ...this.ownedTabs])];
  }

  releaseTab(tabId) {
    this.ownedTabs.delete(tabId);
    this.focus.releaseTaskTab(tabId);
    this.relay.releaseTab(tabId);
  }

  close(reason) {
    this.relay.close(reason);
  }

  // The owner takes the task's pages: new task operations are refused at
  // once (the relay refuses the Controller's control marker), the operation
  // in flight finishes, then the pages unlock as they are.
  async takeControl(idleMS = CONTROL_IDLE_MS, capMS = CONTROL_SWITCH_CAP_MS) {
    if (this.closed || this.control !== "agent") return this.control;
    this.control = "switching";
    this.oncontrolchange?.();
    const deadline = Date.now() + capMS;
    while (!this.closed && this.control === "switching" && this.relay.idleMS() < idleMS && Date.now() < deadline) {
      await this.sleep(100);
    }
    if (this.closed || this.control !== "switching") return this.control;
    this.control = "owner";
    for (const tabId of this.connectedTabIds()) this.focus.holdForOwner(tabId);
    this.oncontrolchange?.();
    return this.control;
  }

  // The owner hands the pages back: they lock again and the task's next
  // operation runs.
  returnControl() {
    if (this.closed || this.control !== "owner") return this.control;
    this.control = "agent";
    for (const tabId of this.connectedTabIds()) this.focus.releaseOwnerHold(tabId);
    this.oncontrolchange?.();
    return this.control;
  }

  // Pages the owner holds stay open when the task lets them go: they leave
  // the task's group and become the owner's own tabs.
  #keepForOwner(tabIds) {
    for (const tabId of tabIds) {
      this.ownedTabs.delete(tabId);
      this.focus.releaseTaskTab(tabId);
    }
    void ungroupTabs(this.chrome, tabIds).catch(() => {});
    this.oncontrolchange?.();
  }

  beginHandoff(tabId) {
    if (this.ownedTabs.has(tabId)) this.handoffTabs.add(tabId);
  }

  async completeHandoff(tabId) {
    if (!this.handoffTabs.has(tabId) || !this.ownedTabs.has(tabId)) return;
    try {
      await this.#addToGroup(tabId, true);
    } finally {
      this.handoffTabs.delete(tabId);
    }
  }

  #addToGroup(tabId, createGroup = false) {
    // Chrome can emit groupId changes before tabs.group resolves. Serialize
    // creation and reconcile those events only after the assigned ID is known.
    const pending = this.groupingQueue.then(() => this.#groupTab(tabId, createGroup));
    this.groupingQueue = pending.catch(() => {});
    return this.groupingQueue;
  }

  async #groupTab(tabId, createGroup) {
    if (this.closed || !this.ownedTabs.has(tabId)) return;
    this.groupingTabs.add(tabId);
    try {
      let assignedGroup;
      if (this.groupID === null || createGroup) {
        const tab = await this.chrome.tabs.get(tabId);
        if (!Number.isInteger(tab?.windowId) || this.closed || !this.ownedTabs.has(tabId)) return;
        // Chrome defaults a new group to the current (often owner) window and
        // moves its tabs there. Group presentation must never move a task.
        assignedGroup = await this.chrome.tabs.group({ tabIds: [tabId], createProperties: { windowId: tab.windowId } });
        this.groupID = assignedGroup;
        this.createdGroupIDs.add(assignedGroup);
        await this.ownedGroups.add(assignedGroup, this.ownershipToken);
        if (!this.closed) await this.chrome.tabGroups.update(assignedGroup, this.style);
      } else {
        assignedGroup = this.groupID;
        await this.chrome.tabs.group({ groupId: assignedGroup, tabIds: [tabId] });
      }
      // Explicit owner release can race a pending Chrome grouping operation.
      // Remove our presentation only if the tab still occupies that exact group.
      if (!this.ownedTabs.has(tabId)) {
        const tab = await this.chrome.tabs.get(tabId).catch(() => null);
        if (tab?.groupId === assignedGroup) await ungroupTabs(this.chrome, [tabId]);
        this.groupChanges.delete(tabId);
      }
    } catch {
      // Grouping is presentation-only; task authorization remains in RelayConnection.
    } finally {
      this.groupingTabs.delete(tabId);
      const observed = this.groupChanges.get(tabId);
      this.groupChanges.delete(tabId);
      if (observed !== undefined) await this.#groupChanged(tabId, observed);
    }
  }

  async #groupChanged(tabId, groupId) {
    if (this.groupingTabs.has(tabId)) {
      this.groupChanges.set(tabId, groupId);
      return;
    }
    if (this.groupID === null) return;
    if (this.handoffTabs.has(tabId)) return;
    if (groupId === this.groupID && !this.ownedTabs.has(tabId)) {
      await ungroupTabs(this.chrome, [tabId]);
      return;
    }
    if (groupId !== this.groupID && this.ownedTabs.has(tabId)) this.releaseTab(tabId);
  }

  #closed() {
    if (this.closed) return this.cleanupPromise;
    this.closed = true;
    this.cleanupPromise = (async () => {
      // Include IDs returned by a Chrome grouping call that was already in flight.
      await this.groupingQueue;
      const tabs = [...this.ownedTabs];
      const groupIDs = [...this.createdGroupIDs];
      try {
        if (tabs.length && this.control === "owner") this.#keepForOwner(tabs);
        else if (tabs.length) await this.focus.closeTaskTabs(tabs, tabId => this.ownedTabs.has(tabId));
        await this.ownedGroups.remove(groupIDs, [this.ownershipToken]);
      } catch {
        // Keep persisted group ownership so the stale-task sweep can retry.
      } finally {
        this.chrome.tabs.onUpdated.removeListener(this.onUpdated);
        this.chrome.tabs.onRemoved.removeListener(this.onRemoved);
        this.ownedTabs.clear();
        this.handoffTabs.clear();
        this.createdGroupIDs.clear();
        this.groupChanges.clear();
        this.onclose?.();
      }
    })();
    return this.cleanupPromise;
  }
}

// Records both current-session group IDs and durable random title tokens. The
// token lets cleanup recognize a restored group after Chrome assigns it a new
// numeric ID, without trusting a human-readable title alone.
export class OwnedGroupRegistry {
  constructor(chromeAPI) {
    this.sessionStorage = chromeAPI.storage?.session ?? null;
    this.localStorage = chromeAPI.storage?.local ?? null;
    this.queue = Promise.resolve();
  }

  list() {
    return this.#serialized(async () => this.#readIDs());
  }

  listTokens() {
    return this.#serialized(async () => this.#readTokens());
  }

  ownership() {
    return this.#serialized(async () => ({
      groupIDs: await this.#readIDs(),
      tokens: await this.#readTokens(),
    }));
  }

  add(groupID, token) {
    return this.#serialized(async () => {
      const groupIDs = await this.#readIDs();
      const tokens = await this.#readTokens();
      groupIDs.add(groupID);
      if (OWNERSHIP_TOKEN_PATTERN.test(token ?? "")) tokens.add(token);
      // Persist the durable proof first. If the worker stops between writes,
      // title-token recovery remains possible after a browser restart.
      await this.#writeTokens(tokens);
      await this.#writeIDs(groupIDs);
      return groupIDs;
    });
  }

  remove(groupIDs, ownershipTokens = []) {
    return this.#serialized(async () => {
      const ids = await this.#readIDs();
      const tokens = await this.#readTokens();
      for (const groupID of groupIDs) ids.delete(groupID);
      for (const token of ownershipTokens) tokens.delete(token);
      await this.#writeIDs(ids);
      await this.#writeTokens(tokens);
      return ids;
    });
  }

  #serialized(operation) {
    const result = this.queue.then(operation);
    this.queue = result.catch(() => {});
    return result;
  }

  async #readIDs() {
    if (!this.sessionStorage) return new Set();
    const stored = await this.sessionStorage.get(OWNED_GROUP_IDS_KEY).catch(() => ({}));
    const ids = stored?.[OWNED_GROUP_IDS_KEY];
    return new Set(Array.isArray(ids) ? ids.filter(Number.isInteger) : []);
  }

  async #readTokens() {
    if (!this.localStorage) return new Set();
    const stored = await this.localStorage.get(OWNED_GROUP_TOKENS_KEY).catch(() => ({}));
    const tokens = stored?.[OWNED_GROUP_TOKENS_KEY];
    return new Set(Array.isArray(tokens) ? tokens.filter(token => OWNERSHIP_TOKEN_PATTERN.test(token)) : []);
  }

  async #writeIDs(ids) {
    if (this.sessionStorage) {
      await this.sessionStorage.set({ [OWNED_GROUP_IDS_KEY]: [...ids] }).catch(() => {});
    }
  }

  async #writeTokens(tokens) {
    if (this.localStorage) {
      await this.localStorage.set({ [OWNED_GROUP_TOKENS_KEY]: [...tokens] }).catch(() => {});
    }
  }
}

export class FocusTracker {
  constructor(chromeAPI) {
    this.chrome = chromeAPI;
    this.sessionStorage = chromeAPI.storage?.session ?? null;
    this.ownerActiveTabs = new Map();
    this.taskTabs = new Set();
    this.releasedTaskTabs = new Set();
    this.handoffGrants = new Set();
    this.handoffWindows = new Map();
    this.ownerHeldTabs = new Set();
    this.backgroundTaskWindowID = null;
    this.backgroundWindowStorageQueue = Promise.resolve();
    this.backgroundOpenQueue = Promise.resolve();
    this.chrome.tabs.onActivated.addListener(({ tabId, windowId }) => {
      if (this.taskTabs.has(tabId)) {
        // The owner may stay on a task page they took over.
        if (this.ownerHeldTabs.has(tabId)) return;
        if (!this.handoffGrants.delete(tabId)) void this.#restoreWhenReady(windowId, tabId);
        return;
      }
      void this.chrome.tabs.get(tabId).then((tab) => {
        if (this.taskTabs.has(tabId) || this.#isBridgeURL(tab.url)) {
          this.#forgetTab(tabId, windowId);
          if (this.#isConnectionURL(tab.url)) void this.#restoreWhenReady(windowId, tabId);
          return;
        }
        this.#rememberOwnerTab(windowId, tabId);
      }).catch(() => this.#forgetTab(tabId, windowId));
    });
    this.chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
      const url = changeInfo.url ?? tab?.url;
      if (!this.#isBridgeURL(url)) {
        if (tab?.active && !this.taskTabs.has(tabId)) this.#rememberOwnerTab(tab.windowId, tabId);
        return;
      }
      this.#forgetTab(tabId, tab?.windowId);
      if (tab?.active && this.#isConnectionURL(url)) {
        this.allowTaskTab(tabId);
        void this.#restoreWhenReady(tab.windowId, tabId);
      }
    });
    this.chrome.tabs.onRemoved.addListener((tabId) => {
      this.releaseTaskTab(tabId);
      this.releasedTaskTabs.delete(tabId);
      this.#forgetTab(tabId);
    });
    this.chrome.windows.onRemoved.addListener((windowId) => {
      if (this.backgroundTaskWindowID === windowId) {
        this.backgroundTaskWindowID = null;
        void this.#persistBackgroundTaskWindowID(null);
      }
    });
    this.ready = this.#seed();
  }

  allowTaskTab(tabId) {
    if (Number.isInteger(tabId)) {
      this.taskTabs.add(tabId);
      this.releasedTaskTabs.delete(tabId);
      this.#forgetTab(tabId);
    }
  }

  holdForOwner(tabId) {
    if (this.taskTabs.has(tabId)) this.ownerHeldTabs.add(tabId);
  }

  releaseOwnerHold(tabId) {
    this.ownerHeldTabs.delete(tabId);
  }

  releaseTaskTab(tabId) {
    this.ownerHeldTabs.delete(tabId);
    this.taskTabs.delete(tabId);
    if (Number.isInteger(tabId)) this.releasedTaskTabs.add(tabId);
    this.handoffGrants.delete(tabId);
    this.handoffWindows.delete(tabId);
  }

  grantHandoff(tabId) {
    if (this.taskTabs.has(tabId)) this.handoffGrants.add(tabId);
  }

  openBackgroundConnectionPage(url) {
    const opened = this.backgroundOpenQueue.then(() => this.#openBackgroundConnectionPage(url));
    this.backgroundOpenQueue = opened.catch(() => {});
    return opened;
  }

  async #openBackgroundConnectionPage(url) {
    await this.ready;
    const existingWindowID = await this.#reusableBackgroundTaskWindowID();
    if (Number.isInteger(existingWindowID)) {
      const tab = await this.chrome.tabs.create({
        url,
        active: false,
        pinned: false,
        windowId: existingWindowID,
      });
      if (!Number.isInteger(tab?.id) || tab.windowId !== existingWindowID) {
        throw new Error("Background connection tab creation failed");
      }
      this.allowTaskTab(tab.id);
      return tab.id;
    }

    const taskWindow = await this.chrome.windows.create({
      focused: false,
      type: "normal",
    });
    if (!Number.isInteger(taskWindow?.id)) throw new Error("Background task window creation failed");
    this.backgroundTaskWindowID = taskWindow.id;
    await this.#persistBackgroundTaskWindowID(taskWindow.id);
    let tab = null;
    try {
      // Open the window first, then create the task tab inside that exact
      // window. Some Chromium builds reject an extension URL passed directly
      // to windows.create even though tabs.create accepts the same URL.
      tab = await this.chrome.tabs.create({
        url,
        // Keep the first connection page backgrounded too. Chromium may
        // foreground a newly created window when its first tab is explicitly
        // activated, even when windows.create({ focused: false }) was used.
        // The placeholder is removed below; the connection tab then remains
        // the active tab inside the still-unfocused task window.
        active: false,
        pinned: false,
        windowId: taskWindow.id,
      });
      if (!Number.isInteger(tab?.id) || tab.windowId !== taskWindow.id) {
        throw new Error("Background connection tab creation failed");
      }
      this.allowTaskTab(tab.id);
      const windowTabs = await this.chrome.tabs.query({ windowId: taskWindow.id });
      const placeholderIDs = windowTabs
        .map((candidate) => candidate.id)
        .filter((tabId) => Number.isInteger(tabId) && tabId !== tab.id);
      if (placeholderIDs.length > 0) await this.chrome.tabs.remove(placeholderIDs);
      return tab.id;
    } catch (error) {
      if (Number.isInteger(tab?.id)) this.releaseTaskTab(tab.id);
      if (this.backgroundTaskWindowID === taskWindow.id) this.backgroundTaskWindowID = null;
      await this.#persistBackgroundTaskWindowID(null);
      await this.chrome.windows.remove(taskWindow.id).catch(() => {});
      throw error;
    }
  }

  async #reusableBackgroundTaskWindowID() {
    let windowId = this.backgroundTaskWindowID;
    if (!Number.isInteger(windowId) && this.sessionStorage) {
      await this.backgroundWindowStorageQueue;
      const stored = await this.sessionStorage.get(BACKGROUND_TASK_WINDOW_ID_KEY).catch(() => ({}));
      if (Number.isInteger(stored?.[BACKGROUND_TASK_WINDOW_ID_KEY])) {
        windowId = stored[BACKGROUND_TASK_WINDOW_ID_KEY];
        this.backgroundTaskWindowID = windowId;
      }
    }
    if (!Number.isInteger(windowId)) return null;
    const taskWindow = await this.chrome.windows.get(windowId).catch(() => null);
    if (!taskWindow || taskWindow.id !== windowId) {
      this.backgroundTaskWindowID = null;
      await this.#persistBackgroundTaskWindowID(null);
      return null;
    }
    const tabs = await this.chrome.tabs.query({ windowId });
    // A login handoff or personal tab turns this into an owner window. One
    // remaining task is not proof that the entire window is still dedicated.
    if (tabs.length === 0 || !tabs.every((tab) =>
      Number.isInteger(tab.id) && !this.releasedTaskTabs.has(tab.id) &&
      !this.handoffWindows.has(tab.id) &&
      (this.taskTabs.has(tab.id) || this.#isConnectionURL(tab.url) || this.#isConnectionURL(tab.pendingUrl)))) {
      this.backgroundTaskWindowID = null;
      await this.#persistBackgroundTaskWindowID(null);
      return null;
    }
    return windowId;
  }

  async #persistBackgroundTaskWindowID(windowId) {
    if (!this.sessionStorage) return;
    const storedWindowID = Number.isInteger(windowId) ? windowId : null;
    const persisted = this.backgroundWindowStorageQueue.then(() => this.sessionStorage.set({
      [BACKGROUND_TASK_WINDOW_ID_KEY]: storedWindowID,
    }).catch(() => {}));
    this.backgroundWindowStorageQueue = persisted.catch(() => {});
    await persisted;
  }

  async focusHandoffWindow(tabId) {
    if (!this.taskTabs.has(tabId)) return null;
    const tab = await this.chrome.tabs.get(tabId).catch(() => null);
    if (!tab || !Number.isInteger(tab.windowId)) return null;
    const handoffWindowID = this.handoffWindows.get(tabId);
    if (handoffWindowID !== tab.windowId) {
      this.handoffGrants.add(tabId);
      try {
        await this.chrome.tabs.ungroup([tabId]);
        const handoffWindow = await this.chrome.windows.create({
          tabId,
          focused: true,
          type: "normal",
        });
        if (!Number.isInteger(handoffWindow?.id)) throw new Error("Task handoff window was not created");
        this.handoffWindows.set(tabId, handoffWindow.id);
        return handoffWindow.id;
      } finally {
        this.handoffGrants.delete(tabId);
      }
    }
    if (!tab.active) {
      this.handoffGrants.add(tabId);
      await this.chrome.tabs.update(tabId, { active: true }).catch(() => {});
    }
    this.handoffGrants.delete(tabId);
    await this.chrome.windows.update(tab.windowId, { focused: true }).catch(() => {});
    return tab.windowId;
  }

  async restoreAfterConnectionPage(connectTab) {
    this.allowTaskTab(connectTab.id);
    // Restore only the owner tab; background connections must preserve OS window focus.
    await this.#restoreWhenReady(connectTab.windowId, connectTab.id);
  }

  async closeTaskTabs(tabIds, canClose = () => true) {
    const ids = [...new Set(tabIds.filter(Number.isInteger))];
    if (ids.length === 0) return [];
    for (const tabId of ids) this.allowTaskTab(tabId);
    await this.ready;
    const tabs = await Promise.all(ids.map((tabId) => this.chrome.tabs.get(tabId).catch(() => null)));
    const taskWindows = new Set(tabs.filter((tab) => Number.isInteger(tab?.windowId)).map((tab) => tab.windowId));
    for (const windowId of taskWindows) await this.#restoreOwnerTab(windowId);
    // A connection may become active while Chrome's asynchronous queries or
    // focus restoration are pending. Check ownership again at the actual close.
    const closing = ids.filter(canClose);
    await closeTaskTabs(this.chrome, closing);
    for (const windowId of taskWindows) await this.#restoreOwnerTab(windowId);
    for (const tabId of closing) this.releaseTaskTab(tabId);
    return closing;
  }

  async #restoreOwnerTab(windowId, excludedTabId) {
    const history = [...(this.ownerActiveTabs.get(windowId) ?? [])].reverse();
    for (const tabId of history) {
      if (tabId === excludedTabId || this.taskTabs.has(tabId)) continue;
      const tab = await this.chrome.tabs.get(tabId).catch(() => null);
      if (!tab || tab.windowId !== windowId || this.#isBridgeURL(tab.url)) {
        this.#forgetTab(tabId, windowId);
        continue;
      }
      await this.chrome.tabs.update(tabId, { active: true }).catch(() => {});
      this.#rememberOwnerTab(windowId, tabId);
      return;
    }
  }

  async #restoreWhenReady(windowId, excludedTabId) {
    await this.ready;
    await this.#restoreOwnerTab(windowId, excludedTabId);
  }

  async #seed() {
    const tabs = await this.chrome.tabs.query({}).catch(() => []);
    tabs.sort((left, right) => (left.lastAccessed ?? 0) - (right.lastAccessed ?? 0));
    for (const tab of tabs) {
      if (Number.isInteger(tab.id) && Number.isInteger(tab.windowId) && !this.#isBridgeURL(tab.url)) {
        this.#rememberOwnerTab(tab.windowId, tab.id);
      }
    }
  }

  #isBridgeURL(url) {
    return typeof url === "string" && url.startsWith(`chrome-extension://${this.chrome.runtime.id}/`);
  }

  #isConnectionURL(url) {
    return typeof url === "string" &&
      url.startsWith(`chrome-extension://${this.chrome.runtime.id}/connect.html?`);
  }

  #rememberOwnerTab(windowId, tabId) {
    if (!Number.isInteger(windowId) || !Number.isInteger(tabId)) return;
    const history = (this.ownerActiveTabs.get(windowId) ?? []).filter((candidate) => candidate !== tabId);
    history.push(tabId);
    this.ownerActiveTabs.set(windowId, history.slice(-MAX_OWNER_TAB_HISTORY));
  }

  #forgetTab(tabId, onlyWindowId) {
    for (const [windowId, history] of this.ownerActiveTabs) {
      if (onlyWindowId !== undefined && windowId !== onlyWindowId) continue;
      const remaining = history.filter((candidate) => candidate !== tabId);
      if (remaining.length) this.ownerActiveTabs.set(windowId, remaining);
      else this.ownerActiveTabs.delete(windowId);
    }
  }
}

// Opens the relay WebSocket and settles once it is open. A socket that times
// out or errors is closed here so a failed attempt never leaves a half-open
// connection behind; the timers come from the Bridge so tests can drive them.
async function openRelayConnection(WebSocketClass, relayURL, timers) {
  const socket = new WebSocketClass(relayURL);
  await new Promise((resolve, reject) => {
    const fail = (message) => {
      timers.clearTimeout(timer);
      socket.onopen = null;
      socket.onerror = null;
      try {
        socket.close(1000, message);
      } catch {
        // A socket that already failed may refuse close(); nothing is left open.
      }
      reject(new Error(message));
    };
    const timer = timers.setTimeout(() => fail("Relay connection timeout"), RELAY_CONNECT_TIMEOUT_MS);
    socket.onopen = () => {
      timers.clearTimeout(timer);
      resolve();
    };
    socket.onerror = () => fail("Relay connection failed");
  });
  return socket;
}

export async function cleanupStaleTaskTabs(chromeAPI, focus, ownedGroups, protectedTabIDs = new Set(), protectedConnection = () => false) {
  const protectedNow = () => typeof protectedTabIDs === "function" ? protectedTabIDs() : protectedTabIDs;
  const staleTabIDs = new Set();
  const { groupIDs: ownedGroupIDs, tokens: ownedTokens } = await ownedGroups.ownership();
  const groups = await chromeAPI.tabGroups.query({});
  const staleGroups = new Map();
  const groupsByToken = new Map();
  for (const group of groups) {
    const token = ownershipTokenFromTitle(group.title);
    if (token && ownedTokens.has(token)) {
      const matching = groupsByToken.get(token) ?? [];
      matching.push(group.id);
      groupsByToken.set(token, matching);
    }
    if (!ownedGroupIDs.has(group.id) && !(token && ownedTokens.has(token))) continue;
    const tabs = await chromeAPI.tabs.query({ groupId: group.id });
    const tabIDs = tabs.map((tab) => tab.id).filter(Number.isInteger);
    if (tabIDs.some((tabId) => protectedNow().has(tabId))) continue;
    for (const tabId of tabIDs) staleTabIDs.add(tabId);
    staleGroups.set(group.id, tabIDs);
  }
  const tabs = await chromeAPI.tabs.query({});
  const connectionPrefix = `chrome-extension://${chromeAPI.runtime.id}/connect.html?`;
  for (const tab of tabs) {
    if (Number.isInteger(tab.id) && typeof tab.url === "string" && tab.url.startsWith(connectionPrefix) && !protectedConnection(tab)) {
      staleTabIDs.add(tab.id);
    }
  }
  const closed = new Set(await focus.closeTaskTabs([...staleTabIDs], tabId => !protectedNow().has(tabId)));
  const liveGroupIDs = new Set(groups.map((group) => group.id));
  const removableGroupIDs = [...ownedGroupIDs].filter((groupID) =>
    !liveGroupIDs.has(groupID) || staleGroups.has(groupID) && staleGroups.get(groupID).every(tabId => closed.has(tabId)));
  const removableTokens = [...ownedTokens].filter((token) => {
    const matchingGroupIDs = groupsByToken.get(token) ?? [];
    // Keep unmatched durable tokens: browser-session restoration may publish
    // groups after an early extension startup sweep has already inventoried.
    return matchingGroupIDs.length > 0 && matchingGroupIDs.every((groupID) =>
      staleGroups.has(groupID) && staleGroups.get(groupID).every(tabId => closed.has(tabId)));
  });
  await ownedGroups.remove(removableGroupIDs, removableTokens);
}

async function ungroupTabs(chromeAPI, tabIds) {
  if (tabIds.length === 0) return;
  await chromeAPI.tabs.ungroup(tabIds).catch(() => {});
}

async function closeTaskTabs(chromeAPI, tabIds) {
  if (tabIds.length === 0) return;
  // Removal also removes empty groups. Ungrouping first would erase ownership
  // evidence if removal fails, leaving an ordinary-looking orphan mailbox tab.
  try {
    await chromeAPI.tabs.remove(tabIds);
  } catch (error) {
    const remaining = await Promise.all(tabIds.map(tabId => chromeAPI.tabs.get(tabId).catch(() => null)));
    if (remaining.some(Boolean)) throw error;
  }
}

function uniqueGroupStyle(clientName, groups, ownershipToken) {
  const base = `${GROUP_TITLE_PREFIX} · ${boundedClientName(clientName)}`;
  const titles = new Set(groups.map((group) => withoutOwnershipToken(group.style.title)));
  let title = base;
  for (let index = 2; titles.has(title); index++) title = `${base} (${index})`;
  const usedColors = new Set(groups.map((group) => group.style.color));
  return withOwnershipToken(
    { title, color: GROUP_COLORS.find((color) => !usedColors.has(color)) ?? GROUP_COLORS[0] },
    ownershipToken,
  );
}

function createOwnershipToken() {
  const bytes = new Uint8Array(16);
  globalThis.crypto.getRandomValues(bytes);
  return [...bytes].map(byte => byte.toString(16).padStart(2, "0")).join("");
}

function withOwnershipToken(style, ownershipToken) {
  if (!OWNERSHIP_TOKEN_PATTERN.test(ownershipToken)) throw new Error("Invalid task group ownership token");
  return { ...style, title: `${withoutOwnershipToken(style.title)}${OWNERSHIP_TITLE_MARKER}${ownershipToken}` };
}

function ownershipTokenFromTitle(title) {
  if (typeof title !== "string") return null;
  const markerIndex = title.lastIndexOf(OWNERSHIP_TITLE_MARKER);
  if (markerIndex < 0) return null;
  const token = title.slice(markerIndex + OWNERSHIP_TITLE_MARKER.length);
  return OWNERSHIP_TOKEN_PATTERN.test(token) ? token : null;
}

function withoutOwnershipToken(title) {
  const token = ownershipTokenFromTitle(title);
  return token ? title.slice(0, -(OWNERSHIP_TITLE_MARKER.length + token.length)) : title;
}

function safeError(error) {
  if (!(error instanceof Error)) return "Bridge request failed";
  return ["Invalid request", "Task connection page is invalid", "Pending client connection closed"]
    .includes(error.message) ? error.message : "Bridge request failed";
}
