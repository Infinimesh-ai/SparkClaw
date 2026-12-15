import crypto from "node:crypto";
import { MCDSession } from "./mcd/session.mjs";
import { MCDHost, MCD_HOST_OPERATIONS } from './mcd/host.mjs';
import { callMCDHelper } from "./mcd/helper.mjs";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

import {
  app,
  BrowserWindow,
  clipboard,
  dialog,
  ipcMain,
  Menu,
  net as electronNet,
  powerMonitor,
  protocol,
  safeStorage,
  screen,
  session,
  shell,
  WebContentsView,
} from "electron";

import { ElectronAdapterServer } from "../browser/adapter-server.mjs";
import { ManagedScriptHost } from "../browser/managed-script-host.mjs";
import { PageRegistry } from "../browser/page-registry.mjs";
import { BrowserControllerForwarder } from "../browser/controller-forwarder.mjs";
import { ClientControllerRuntime } from "../browser/controller-runtime.mjs";
import { adapterSecretPath, adapterSocketPath } from "../browser/protocol.mjs";
import { BrowserPresentation } from "./presentation.mjs";
import { DesktopCapability, isDesktopSessionAuthorized } from "./desktop-capability.mjs";
import { authorizeWorkbenchSender } from "./workbench-sender.mjs";
import { LinkAuth } from "./link-auth.mjs";
import { LinkConversations } from "./link-conversations.mjs";
import { operationTransport } from "./backend-transport.mjs";
import os from "node:os";
import { prepareDefaultLatencyTrace } from "./latency-trace-directory.mjs";
import { SecureCredentialStore } from "./secure-credential-store.mjs";
import { OwnerBrowserServices } from "./owner-browser-services.mjs";
import { linuxLoginStartup } from "./login-startup.mjs";
import { ClientStore } from "./client-store.mjs";
import { ScheduleClient } from "./schedule-client.mjs";
import { MailSyncStore } from "./mail-sync-store.mjs";
import { MailSyncClient } from "./mail-sync-client.mjs";
import { MailSyncCapability } from "./mail-sync-capability.mjs";
import { MedicineSyncClient } from "./medicine-sync-client.mjs";
import { MedicineStore } from "./medicine-store.mjs";
import { MedicineBoxCapability } from "./medicine-capability.mjs";
import { ClientStoreCapability } from "./client-store-capability.mjs";
import { LocalFilesService } from "./local-files-service.mjs";
import { LocalFilesCapability } from "./local-files-capability.mjs";
import { LocalPreviewBroker } from "./local-preview-broker.mjs";
import { createLocalPreviewProtocolHandler, previewRequestAllowed, guardLocalPreviewNavigation } from "./local-preview-protocol.mjs";
import { exportLocalFile } from "./export-local-file.mjs";
import { LinkDomainEvents } from "./link-domain-events.mjs";
import { LinkSpeechClient } from "./link-speech-client.mjs";
import { LinkRecordingClient } from "./link-recording-client.mjs";
import { configureWorkbenchPermissions } from "./workbench-permissions.mjs";
import { proxyAPIAllowed, settledBackendState } from "./workbench-proxy-policy.mjs";
import { bindWorkbenchActivation } from "./workbench-activation.mjs";
import { bindWindowChrome } from "./window-chrome.mjs";
import { bindDesktopShutdown } from "./shutdown.mjs";
import { resolveDesktopUserData } from "./user-data-directory.mjs";
import { configureDiagnostics, ignoreError } from "./diagnostics.mjs";

// Packagers must never silently turn isolation off when user namespaces are
// unavailable. Reject their fallback before any profile, window, or IPC opens.
if (app.commandLine.hasSwitch("no-sandbox")) {
  process.stderr.write("SparkX requires the Chromium sandbox. Enable user namespaces and restart without --no-sandbox.\n");
  app.exit(1);
}

const MODULE_DIR = path.dirname(fileURLToPath(import.meta.url));
const DESKTOP_ICON_PATH = path.join(MODULE_DIR, "..", "assets", "icon.png");
const workbenchQualification = process.argv.includes("--qualification-workbench");
const qualification = process.argv.includes("--qualification") || workbenchQualification;
const userData = resolveDesktopUserData({ defaultUserData: app.getPath("userData"), qualification });
if (userData) app.setPath("userData", userData);

protocol.registerSchemesAsPrivileged([{
  scheme: "sparkclaw-internal",
  privileges: { standard: true, secure: true, supportFetchAPI: false, corsEnabled: false },
}]);
protocol.registerSchemesAsPrivileged([{
  scheme: "sparkclaw-app",
  privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true },
}, {
  scheme: "sparkclaw-preview",
  privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true },
}]);

const ownsProfile = app.requestSingleInstanceLock();
if (!ownsProfile) app.quit();

let quitting = false;
let suspended = false;
let window;
let adapter;
let scriptHost;
let desktopCapability;
let ownerBrowserServices;
let registry;
let localStore;
let localStoreCapability;
let localFilesService;
let localFilesCapability;
let localPreviewBroker;
let desktopAuth;
let executionClient;
let mailStore;
let mailClient;
let mailCapability;
let medicineStore;
let medicineCapability;
let medicineClient;
let browserHost;
let mcdHost;
let mcdSession;
let scheduleClient;
let browserHostPreparation = Promise.resolve();

void app.whenReady().then(start).catch((error) => {
  process.stderr.write(`SparkX Electron failed: ${error instanceof Error ? error.message : "unknown error"}\n`);
  app.exit(1);
});

let domainEvents;
let speechClient;
let recordingClient;
const backendStateWaiters = new Set();

function publishBackendState(status) {
  for (const waiter of [...backendStateWaiters]) waiter();
  if (!quitting && window && !window.isDestroyed()) window.webContents.send("sparkclaw-local-backend:state", status);
}

