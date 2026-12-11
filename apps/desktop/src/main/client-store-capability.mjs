import crypto from "node:crypto";
import { filterLocalSchedules } from "./schedule-presentation.mjs";
import { localContentType } from "./client-store.mjs";
import { ignoreError } from "./diagnostics.mjs";
const CHANNEL = "sparkclaw-client-store:invoke";

export class ClientStoreCapability {
  // conversations, when present, makes the backend authoritative: create,
  // rename, delete and archive go to it first and reads refresh the cache.
  constructor({ ipcMain, window, store, execution, schedules, conversations, getIdentity, exportFile, getCapabilities = () => undefined }) {
    Object.assign(this, { ipcMain, window, store, execution, schedules, conversations, getIdentity, exportFile, getCapabilities });
  }
  start() {
    this.ipcMain.handle(CHANNEL, (event, request) => this.dispatch(event, request));
    return this;
  }
  close() { this.ipcMain.removeHandler(CHANNEL); }

  async dispatch(event, request) {
    const frame = event.senderFrame;
    let url;
    try { url = frame ? new URL(frame.url) : null; } catch { url = null; }
    if (event.sender !== this.window.webContents || frame !== this.window.webContents.mainFrame ||
        !url || url.protocol !== "sparkclaw-app:" || url.hostname !== "workbench" || url.username || url.password) {
      throw new Error("ClientStore sender is not trusted");
    }
    const identity = this.getIdentity();
    if (!identity) throw new Error("ClientStore is locked; sign in to this backend first");
    if (!request || typeof request !== "object" || Array.isArray(request) || request.schema_version !== 1) {
      throw new Error("Invalid ClientStore request");
    }
    const capabilities = this.getCapabilities();
    if (capabilities?.files === false && ["saveFile", "exportFile", "listFiles", "readFile"].includes(request.operation)) throw new Error("Files are unavailable through this transport");
    if (capabilities?.approvals === false && request.operation === "decideApproval") throw new Error("Approvals are unavailable through this transport");
    const scope = { deployment_id: identity.deployment_id, owner_id: identity.owner_id, client_id: identity.client_id };
    const draftScope = crypto.createHash("sha256").update(JSON.stringify(scope)).digest("hex");
    const draftResult = (value) => ({ ...value, scope_key: draftScope });
    const verifyDraftScope = () => { if (request.expected_scope !== draftScope) throw new Error("Draft authentication changed; reload this workbench"); };
    switch (request.operation) {
      case "list":
        keys(request, []);
        return this.store.list(scope);
      case "listFiles":
        keys(request, []);
        return this.store.listFiles(scope);
      case "create":
        keys(request, ["title", ...(Object.hasOwn(request, "auto_title") ? ["auto_title"] : [])]);
        if (Object.hasOwn(request, "auto_title") && typeof request.auto_title !== "boolean") throw new Error("Automatic conversation title flag is invalid");
        if (typeof request.title !== "string") throw new Error("Conversation title is invalid");
        if (this.conversations) return this.conversations.create(scope, request.title, request.auto_title ?? false);
        return this.store.create(scope, request.title, false, request.auto_title ?? false);
      case "remove":
        keys(request, ["conversation_id"]);
        if (this.conversations) return this.conversations.remove(scope, request.conversation_id);
        return this.store.remove(scope, request.conversation_id);
      case "rename":
        keys(request, ["conversation_id", "title"]);
        if (typeof request.title !== "string" || !request.title.trim()) throw new Error("Conversation title is empty");
        if (this.conversations) return this.conversations.rename(scope, request.conversation_id, request.title);
        return this.store.rename(scope, request.conversation_id, request.title);
      case "archive":
        keys(request, ["conversation_id", "archived"]);
        if (!this.conversations) throw new Error("Archiving is kept on this device");
        if (typeof request.archived !== "boolean") throw new Error("Archive flag is invalid");
        return this.conversations.archive(scope, request.conversation_id, request.archived);
      case "archivedIDs":
        keys(request, []);
        return this.conversations ? this.conversations.archivedIDs(scope) : null;
      case "loadOlder":
        keys(request, ["conversation_id"]);
        return this.conversations ? this.conversations.loadOlder(scope, request.conversation_id) : { has_older: false };
      case "read":
        keys(request, ["conversation_id"]);
        {
          const content = this.store.read(scope, request.conversation_id);
          this.conversations?.touch(scope, request.conversation_id);
          if (this.execution) content.tasks = content.tasks.map((task) => {
            const projection = this.execution.progressProjection?.(scope, task.request_id);
            const progress = typeof this.execution.progressProjection === "function" ? projection?.content : this.execution.progressContent?.(scope, task.request_id);
            return { ...task, approvals: this.execution.approvals(scope, task.request_id), ...(progress ? { progress_content: progress } : {}), ...(projection ? { progress_projection: projection } : {}) };
          });
          return content;
        }
      case "draft":
        keys(request, ["conversation_id"]);
        return draftResult(this.store.draft(scope, request.conversation_id));
      case "saveDraft":
        keys(request, ["conversation_id", "content", "local_file_ids", "revision", "expected_scope", ...(Object.hasOwn(request, "recording_request_id") ? ["recording_request_id"] : [])]);
        verifyDraftScope();
        return draftResult(this.store.saveDraft(scope, request.conversation_id, request.content, request.local_file_ids, request.revision, request.recording_request_id));
      case "recordingApplied":
        keys(request, ["conversation_id", "request_id", "expected_scope"]);
        verifyDraftScope();
        return this.store.recordingApplied(scope, request.conversation_id, request.request_id);
      case "moveWelcomeDraft":
        keys(request, ["conversation_id", "revision", "expected_scope"]);
        verifyDraftScope();
        {
          const moved = this.store.moveWelcomeDraft(scope, request.conversation_id, request.revision);
          return { source: draftResult(moved.source), draft: draftResult(moved.draft) };
        }
      case "enqueueDraft":
        keys(request, ["conversation_id", "draft_conversation_id", "revision", "expected_scope"]);
        verifyDraftScope();
        {
          const autoTitle = this.conversations && this.store.titlePending(scope, request.conversation_id);
          const queued = this.store.enqueueDraft(scope, request.conversation_id, request.draft_conversation_id, request.revision, capabilities?.files === true);
          if (autoTitle && this.store.linkConversation(scope, request.conversation_id)) this.store.markLinkRename(scope, request.conversation_id, true);
          return { ...queued, draft: draftResult(queued.draft) };
        }
      case "enqueue":
        keys(request, ["conversation_id", "content", ...(Object.hasOwn(request, "local_file_ids") ? ["local_file_ids"] : [])]);
        {
          const autoTitle = this.conversations && this.store.titlePending(scope, request.conversation_id);
          const task = this.store.enqueue(scope, request.conversation_id, request.content, request.local_file_ids, undefined, undefined, undefined, capabilities?.files === true);
          if (autoTitle && this.store.linkConversation(scope, request.conversation_id)) this.store.markLinkRename(scope, request.conversation_id, true);
          return task;
        }
      case "submit":
      case "reconcile":
      case "cancel":
        keys(request, ["request_id"]);
        if (!this.execution) throw new Error("Execution client is unavailable");
        return this.execution[request.operation](scope, request.request_id);
      case "decideApproval":
        keys(request, ["request_id", "approval_id", "digest", "decision", ...(Object.hasOwn(request, "inputs") ? ["inputs"] : [])]);
        if (!this.execution) throw new Error("Execution client is unavailable");
        return this.execution.decideApproval(scope, request.request_id, request.approval_id, request.digest, request.decision, request.inputs);
      case "scheduleCreate":
        keys(request, ["conversation_id", "content", "due_at", "interval_ms"]);
        if (!this.schedules) throw new Error("Schedule client is unavailable");
        return this.schedules.create(scope, request.conversation_id, request.content, request.due_at, request.interval_ms);
      case "listSchedules":
        keys(request, Object.hasOwn(request, "filter") ? ["filter"] : []);
        if (!this.schedules) throw new Error("Schedule client is unavailable");
        return filterLocalSchedules(this.schedules.list(scope), request.filter);
      case "beginSchedulePresentation": {
        keys(request, ["expected_scope"]);
        verifyDraftScope();
        const view = this.store.clientActions.beginView(scope);
        void this.execution?.flushPresentationReceipts(scope).catch(ignoreError("client-store-capability:execution.flushPresentationReceipts"));
        return view;
      }
      case "claimSchedulePresentation": {
        keys(request, ["request_id", "conversation_id", "expected_scope", "view_id"]);
        verifyDraftScope();
        this.store.clientActions.verifyView(scope, request.view_id);
        const action = this.store.clientActions.claim(scope, request.request_id, request.conversation_id);
        if (!action) return null;
        try {
          if (!this.schedules) throw new Error("Schedule client is unavailable");
          const filter = { date_start: action.date_start, date_end: action.date_end, timezone: action.timezone };
          return { action, schedules: filterLocalSchedules(this.schedules.list(scope), filter) };
        } catch (error) {
          this.store.clientActions.finish(scope, request.request_id, "failed");
          void this.execution?.flushPresentationReceipts(scope).catch(ignoreError("client-store-capability:execution.flushPresentationReceipts"));
          throw error;
        }
      }
      case "finishSchedulePresentation":
        keys(request, ["request_id", "status", "expected_scope", "view_id"]);
        verifyDraftScope();
        this.store.clientActions.verifyView(scope, request.view_id);
        this.store.clientActions.finish(scope, request.request_id, request.status);
        void this.execution?.flushPresentationReceipts(scope).catch(ignoreError("client-store-capability:execution.flushPresentationReceipts"));
        return { recorded: true };
      case "createScheduleRequest":
        keys(request, ["content", "timezone"]);
        if (!this.schedules) throw new Error("Schedule client is unavailable");
        return this.schedules.createRequest(scope, request.content, request.timezone);
      case "editSchedule":
        keys(request, ["request_id", "expected_version", "draft"]);
        if (!request.draft || typeof request.draft !== 'object' || Object.keys(request.draft).sort().join(',') !== 'dueTime,recurrence,text,timezone') throw new Error('Invalid schedule edit fields');
        if (!this.schedules) throw new Error("Schedule client is unavailable");
        return this.schedules.edit(scope, request.request_id, request.expected_version, request.draft);
      case "scheduleCheck":
      case "scheduleCancel":
      case "scheduleRunNow":
        keys(request, ["request_id"]);
        if (!this.schedules) throw new Error("Schedule client is unavailable");
        return this.schedules[{ scheduleCheck: "reconcile", scheduleCancel: "cancel", scheduleRunNow: "runNow" }[request.operation]](scope, request.request_id);
      case "saveFile":
        keys(request, ["conversation_id", "name", "bytes"]);
        return this.store.saveFile(scope, request.conversation_id, request.name, request.bytes);
      case "exportFile":
        keys(request, ["file_id"]);
        await this.conversations?.ensureFile(scope, request.file_id);
        return this.exportFile(this.store.file(scope, request.file_id));
      case "readFile":
        keys(request, ["file_id"]);
        {
          await this.conversations?.ensureFile(scope, request.file_id);
          const file = this.store.file(scope, request.file_id);
          return { name: file.name, content_type: localContentType(file.name), bytes: new Uint8Array(file.content) };
        }
      default:
        throw new Error("ClientStore operation is unavailable");
    }
  }
}

function keys(request, fields) {
  const expected = ["schema_version", "operation", ...fields].sort().join(",");
  if (Object.keys(request).sort().join(",") !== expected) throw new Error("Invalid ClientStore request fields");
}