async function start() {
  try {
    configureDiagnostics(path.join(app.getPath("userData"), "logs"));
  } catch {
    // Without a log directory ignored errors stay unrecorded; startup goes on.
  }
  if (ownsProfile && !qualification) await prepareDefaultLatencyTrace(app.getPath("userData"));
  const internalProtocolHandler = (request) => {
    const url = new URL(request.url);
    if (url.hostname !== "extension-connect" || url.pathname !== "") {
      return new Response("Not found", { status: 404, headers: { "content-type": "text/plain" } });
    }
    return new Response("<!doctype html><meta charset=utf-8><title>SparkX task</title>", {
      headers: {
        "content-type": "text/html; charset=utf-8",
        "content-security-policy": "default-src 'none'",
      },
    });
  };

  // Qualification already receives a disposable, per-run userData directory. Keep
  // the partition name stable inside that directory so a forced main-process
  // restart exercises the same persistence boundary as production.
  const profileSuffix = qualification ? "qualification" : "default";
  const workbenchSession = session.fromPartition(`persist:sparkclaw-workbench-${profileSuffix}`);
  const browserSession = session.fromPartition(`persist:sparkclaw-browser-${profileSuffix}`);
  secureSession(workbenchSession);
  secureSession(browserSession);
  protocol.handle("sparkclaw-internal", internalProtocolHandler);
  browserSession.protocol.handle("sparkclaw-internal", internalProtocolHandler);
  if (!qualification) localStore = new ClientStore(path.join(app.getPath("userData"), "workbench"));
  const authCallbacks = {
    onCapabilitiesChanged: publishBackendState,
    onChange: (status) => {
      if (quitting) return;
      localFilesService?.refreshIdentity();
      if (status.state === "connected" && !suspended) {
        executionClient?.start();
        void recordingClient?.start().catch(ignoreError("main:recordingClient.start"));
        domainEvents?.start();
        scheduleClient?.start();
        // A connected status always names its link backend.
        if (status.capabilities?.surfaces?.medicine_box_read?.enabled) medicineClient?.start();
        else medicineClient?.close();
        if (status.capabilities?.mail === true) mailClient?.start();
        else mailClient?.close();
        void prepareBrowserHostScope().catch(ignoreError("main:prepareBrowserHostScope"));
      } else {
        const temporaryStreamLoss = operationTransport(status.backend) && !desktopAuth.authorizationRevoked &&
          ["reconnecting", "service_unavailable"].includes(status.state);
        if (temporaryStreamLoss) executionClient?.pauseProgress({ authorityExpired: desktopAuth.transportStage === "authorization_expired" });
        else executionClient?.close();
        domainEvents?.close();
        speechClient?.close();
        recordingClient?.close();
        scheduleClient?.close();
        mailClient?.close(); medicineClient?.close();
        void browserHost?.suspend({ preserve: temporaryStreamLoss }).catch(ignoreError("main:browserHost.suspend"));
      }
      publishBackendState(status);
    },
    onReverse: async (request, session) => {
      if (MCD_HOST_OPERATIONS.includes(request.operation)) return mcdHost?.handleReverse(request, session);
      await prepareBrowserHostScope();
      return browserHost?.handleReverse(request, session);
    },
    onLock: async () => {
      mcdHost?.close();
      localFilesService?.refreshIdentity();
      executionClient?.close();
      domainEvents?.close();
      speechClient?.close();
      recordingClient?.close();
      scheduleClient?.close();
      mailClient?.close(); medicineClient?.close();
      await browserHost?.stop();
      for (const [id] of registry?.connections || []) registry.closeConnection(id, "authentication_locked");
      await adapter?.close().catch(ignoreError("main:adapter.close"));
      adapter = undefined;
    },
  };
  // A desktop joins its backend through the link layer; the isolated
  // qualification launcher joins its fixture backend the same way.
  desktopAuth = new LinkAuth({
    stateDirectory: path.join(app.getPath("userData"), "link"), userDataDirectory: app.getPath("userData"),
    vault: new SecureCredentialStore({ directory: path.join(app.getPath("userData"), "authentication"), safeStorage }),
    readLocalFile: (scope, id, byteLimit) => localStore.file(scope, id, byteLimit),
    appVersion: app.getVersion(), hostName: os.hostname().replace(/\.local$/u, ""),
    packaged: app.isPackaged, resourcesPath: process.resourcesPath,
    // The backend derives one installation per link device.
    onJoined: (installationID) => {
      localStore?.setInstallationID(installationID);
      if (mailClient) mailClient.installationID = installationID;
      if (medicineClient) medicineClient.installationID = installationID;
    },
    ...authCallbacks,
  });
  await desktopAuth.initialize();
  const trustedHandler = (channel, handler) => ipcMain.handle(channel, (event, ...args) => {
    authorizeWorkbenchSender(event, window);
    return handler(...args);
  });
  mcdSession = new MCDSession({
    vault: new SecureCredentialStore({ directory: path.join(app.getPath("userData"), "mcd"), safeStorage }),
    context: () => {
      const d = desktopAuth.descriptor;
      if (process.platform !== "darwin" || !operationTransport(d)) return undefined;
      const connected=desktopAuth.status.state==='connected' && desktopAuth.status.capabilities?.surfaces?.mcd_selection?.enabled;
      return { deployment_id: d.deploymentID, owner_id: d.ownerID, client_id: d.clientID,
        installation_id: localStore?.installationID, operations: connected ? desktopAuth.transport?.capabilities?.operations : [], cart_enabled: desktopAuth.status.capabilities?.surfaces?.mcd_cart?.enabled === true };
    },
    issue: params => callMCDHelper(app.isPackaged ? path.join(process.resourcesPath, "ezmcd", "bin", "python3") : path.resolve(MODULE_DIR, "../../../../.cache/ezmcd-adapter/venv/bin/python"), { operation: "session.issue", params }, { verifyBundle: app.isPackaged }),
    capture: params => callMCDHelper(app.isPackaged ? path.join(process.resourcesPath, 'ezmcd', 'bin', 'python3') : path.resolve(MODULE_DIR, '../../../../.cache/ezmcd-adapter/venv/bin/python'), { operation: 'host.capture', params }, { role: 'host', verifyBundle: app.isPackaged }),
    invoke: (operation, body) => desktopAuth.invokeDomain(operation, body),
    selectSource: async () => {
      const selected = await dialog.showOpenDialog(window, { title: "选择已验证的麦当劳账号", properties: ["openFile", "showHiddenFiles"], filters: [{ name: "账号", extensions: ["json"] }] });
      if (selected.canceled || selected.filePaths.length !== 1) return undefined;
      const filename = selected.filePaths[0], info = await fs.lstat(filename);
      if (!info.isFile() || info.isSymbolicLink() || info.mode & 0o077 || info.size > 4 * 1024 * 1024 || path.basename(path.dirname(filename)) !== "accounts") throw new Error("请选择已验证的本地账号文件");
      const bytes = await fs.readFile(filename);
      try {
        const account = JSON.parse(bytes.toString("utf8"));
        if (account.provider !== "mcd-cn" || typeof account.alias !== "string" || !/^[A-Za-z0-9_-]{1,128}$/u.test(account.alias)) throw new Error();
        return { root: path.dirname(path.dirname(filename)), alias: account.alias };
      } catch { throw new Error("本地账号文件无效"); }
      finally { bytes.fill(0); }
    },
  });
  mcdHost = new MCDHost({ session: mcdSession, context: () => {
    if (process.platform !== 'darwin' || desktopAuth.status.state !== 'connected') return undefined;
    return { ...desktopAuth.transport?.capabilities, installation_id: localStore?.installationID };
  }, approvals: (binding,requestID) => localStore.approvals({deployment_id:binding.deployment_id,owner_id:binding.owner_id,client_id:binding.client_id},requestID), call: (request, options) => callMCDHelper(app.isPackaged ? path.join(process.resourcesPath, 'ezmcd', 'bin', 'python3') : path.resolve(MODULE_DIR, '../../../../.cache/ezmcd-adapter/venv/bin/python'), request, { role: 'host', verifyBundle: app.isPackaged, ...options }) });
  trustedHandler("sparkclaw-mcd:status", () => mcdSession.status());
  trustedHandler("sparkclaw-mcd:connect", () => mcdSession.connect());
  trustedHandler("sparkclaw-mcd:disconnect", async () => {
    mcdHost.close();
    await mcdSession.whenIdle();
    return mcdSession.disconnect();
  });
  const mcdMaintenance=setInterval(()=>{if(!suspended)void mcdSession.maintain().catch(ignoreError("main:mcdSession.maintain"));},60000);mcdMaintenance.unref?.();
  trustedHandler("sparkclaw-local-backend:status", () => desktopAuth.status);
  trustedHandler("sparkclaw-local-backend:retry", () => desktopAuth.retry());
  trustedHandler("sparkclaw-local-backend:enroll", (credential) => desktopAuth.enroll(credential));
  trustedHandler("sparkclaw-local-backend:logout", async () => { mcdHost?.close(); await mcdSession.whenIdle(); await mcdSession.disableLocal().catch(ignoreError("main:mcdSession.disableLocal")); await mcdSession.maintain().catch(ignoreError("main:mcdSession.maintain")); return desktopAuth.logout(); });
  speechClient = new LinkSpeechClient(desktopAuth);
  trustedHandler("sparkclaw-speech:stream", (request) => speechClient.dispatch(request));
  recordingClient = new LinkRecordingClient(desktopAuth);
  trustedHandler("sparkclaw-speech:transcribe", (request) => recordingClient.transcribe(request));
  trustedHandler("sparkclaw-speech:cancel-recording", (request) => recordingClient.cancel(request));
  trustedHandler("sparkclaw-speech:pending-recordings", (request) => recordingClient.pending(request));
  trustedHandler("sparkclaw-speech:ack-recording", (request) => recordingClient.acknowledge(request));
  void recordingClient.start().catch(ignoreError("main:recordingClient.start"));
  trustedHandler("sparkclaw-desktop:login-startup", async (enabled) => {
    if (!app.isPackaged) return { supported: false, enabled: false };
    if (typeof enabled !== "undefined" && typeof enabled !== "boolean") throw new TypeError("Invalid login startup value");
    if (process.platform === "linux") {
      const executable = process.env.APPIMAGE && path.isAbsolute(process.env.APPIMAGE) ? process.env.APPIMAGE : process.execPath;
      return linuxLoginStartup({ home: app.getPath("home"), executable, enabled });
    }
    if (process.platform === "darwin" || process.platform === "win32") {
      if (typeof enabled === "boolean") app.setLoginItemSettings({ openAtLogin: enabled });
      return { supported: true, enabled: app.getLoginItemSettings().openAtLogin };
    }
    return { supported: false, enabled: false };
  });
  const speechOrigin = desktopAuth.descriptor?.origin || "http://127.0.0.1:18790";
  workbenchSession.protocol.handle("sparkclaw-app", workbenchProtocolHandler(webchatDistPath(), desktopAuth));
  workbenchSession.protocol.handle("sparkclaw-preview", createLocalPreviewProtocolHandler(app.isPackaged
    ? path.join(process.resourcesPath, "local-preview") : path.resolve(MODULE_DIR, "../../../webchat/dist-preview")));

  const insetTitlebar = !qualification && process.platform === "darwin";
  // Open at 1250x800, shrinking only when the work area cannot hold it.
  const workArea = screen.getPrimaryDisplay().workArea;
  window = new BrowserWindow({
    title: qualification ? "SparkX Electron Qualification" : "SparkX",
    icon: DESKTOP_ICON_PATH,
    width: qualification ? 1440 : Math.max(640, Math.min(1250, workArea.width)),
    height: qualification ? 900 : Math.max(560, Math.min(800, workArea.height)),
    minWidth: qualification ? 1180 : 640,
    minHeight: qualification ? 720 : 560,
    x: qualification ? 0 : undefined,
    y: qualification ? 0 : undefined,
    frame: !qualification,
    // On macOS the system window controls sit inside the workbench's own
    // 48px title bar; other platforms keep their native frame above it.
    ...(insetTitlebar ? { titleBarStyle: "hiddenInset", trafficLightPosition: { x: 16, y: 18 } } : {}),
    show: false,
    backgroundColor: "#111827",
    webPreferences: {
      session: workbenchSession,
      preload: path.join(MODULE_DIR, "..", "preload", "workbench.cjs"),
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      webSecurity: true,
      additionalArguments: [`--sparkclaw-speech-base=${speechOrigin}`, `--sparkclaw-window-chrome=${insetTitlebar ? "inset" : "native"}`,
        ...(!qualification ? ["--sparkclaw-client-store=1"] : [])],
    },
  });
  bindWindowChrome(window, { inset: insetTitlebar });
  guardLocalPreviewNavigation(window.webContents);
  if (!qualification) {
    localFilesService = new LocalFilesService({
      directory: path.join(app.getPath("userData"), "local-reading"), getIdentity: () => desktopAuth.authorizationRevoked ? null : localIdentity(),
      onChange: (event) => { if (window && !window.isDestroyed() && !window.webContents.isDestroyed()) window.webContents.send("sparkclaw-local-files:changed", event); },
    });
    localPreviewBroker = new LocalPreviewBroker({
      directory: path.join(app.getPath("userData"), "local-previews"),
      snapshot: (request) => localFilesService.snapshot(request), stat: (request) => localFilesService.stat(request),
      getScope: () => localFilesService.getScope(),
    });
    localFilesService.broker = localPreviewBroker;
    localFilesService.refreshIdentity();
    localFilesCapability = new LocalFilesCapability({ ipcMain, window, service: localFilesService }).start();
    const localChanged = () => {
      if (window && !window.isDestroyed()) window.webContents.send("sparkclaw-client-store:changed");
    };
    // Conversations are the backend's; the local store is their cache.
    // Approvals decide the browser pane's control swap button too.
    executionClient = new LinkConversations({ auth: desktopAuth, store: localStore, getIdentity: localIdentity,
      onChange: () => { localChanged(); desktopCapability?.changed(); },
      onCancelTask: binding => browserHost?.cancelTask?.(binding),
      onTaskTerminal: (binding, reason) => browserHost?.endTask(binding, reason),
      onHandoffReturned: (binding, taskID) => browserHost?.reclaimTask?.(binding, taskID) ?? 0 });
    if (desktopAuth.status.state === "connected") executionClient.start();
    // Business invalidations (mail, medicine, settings, notifications) are
    // pushed link domain events; conversation runs follow run events.
    domainEvents = new LinkDomainEvents({ auth: desktopAuth,
      onEvents: (event) => { localChanged(); if (event.categories.includes("medicine")) void medicineClient?.sync().catch(ignoreError("main:medicineClient.sync")); if(window&&!window.isDestroyed())window.webContents.send("sparkclaw-backend-events",event); } });
    if (desktopAuth.status.state === "connected") domainEvents.start();
    scheduleClient = new ScheduleClient({ auth: desktopAuth, store: localStore, execution: executionClient, getIdentity: localIdentity, onChange: localChanged }).start();
    {
    mailStore = new MailSyncStore(path.join(app.getPath("userData"), "workbench", "mail"));
    // LinkAuth binds this installation before publishing connected state.
    mailClient = new MailSyncClient({
      store: mailStore, localStore, getConnection: () => desktopAuth.connection,
      getFetch: () => desktopAuth.authorizedFetch.bind(desktopAuth),
      getFileFetch: () => desktopAuth.authorizedMailFileFetch.bind(desktopAuth),
      preferCurrentFiles: () => desktopAuth.status.capabilities?.surfaces?.mail_popup?.enabled === true,
      installationID: localStore.installationID,
    });
    if (desktopAuth.status.state === "connected" && desktopAuth.status.capabilities?.mail === true) mailClient.start();
    else mailClient.close();
    mailCapability = new MailSyncCapability({ ipcMain, window, client: mailClient, getCapabilities: () => desktopAuth.status.capabilities }).start();
    }
    medicineStore = new MedicineStore(path.join(app.getPath("userData"), "workbench", "medicine"));
    medicineClient = new MedicineSyncClient({ store: medicineStore, getConnection: () => desktopAuth.connection,
      getFetch: () => desktopAuth.authorizedFetch.bind(desktopAuth), installationID: localStore.installationID,
      canWrite: () => desktopAuth.status.state === "connected" && desktopAuth.status.capabilities?.surfaces?.medicine_box_write?.enabled === true,
      onChange: () => { if(window&&!window.isDestroyed())window.webContents.send("sparkclaw-medicine-box:changed"); } });
    if (desktopAuth.status.state === "connected" && desktopAuth.status.capabilities?.surfaces?.medicine_box_read?.enabled) medicineClient.start();
    medicineCapability = new MedicineBoxCapability({ ipcMain, window, store: medicineStore, client: medicineClient, getIdentity: localIdentity }).start();
    localStoreCapability = new ClientStoreCapability({
      ipcMain, window, store: localStore, execution: executionClient, schedules: scheduleClient,
      conversations: executionClient,
      getIdentity: localIdentity,
      getCapabilities: () => operationTransport(desktopAuth.descriptor) ? desktopAuth.status.capabilities : { ...desktopAuth.status.capabilities, files: desktopAuth.status.state === "connected" },
      exportFile: (file) => exportLocalFile(file, { dialog, window }),
    }).start();
  }
  window.on("close", (event) => {
    if (!quitting) {
      event.preventDefault();
      window.hide();
    }
  });
  window.webContents.on("will-attach-webview", (event) => event.preventDefault());
  window.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
  configureWorkbenchSession(workbenchSession, window, speechOrigin);
  const workbenchURL = qualification && !workbenchQualification
    ? workbenchDocument()
    : "sparkclaw-app://workbench/index.html";
  window.webContents.on("render-process-gone", () => {
    localFilesService?.revoke();
    if (!quitting) void window.loadURL(workbenchURL);
  });
  window.webContents.on("did-start-navigation", (_event, _url, inPlace, mainFrame) => {
    if (mainFrame && !inPlace) localFilesService?.revoke();
  });
  powerMonitor.on("suspend", () => {
    mcdHost?.close();
    suspended = true;
    desktopAuth.suspend();
    executionClient?.close();
    scheduleClient?.close();
    mailClient?.close(); medicineClient?.close();
    void browserHost?.suspend().catch(ignoreError("main:browserHost.suspend"));
  });
  powerMonitor.on("resume", () => {
    suspended = false;
    // Connections made before the sleep may be dead, and the computer may
    // have woken on another network.
    desktopAuth.networkChanged?.();
    void desktopAuth.retry();
  });

  const qualificationOrigin = qualificationURLOrigin(process.env.SPARKCLAW_DESKTOP_QUALIFICATION_ORIGIN);
  scriptHost = new ManagedScriptHost({
    browserSession,
    ipcMain,
    Menu,
    preloadPath: path.join(MODULE_DIR, "..", "preload", "managed-scripts.cjs"),
    manifestPath: path.join(MODULE_DIR, "..", "browser", "managed-scripts.json"),
    storagePath: path.join(app.getPath("userData"), "managed-scripts", "values.json"),
    qualification,
    qualificationOrigin,
  });
  await scriptHost.prepare();

  const shieldView = createShieldView(workbenchSession);
  await shieldView.webContents.loadURL(shieldDocument());
  // Input the shield takes over a page the run holds points the owner at the
  // browser pane's control swap button.
  shieldView.webContents.on("input-event", (_event, input) => {
    if (["mouseDown", "keyDown", "rawKeyDown", "mouseWheel"].includes(input?.type)) registry?.notePresentedInput();
  });
  // The task-only qualification window has no workbench tab selector. Actual
  // workbench windows still require an explicit selection to reveal a page.
  const presentation = new BrowserPresentation({ window, shieldView, explicitSelection: !qualification || workbenchQualification });
  const runtimeGeneration = crypto.randomBytes(16).toString("hex");
  registry = new PageRegistry({
    runtimeGeneration,
    browserSession,
    createView: ({ role }) => createBrowserView(browserSession, role),
    presentation,
    scriptHost,
    qualification,
    confirmUnload: () => qualification || dialog.showMessageBoxSync(window, { type: "question", buttons: ["离开", "留下"], defaultId: 0, cancelId: 1,
      noLink: true, title: "离开此网站？", message: "离开此网站？", detail: "系统可能不会保存你所做的更改。" }) === 0,
  });
  // Controller bindings name the backend conversation and run; pages are
  // shown and kept under the local conversation and task they map to.
  // A binding that names a returned browser handoff (its approval id) maps
  // to the local task the run continues.
  const handoffTask = binding => {
    const identity = localIdentity();
    if (qualification || !identity || !binding) return null;
    try { return executionClient?.handoffTask(identity, binding) || null; } catch { return null; }
  };
  const localBrowserBinding = binding => {
    const identity = localIdentity();
    if (qualification || !identity || !binding) return null;
    const handoff = handoffTask(binding);
    if (handoff) return handoff.binding;
    try { return localStore.localBrowserBinding(identity, binding); } catch { return null; }
  };
  registry.localConversationID = binding => localBrowserBinding(binding)?.local_conversation_id || binding.local_conversation_id;
  // The control swap button of a task page: the owner may take a page the run
  // drives, and hand back a page they hold while its run waits on a browser
  // handoff (the approval box's 已完成).
  registry.controlSwap = record => {
    const group = record.interaction;
    if (!group || !browserHost) return "unavailable";
    if (group.state === "releasing") return "switching";
    if (group.state === "agent") return browserHost.ownerHolds(group.binding) ? "switching" : "take";
    const identity = localIdentity();
    const pending = identity ? executionClient?.pendingBrowserHandoff(identity, group.binding) : null;
    if (pending) return pending.deciding ? "switching" : "return";
    // Taken from a run that has not reached its pause yet.
    return browserHost.ownerHolds(group.binding) && identity && executionClient?.browserRunActive(identity, group.binding) ? "switching" : "unavailable";
  };
  const swapBrowserControl = async pageRef => {
    const record = registry.getByRef(pageRef);
    const group = record?.interaction;
    if (record?.role !== "task" || !group || !browserHost) throw new Error("This page has no control to swap");
    const swap = registry.controlSwap(record);
    if (swap === "take") {
      const taken = browserHost.takeOver(group.binding);
      registry.changed();
      if (!await taken) throw new Error("The page could not be taken over");
      return { control: "owner" };
    }
    if (swap === "return") {
      const identity = localIdentity();
      if (!identity || !await executionClient.returnBrowserControl(identity, group.binding)) throw new Error("The page could not be handed back");
      return { control: "agent" };
    }
    throw new Error("Control of this page cannot be swapped now");
  };
  registry.onHumanPage = record => {
    const binding = localBrowserBinding(record.hostBinding);
    if (!binding) return;
    try { localStore.markBrowserTaskEnded(localIdentity(), binding); } catch { /* Journals still fence uncertain writes. */ }
    if (registry.conversationPages.get(record.hostConversationID) !== record) return;
    try { localStore.saveBrowserView(localIdentity(), binding, { url: record.webContents.getURL(), title: record.webContents.getTitle(),
      login_return_url: record.interaction?.reason === "browser_login_pending" ? record.loginReturnURL : undefined }); }
    catch { /* Bookmark persistence cannot change native page ownership. */ }
  };
  registry.onHumanPageClosed = record => {
    const binding = localBrowserBinding(record.hostBinding);
    if (!binding || registry.conversationPages.get(record.hostConversationID) !== record) return;
    try { localStore.closeBrowserView(localIdentity(), binding); } catch { /* Preserve the live close outcome. */ }
  };
  scriptHost.setRegistry(registry);
  if (!qualification) {
    const controller = new ClientControllerRuntime({
      bundleRoot: app.isPackaged ? path.join(process.resourcesPath, "browser-controller") : path.resolve(MODULE_DIR, "../../bin/browser-controller"),
      adapterFactory: async ({ directory, incarnation }) => new ElectronAdapterServer({
        socketPath: path.join(directory, "electron-adapter.sock"), secretPath: path.join(directory, "adapter-secret"),
        downloadRoot: path.join(directory, "downloads"), runtimeGeneration, registry, browserSession,
        scriptHost, clipboard, controllerIncarnation: incarnation,
      }).start(),
    });
    browserHost = new BrowserControllerForwarder({
      auth: desktopAuth, registry, userDataDir: app.getPath("userData"),
      runtime: controller,
      onVerifiedPage: (binding, page) => {
        const local = localBrowserBinding(binding);
        if (local) localStore.saveBrowserPage(localIdentity(), local, page);
      },
      isTaskCanceled: binding => {
        const identity = localIdentity();
        if (!identity) return true;
        // The local task ended its own browser work at the pause; returned
        // pages follow the handoff instead.
        const handoff = handoffTask(binding);
        if (handoff) return !handoff.active;
        const local = localBrowserBinding(binding);
        if (local) return localStore.browserTaskEnded(identity, local.local_task_id);
        // A backend run this desktop did not start carries no local stop
        // intent; the Gateway still fences it.
        return typeof binding?.local_task_id !== "string";
      },
      onChange: () => {
        desktopAuth.setBrowserRuntimeAvailable(controller.snapshot().available);
        if (browserHost?.state === "connected" && registry.selectedConversationID) {
          try { registry.restoreConversation(registry.selectedConversationID, localStore.browserPage(localIdentity(), registry.selectedConversationID)); }
          catch { /* A stale/foreign selection has no restorable page; explicit opening reports errors. */ }
        }
        desktopCapability?.changed();
      },
    });
    await prepareBrowserHostScope().catch(ignoreError("main:prepareBrowserHostScope"));
  }
  ownerBrowserServices = await new OwnerBrowserServices({
    browserSession,
    workbenchSession,
    registry,
    workbench: window,
    downloadsRoot: qualification
      ? path.join(app.getPath("userData"), "owner-downloads")
      : path.join(app.getPath("downloads"), "SparkX"),
    shell,
    onChange: () => desktopCapability?.changed(),
  }).start();
  desktopCapability = new DesktopCapability({
    ipcMain,
    window,
    registry,
    presentation,
    browserServices: ownerBrowserServices,
    swapBrowserControl,
    browserHost: browserHost ? {
      snapshot: () => browserHost.snapshot(),
      reconcile: async (...args) => {
        await prepareBrowserHostScope();
        return browserHost.reconcile(...args);
      },
    } : null,
    runtimeGeneration,
    authorizeSession: () => qualification || isDesktopSessionAuthorized(desktopAuth),
    getCapabilities: () => desktopAuth?.status.capabilities,
    getConversationPage: id => localStore?.browserPage(localIdentity(), id),
  }).start();
  // The Linux qualification fixture uses its own adapter. Packaged Controller
  // processes start their private adapter lazily under the supervisor.
  if (qualification && process.platform === "linux") {
  adapter = new ElectronAdapterServer({
    socketPath: adapterSocketPath(),
    secretPath: adapterSecretPath(),
    downloadRoot: path.join(app.getPath("userData"), "task-downloads"),
    runtimeGeneration,
    registry,
    browserSession,
    scriptHost,
    clipboard,
    lifecycle: qualificationLifecycle,
    qualification,
  });
  await adapter.start();
  }
  await window.loadURL(workbenchURL);
  const workbenchEvidence = workbenchQualification ? await waitForWorkbench() : undefined;

  window.show();
  process.stdout.write(`${JSON.stringify({
    event: "sparkclaw_electron_ready",
    runtime_kind: "electron",
    runtime_generation: runtimeGeneration,
    ...(adapter ? { adapter_socket: adapterSocketPath() } : {}),
    browser_execution: adapter ? "legacy_qualification" : "client_controller_link",
    electron_version: process.versions.electron,
    chromium_version: process.versions.chrome,
    node_version: process.versions.node,
    architecture: process.arch,
    qualification,
    ...(workbenchQualification ? workbenchEvidence : {}),
  })}\n`);

  bindWorkbenchActivation(app, () => window);
  app.on("window-all-closed", () => {});
  const shutdownError = () => { quitting = false; process.stderr.write("SparkX could not complete owned runtime cleanup; quit again to retry.\n"); };
  const requestShutdown = bindDesktopShutdown(app, shutdown, shutdownError);
  process.on("SIGINT", () => void requestShutdown().catch(shutdownError));
  process.on("SIGTERM", () => void requestShutdown().catch(shutdownError));
}

async function waitForWorkbench() {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    const ready = await window.webContents.executeJavaScript(
      "Boolean(document.querySelector('.workbench') && window.sparkclawDesktop?.runtimeKind === 'electron')",
      true,
    ).catch(() => false);
    if (ready) {
      const connectivity = await window.webContents.executeJavaScript(`(async()=>{
        const gateway = await fetch('/desktop-gateway/desktop-probe', {
          method: 'POST', headers: {'Content-Type': 'text/plain'}, body: 'request-body'
        }).then(response=>response.text());
        const sse = await new Promise((resolve,reject)=>{
          const events = new EventSource('/desktop-gateway/desktop-sse');
          const timer = setTimeout(()=>{events.close();reject(new Error('sse timeout'))},3000);
          events.onmessage = event=>{clearTimeout(timer);events.close();resolve(event.data)};
          events.onerror = ()=>{clearTimeout(timer);events.close();reject(new Error('sse failed'))};
        });
        const speech = await new Promise((resolve,reject)=>{
          const base = new URL(window.sparkclawDesktop.speechBase);
          base.protocol = base.protocol === 'https:' ? 'wss:' : 'ws:';
          base.pathname = '/desktop-speech';
          const socket = new WebSocket(base);
          const timer = setTimeout(()=>{socket.close();reject(new Error('speech websocket timeout'))},3000);
          socket.onmessage = event=>{clearTimeout(timer);socket.close();resolve(event.data)};
          socket.onerror = ()=>{clearTimeout(timer);reject(new Error('speech websocket failed'))};
        });
        return {gateway, sse, speech};
      })()`, true);
      if (connectivity.gateway !== "gateway:package-proof:request-body" ||
          connectivity.sse !== "stream-ok" || connectivity.speech !== "speech-ok") {
        throw new Error("Packaged workbench proxy qualification failed");
      }
      const desktopUI = await window.webContents.executeJavaScript(`(async()=>{
        for(let attempt=0;attempt<40;attempt++){
          if(document.querySelector('.rightSidebarToggle:not(:disabled)'))break;
          await new Promise(resolve=>setTimeout(resolve,50));
        }
        document.querySelector('.rightSidebarToggle:not(:disabled)')?.click();
        for(let attempt=0;attempt<40;attempt++){
          if(document.querySelector('.desktopNewTab'))break;
          await new Promise(resolve=>setTimeout(resolve,50));
        }
        document.querySelector('.desktopNewTab')?.click();
        let state, bounded=false;
        for(let attempt=0;attempt<40;attempt++){
          state=await window.sparkclawDesktop.state();
          const rect=document.querySelector('.desktopBrowserHost')?.getBoundingClientRect();
          const bounds=state.presentation.panel_bounds;
          bounded=Boolean(rect && rect.width>0 && rect.height>0 && bounds.width>0 && bounds.height>0 &&
            ['x','y','width','height'].every(key=>Math.abs(bounds[key]-rect[key])<=2));
          if(state.pages.some(page=>page.role==='personal') && bounded)break;
          await new Promise(resolve=>setTimeout(resolve,50));
        }
        const personal=state.pages.find(page=>page.role==='personal');
        if(personal)await window.sparkclawDesktop.closePersonal(personal.page_ref);
        return {panel:Boolean(document.querySelector('.desktopBrowserPanel:not([hidden])')), personal:Boolean(personal), bounded};
      })()`, true);
      if (!desktopUI.panel || !desktopUI.personal || !desktopUI.bounded) {
        throw new Error(`Packaged desktop browser panel qualification failed: ${JSON.stringify(desktopUI)}`);
      }
      return {
        workbench_loaded: true,
        desktop_browser_panel: true,
        desktop_ipc_bounded: true,
        gateway_http_proxy: true,
        gateway_sse_proxy: true,
        speech_websocket_proxy: true,
      };
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  throw new Error("Packaged workbench did not initialize");
}

async function shutdown() {
  quitting = true;
  desktopAuth?.close();
  executionClient?.close();
  scheduleClient?.close();
  mailClient?.close(); medicineClient?.close();
  mailCapability?.close();
  mailStore?.close();
  medicineCapability?.close();
  medicineStore?.close();
  await browserHost?.stop();
  localStoreCapability?.close();
  await localFilesCapability?.close();
  await localPreviewBroker?.close();
  localStore?.close();
  await adapter?.close().catch(ignoreError("main:adapter.close"));
  await registry?.flushBrowserState().catch(ignoreError("main:registry.flushBrowserState"));
  await scriptHost?.close().catch(ignoreError("main:scriptHost.close"));
  desktopCapability?.close();
  ownerBrowserServices?.close();
}

// The Linux test entry uses this in the main process to prepare a task
// with the same controller binding used by the packaged browser.
export function getLinuxQualificationAdapter() {
  if (!qualification || process.platform !== "linux" || !adapter) throw new Error("Linux qualification adapter is unavailable");
  return adapter;
}

async function qualificationLifecycle(action) {
  if (!qualification || !window) throw new Error("Qualification lifecycle is unavailable");
  if (action === "close") {
    window.close();
    await new Promise((resolve) => setImmediate(resolve));
  } else if (action === "show") {
    window.show();
    window.focus();
    await new Promise((resolve) => setImmediate(resolve));
  } else if (action === "crash_workbench") {
    window.webContents.forcefullyCrashRenderer();
    await new Promise((resolve) => setTimeout(resolve, 100));
  } else if (action === "flush_browser_state") {
    await registry.flushBrowserState();
  }
  return {
    visible: window.isVisible(),
    workbench_crashed: window.webContents.isCrashed(),
    workbench_url: window.webContents.getURL(),
  };
}

function qualificationURLOrigin(value) {
  if (!qualification || !value) return "";
  const url = new URL(value);
  if (url.origin !== value || url.protocol !== "http:" || !["127.0.0.1", "[::1]", "localhost"].includes(url.hostname)) {
    throw new Error("Qualification origin is invalid");
  }
  return value;
}

function createBrowserView(browserSession, role) {
  const view = new WebContentsView({
    webPreferences: {
      session: browserSession,
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      backgroundThrottling: false,
      spellcheck: role === "personal",
    },
  });
  view.setBackgroundColor("#ffffff");
  return view;
}

function createShieldView(shieldSession) {
  const view = new WebContentsView({
    webPreferences: {
      session: shieldSession,
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      webSecurity: true,
      backgroundThrottling: false,
    },
  });
  view.setBackgroundColor("#00000000");
  return view;
}

function secureSession(targetSession) {
  targetSession.setPermissionCheckHandler(() => false);
  targetSession.setPermissionRequestHandler((_webContents, _permission, callback) => callback(false));
  targetSession.setDevicePermissionHandler(() => false);
}

function configureWorkbenchSession(targetSession, targetWindow, speechOrigin) {
  configureWorkbenchPermissions(targetSession, targetWindow, () => desktopAuth?.status.state === "connected" && desktopAuth.status.capabilities?.speech === true);
  targetSession.webRequest.onBeforeRequest({ urls: ["<all_urls>"] }, (details, callback) => {
    if (!previewRequestAllowed(details)) return callback({ cancel: true });
    if (/^(https?|wss?):/u.test(details.url)) {
      return callback({ cancel: !qualification || desktopAuth.status.state !== "connected" || canonicalOrigin(details.url) !== speechOrigin.replace(/^http/u, "ws") });
    }
    callback({ cancel: details.url.startsWith("file:") });
  });
  targetSession.webRequest.onBeforeSendHeaders({
    urls: [`${speechOrigin.replace(/^http/u, "ws")}/*`],
  }, (details, callback) => {
    const requestHeaders = { ...details.requestHeaders, Origin: speechOrigin };
    callback({ requestHeaders });
  });
}

function canonicalOrigin(raw) {
  try {
    const url = new URL(raw);
    return `${url.protocol}//${url.host}`;
  } catch {
    return "";
  }
}

function webchatDistPath() {
  const configured = process.env.SPARKCLAW_DESKTOP_WEBCHAT_DIST?.trim();
  if (configured) {
    if (!path.isAbsolute(configured)) throw new Error("Desktop WebChat distribution path must be absolute");
    return configured;
  }
  return app.isPackaged
    ? path.join(process.resourcesPath, "webchat")
    : path.resolve(MODULE_DIR, "../../../webchat/dist");
}

function workbenchProtocolHandler(root, auth) {
  return async (request) => {
    try {
      const url = new URL(request.url);
      if (url.hostname !== "workbench") return new Response("Not found", { status: 404 });
      const origin = auth.descriptor?.origin || "http://127.0.0.1:18790";
      const proxy = proxyTarget(url, origin);
      if (proxy) {
        const state = await settledBackendState({
          state: () => auth.status.state, signal: request.signal,
          subscribe: (waiter) => { backendStateWaiters.add(waiter); return () => backendStateWaiters.delete(waiter); },
        });
        if (state === "identity_conflict") return new Response("Backend identity conflict", { status: 409 });
        if (["invalid_authentication", "locked", "secure_storage_unavailable"].includes(state)) return new Response("Desktop authentication is locked", { status: 401 });
        if (state !== "connected") return new Response("Backend is unavailable", { status: 503 });
        // Desktop conversations stay in the local Store; proxy only supported services.
        if (!qualification && !proxyAPIAllowed(new URL(proxy).pathname)) return new Response("Service is unavailable in this workbench", { status: 501 });
        try { return await proxyWorkbenchRequest(auth, request, proxy); }
        catch { return new Response("Backend is unavailable", { status: 503 }); }
      }
      const pathname = decodeURIComponent(url.pathname === "/" ? "/index.html" : url.pathname);
      const filename = path.resolve(root, `.${pathname}`);
      if (!filename.startsWith(`${path.resolve(root)}${path.sep}`)) return new Response("Not found", { status: 404 });
      const content = await fs.readFile(filename);
      return new Response(content, { headers: workbenchHeaders(filename, qualification ? origin : "") });
    } catch (error) {
      return new Response(error?.code === "ENOENT" ? "WebChat build not found" : "Not found", {
        status: error?.code === "ENOENT" ? 503 : 404,
        headers: { "content-type": "text/plain; charset=utf-8" },
      });
    }
  };
}

function proxyTarget(url, origin) {
  const prefix = "/desktop-gateway";
  if (url.pathname === prefix || url.pathname.startsWith(`${prefix}/`)) {
    return `${origin}${url.pathname.slice(prefix.length) || "/"}${url.search}`;
  }
  return "";
}

async function proxyWorkbenchRequest(auth, request, target) {
  const headers = new Headers(request.headers);
  headers.delete("origin");
  headers.delete("referer");
  headers.delete("proxy-authorization");
  headers.delete("authorization");
  headers.delete("cookie");
  const method = request.method.toUpperCase();
  const raw = method === "GET" || method === "HEAD" ? undefined : await request.arrayBuffer();
  // A bodyless DELETE/POST arrives as an empty buffer; forward it as no body.
  const body = raw?.byteLength ? raw : undefined;
  const response = await auth.authorizedFetch(target, { method, headers, body, redirect: "manual", signal: request.signal });
  if (response.status >= 300 && response.status < 400) {
    return new Response("Cross-origin redirects are not allowed", { status: 502 });
  }
  return response;
}

function workbenchHeaders(filename, speechOrigin) {
  const extension = path.extname(filename).toLowerCase();
  const types = {
    ".css": "text/css; charset=utf-8",
    ".html": "text/html; charset=utf-8",
    ".js": "text/javascript; charset=utf-8",
    ".json": "application/json; charset=utf-8",
    ".png": "image/png",
    ".svg": "image/svg+xml",
    ".woff2": "font/woff2",
  };
  return {
    "content-type": types[extension] ?? "application/octet-stream",
    "content-security-policy": `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' blob:; connect-src 'self' ${speechOrigin.replace(/^http/u, "ws")}; object-src 'none'; frame-src sparkclaw-preview://viewer; base-uri 'none'; form-action 'none'`,
    "x-content-type-options": "nosniff",
  };
}

function workbenchDocument() {
  const html = `<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="dark">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
    <style>html,body{margin:0;background:#111827;color:#e5e7eb;font:14px system-ui;height:100%}
    main{padding:24px;width:700px}h1{font-size:20px}code{color:#93c5fd}</style>
    <main><h1>SparkX Desktop</h1><p>Electron browser runtime is ready.</p>
    <p>Task pages are presented behind a native input shield.</p></main>`;
  return `data:text/html;charset=utf-8,${encodeURIComponent(html)}`;
}

function shieldDocument() {
  const html = `<!doctype html><meta charset="utf-8">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'">
    <style>
    html,body{margin:0;width:100%;height:100%;background:transparent;overflow:hidden}
    body{cursor:not-allowed}</style><script>
    for(const type of ['dragenter','dragover','drop','contextmenu','paste'])
      addEventListener(type,event=>{event.preventDefault();event.stopImmediatePropagation()},{capture:true});
    addEventListener('keydown',event=>{event.preventDefault();event.stopImmediatePropagation()},{capture:true});
    </script>`;
  return `data:text/html;charset=utf-8,${encodeURIComponent(html)}`;
}

function localIdentity() {
  const connection = desktopAuth?.connection;
  if (!connection || (operationTransport(connection) && !connection.identityVerified) || !["connected", "reconnecting", "service_unavailable"].includes(desktopAuth.status.state)) return null;
  return { deployment_id: connection.deploymentID, owner_id: connection.ownerID, client_id: connection.clientID };
}

function prepareBrowserHostScope() {
  browserHostPreparation = browserHostPreparation.catch(ignoreError("main:prepareBrowserHostScope")).then(async () => {
    if (quitting || !browserHost || !localStore || desktopAuth.status.state !== "connected") return;
    const connection = desktopAuth.connection;
    const scope = browserHost.scope;
    if (scope?.installation_id !== localStore.installationID || scope.owner_id !== connection.ownerID || scope.client_id !== connection.clientID) {
      try { await browserHost.start({ installation_id: localStore.installationID }); }
      finally { desktopAuth.setBrowserRuntimeAvailable(browserHost.runtime.snapshot().available); }
    }
    // Bind before the browser UI is ready so a side-effect-free status probe
    // can bootstrap capability checks. Task dispatch still requires readiness.
    browserHost.autoConnect();
    desktopCapability?.changed();
  });
  return browserHostPreparation;
}
