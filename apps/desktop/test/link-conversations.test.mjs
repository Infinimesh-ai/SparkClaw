import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { ClientStore } from "../src/main/client-store.mjs";
import { LinkConversations } from "../src/main/link-conversations.mjs";
import { LinkError } from "../src/main/link-transport.mjs";
import { fakeBackend, until } from "./link-fakes.mjs";

const scope = { deployment_id: "sparkclaw-host", owner_id: "owner", client_id: "link-desktop-1" };

async function fixture() {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "link-conversations-"));
  const store = new ClientStore(path.join(directory, "workbench"));
  const backend = fakeBackend();
  const link = new EventEmitter();
  link.online = true;
  link.request = async (op, params) => {
    if (!link.online) throw new LinkError("backend_unavailable", "The backend is unreachable", true, true);
    try { return structuredClone(await backend.request(op, structuredClone(params))); }
    catch (error) { throw error instanceof LinkError || !error.code ? error : new LinkError(error.code, error.message, error.retryable, error.notSent); }
  };
  const auth = { link, status: { state: "connected" } };
  let changes = 0;
  const terminal = [];
  const conversations = new LinkConversations({ auth, store, getIdentity: () => scope, onChange: () => changes++, onTaskTerminal: (binding, reason) => terminal.push(reason) });
  const run = (sessionID, runID, kind, extra = {}) => link.emit("event", { type: "event", topic: "run", subscription: `run:${sessionID}`, data: { session_id: sessionID, run_id: runID, kind, ...extra } });
  return { store, backend, link, auth, conversations, run, terminal, changes: () => changes };
}

test("sync mirrors headers by cursor: new, renamed, archived and deleted elsewhere", async () => {
  const f = await fixture();
  const a = f.backend.createSession("Trip plan"), b = f.backend.createSession("Mail triage");
  for (let i = 0; i < 3; i++) f.backend.createSession(`Extra ${i}`);
  await f.conversations.sync();
  assert.equal(f.store.list(scope).length, 5);
  assert.ok(f.store.linkCursor(scope) > 0, "the cursor is persisted");
  const before = f.backend.calls.filter(c => c.op === "sync.changes").length;
  f.backend.sessions.get(a.id).title = "Trip plan (final)"; f.backend.touchSession(a.id);
  f.backend.sessions.get(b.id).archived = true; f.backend.touchSession(b.id);
  await f.conversations.sync();
  const cursorCall = f.backend.calls.filter(c => c.op === "sync.changes")[before];
  assert.ok(cursorCall.params.cursor > 0, "the next sync starts at the saved cursor");
  const rows = f.store.list(scope);
  assert.ok(rows.some(r => r.title === "Trip plan (final)"));
  const bLocal = f.store.linkConversationByRemote(scope, b.id).conversation_id;
  assert.deepEqual(f.conversations.archivedIDs(scope), [bLocal]);
  f.backend.deleteSession(a.id);
  f.link.emit("event", { type: "event", topic: "sync", data: { cursor: 200 } });
  await until(() => f.store.list(scope).length === 4);
  assert.ok(!f.store.list(scope).some(r => r.title.startsWith("Trip plan")), "a conversation deleted elsewhere disappears");
  f.store.close();
});

test("opening a conversation shows the cache, then fetches the latest page and older pages on demand", async () => {
  const f = await fixture();
  const s = f.backend.createSession("Long");
  for (let i = 0; i < 45; i++) f.backend.addMessage(s.id, i % 2 ? "assistant" : "user", `message ${i}`);
  await f.conversations.sync();
  const id = f.store.linkConversationByRemote(scope, s.id).conversation_id;
  assert.equal(f.store.read(scope, id).messages.length, 0, "headers only until the conversation is opened");
  f.conversations.touch(scope, id);
  await until(() => f.store.read(scope, id).messages.length === 30);
  const page = f.store.read(scope, id);
  assert.equal(page.messages[0].content, "message 15");
  assert.equal(page.messages.at(-1).content, "message 44");
  assert.equal(page.has_older, true);
  assert.deepEqual(await f.conversations.loadOlder(scope, id), { has_older: false });
  const all = f.store.read(scope, id).messages;
  assert.equal(all.length, 45);
  assert.deepEqual(all.slice(0, 2).map(m => m.content), ["message 0", "message 1"], "older pages keep sequence order");
  f.backend.addMessage(s.id, "assistant", "from the phone");
  await f.conversations.sync();
  f.conversations.touch(scope, id);
  await until(() => f.store.read(scope, id).messages.at(-1).content === "from the phone");
  assert.ok(f.backend.calls.some(c => c.op === "session.messages" && c.params.after_seq === 45), "only messages after the cache are fetched");
  f.store.close();
});

test("a task is sent with message.send, streams its preview from run events and completes with the stored reply", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "New conversation", true);
  assert.ok(f.backend.calls.find(c => c.op === "session.create").params.client_request_id);
  const file = f.store.saveFile(scope, created.id, "note.txt", new Uint8Array(Buffer.from("hello attachment")));
  const uploads = [];
  f.backend.handlers["object.upload.begin"] = (p) => { uploads.push(p); return { upload_id: "up_1", received: 0, chunk_size: 262144 }; };
  f.backend.handlers["object.upload.chunk"] = (p) => { assert.equal(Buffer.from(p.data, "base64").toString(), "hello attachment"); return { upload_id: "up_1", received: 16, chunk_size: 262144 }; };
  f.backend.handlers["object.upload.commit"] = () => ({ upload_id: "up_1", received: 16, object_id: "ws_obj1" });
  const task = f.store.enqueue(scope, created.id, "Summarize the note", [file.id], undefined, undefined, undefined, true);
  f.store.markLinkRename(scope, created.id, true);
  const sent = await f.conversations.submit(scope, task.request_id);
  assert.equal(sent.status, "running");
  const send = f.backend.calls.find(c => c.op === "message.send");
  assert.equal(send.params.client_message_id, task.request_id, "the task's request id is the client message id");
  assert.deepEqual(send.params.attachments, [{ object_id: "ws_obj1", name: "note.txt", size: 16, content_type: "text/plain", sha256: uploads[0].sha256 }]);
  assert.ok(f.backend.calls.findIndex(c => c.op === "run.subscribe") < f.backend.calls.findIndex(c => c.op === "message.send"), "subscribed before sending");
  assert.equal(f.backend.calls.find(c => c.op === "session.rename").params.title, "Summarize the note", "the automatic title reaches the backend");
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  f.run(remote, runID, "delta", { text: "The note " });
  f.run(remote, runID, "delta", { text: "says hello." });
  assert.equal(f.conversations.progressContent(scope, task.request_id), "The note says hello.");
  const reply = f.backend.addMessage(remote, "assistant", "The note says hello.", { run_id: runID });
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "completed", final_message: reply } });
  await until(() => f.store.linkTask(scope, task.request_id).status === "delivered");
  const content = f.store.read(scope, created.id);
  assert.deepEqual(content.messages.map(m => [m.role, m.content]), [["user", "Summarize the note"], ["assistant", "The note says hello."]]);
  assert.equal(content.messages[1].request_id, task.request_id, "the reply replaces the in-progress row of its task");
  assert.equal(content.messages[0].attachments.length, 1, "the local attachment stays with the confirmed user message");
  assert.equal(f.conversations.progressContent(scope, task.request_id), undefined);
  await f.conversations.refreshMessages(scope, created.id);
  assert.equal(f.store.read(scope, created.id).messages.length, 2, "the backend copies of both messages are not duplicated");
  assert.deepEqual(f.terminal, ["task_ended"]);
  f.store.close();
});

test("a run's browser work is bound to the backend conversation and run, which map back to the local task", async () => {
  const f = await fixture();
  const ended = [];
  f.conversations.onTaskTerminal = (binding, reason) => ended.push({ binding, reason });
  const created = await f.conversations.create(scope, "Browse", true);
  const task = f.store.enqueue(scope, created.id, "Open example.com", [], undefined, undefined, undefined, true);
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  // The Gateway's binding for this run's browser commands.
  const gateway = { owner_id: scope.owner_id, client_id: scope.client_id, installation_id: f.store.installationID,
    local_conversation_id: remote, local_task_id: runID, lease_id: "lease_1" };
  const local = f.store.localBrowserBinding(scope, gateway);
  assert.equal(local.local_conversation_id, created.id);
  assert.equal(local.local_task_id, task.id);
  assert.equal(local.lease_id, "lease_1");
  assert.equal(f.store.browserTaskEnded(scope, local.local_task_id), false, "a running task's browser work continues");
  assert.equal(f.store.localBrowserBinding(scope, { ...gateway, local_conversation_id: "s_other" }), null, "another conversation's run does not map");
  assert.equal(f.store.localBrowserBinding(scope, { ...gateway, local_task_id: "run_elsewhere" }), null, "a run this desktop did not start does not map");
  const localBinding = { ...gateway, local_conversation_id: created.id, local_task_id: task.id };
  assert.equal(f.store.localBrowserBinding(scope, localBinding), localBinding, "local identifiers are kept");
  const reply = f.backend.addMessage(remote, "assistant", "Opened.", { run_id: runID });
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "completed", final_message: reply } });
  await until(() => ended.length === 1);
  assert.deepEqual(ended[0], { reason: "task_ended", binding: { owner_id: scope.owner_id, client_id: scope.client_id,
    installation_id: f.store.installationID, local_conversation_id: remote, local_task_id: runID } }, "the end names the run the Gateway bound");
  assert.equal(f.store.browserTaskEnded(scope, local.local_task_id), true);
  f.store.close();
});

test("a login pause releases only the originating run's browser while its workflow waits", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Browser login", true);
  const task = f.store.enqueue(scope, created.id, "Open protected page");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const status = { session_id: remote, run_id: runID, state: "approval_pending" };
  f.run(remote, runID, "final", { status });
  assert.deepEqual(f.terminal, []);
  f.run(remote, runID, "final", { status: { ...status, browser_login_pending: true } });
  assert.deepEqual(f.terminal, ["browser_login_pending"]);
  assert.equal(f.store.linkTask(scope, task.request_id).status, "approval_pending");
  f.store.close();
});

test("the local schedule display is declared with the message and its client action is kept", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "New conversation", true);
  const task = f.store.enqueue(scope, created.id, "显示明天的日程");
  await f.conversations.submit(scope, task.request_id);
  const presentation = f.backend.calls.find(c => c.op === "message.send").params.client_presentation;
  assert.equal(presentation.schedule_show, true);
  assert.equal(presentation.local_conversation_id, created.id, "the action names the desktop's own conversation");
  assert.ok(Number.isFinite(Date.parse(presentation.requested_at)) && presentation.timezone);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const reply = f.backend.addMessage(remote, "assistant", "已请求在当前桌面打开本机日程。", { run_id: runID });
  const action = { schema_version: 1, type: "schedule.show", action_id: task.request_id, request_id: task.request_id, local_conversation_id: created.id,
    timezone: presentation.timezone, date_start: "2026-10-31", date_end: "2026-11-01", expires_at: new Date(Date.now() + 300000).toISOString() };
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "completed", final_message: { ...reply, extra: { client_action: action } } } });
  await until(() => f.store.linkTask(scope, task.request_id).status === "delivered");
  const actions = f.store.read(scope, created.id).client_actions;
  assert.equal(actions.length, 1);
  assert.equal(actions[0].request_id, task.request_id);
  f.store.close();
});

test("an unsent message fails at once and is not queued", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Busy", false);
  f.backend.handlers["message.send"] = () => { throw new LinkError("busy", "another message is running"); };
  const task = f.store.enqueue(scope, created.id, "Second message");
  await assert.rejects(f.conversations.submit(scope, task.request_id), /still running/u);
  const content = f.store.read(scope, created.id);
  assert.equal(content.tasks[0].status, "failed");
  assert.match(content.messages.at(-1).content, /Not sent/u);
  f.link.online = false;
  const offline = f.store.enqueue(scope, created.id, "Offline message");
  await assert.rejects(f.conversations.submit(scope, offline.request_id), /offline/u);
  assert.equal(f.backend.calls.filter(c => c.op === "message.send").length, 1, "nothing was sent while offline");
  await assert.rejects(f.conversations.create(scope, "x"), /offline/u);
  f.store.close();
});

test("approvals map onto the original decision contract and resolve on the backend", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Approval", false);
  const task = f.store.enqueue(scope, created.id, "Send the mail");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const approval = { id: "ap_1", session_id: remote, run_id: runID, title: "Send mail", status: "pending", tool_name: "mail.send", created_at: new Date().toISOString(),
    detail: { arguments: { to: "a@example.com" }, input_form: undefined } };
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "approval_pending", pending_approvals: [approval] } });
  await until(() => f.store.linkTask(scope, task.request_id).status === "approval_pending");
  const [local] = f.conversations.approvals(scope, task.request_id);
  assert.equal(local.approval_id, "ap_1"); assert.equal(local.tool, "mail.send"); assert.deepEqual(local.arguments, { to: "a@example.com" });
  assert.equal(local.state, "pending"); assert.equal(local.actionable, true);
  await assert.rejects(f.conversations.decideApproval(scope, task.request_id, "ap_1", "0".repeat(64), "approve"), /digest/u);
  const resolves = [];
  f.backend.handlers["approval.resolve"] = (p) => { resolves.push(p); return { approval: { ...approval, status: "approved" } }; };
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "running" });
  assert.deepEqual(await f.conversations.decideApproval(scope, task.request_id, "ap_1", local.digest, "approve"), { resolved: true });
  assert.equal(resolves[0].decision, "approve");
  assert.match(resolves[0].idempotency_key, /^[a-f0-9-]{36}$/u);
  assert.equal(f.store.linkTask(scope, task.request_id).status, "running");
  f.store.close();
});

test("form answers go to the backend with the form's digest and schema version", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Form", false);
  const task = f.store.enqueue(scope, created.id, "Cancel the water reminder");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const form = { schema_version: 1, entries: [{ id: "schedule", label: "Which reminder?", fields: [{ name: "target", type: "select", label: "Reminder", required: true,
    options: [{ label: "9:00", value: "rem_a" }, { label: "15:00", value: "rem_b" }] }] }] };
  const approval = { id: "ap_form", session_id: remote, run_id: runID, title: "Which reminder?", status: "pending", tool_name: "notify.ask_approval", created_at: new Date(Date.now() - 3600000).toISOString(),
    detail: { arguments: {}, input_form: form, input_form_digest: "f".repeat(64) } };
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "approval_pending", pending_approvals: [approval] } });
  await until(() => f.store.linkTask(scope, task.request_id).status === "approval_pending");
  const [local] = f.conversations.approvals(scope, task.request_id);
  assert.deepEqual(local.input_form, form);
  assert.equal(local.expires_at, undefined, "the gateway did not give this form a deadline");
  const resolves = [];
  f.backend.handlers["approval.resolve"] = (p) => { resolves.push(p); throw new LinkError("conflict", "invalid form", false, true); };
  const refused = await f.conversations.decideApproval(scope, task.request_id, "ap_form", local.digest, "approve", { schedule: { target: "rem_a" } });
  assert.deepEqual(refused, { resolved: false, not_sent: true });
  const [retry] = f.conversations.approvals(scope, task.request_id);
  assert.equal(retry.actionable, true);
  assert.equal(retry.decision, null);
  f.backend.handlers["approval.resolve"] = (p) => { resolves.push(p); return { approval: { ...approval, status: "approved" } }; };
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "running" });
  await f.conversations.decideApproval(scope, task.request_id, "ap_form", local.digest, "approve", { schedule: { target: "rem_b" } });
  assert.equal(resolves[0].idempotency_key, resolves[1].idempotency_key);
  assert.deepEqual(resolves[1].inputs, { digest: "f".repeat(64), input_schema_version: 1, inputs: { schedule: { target: "rem_b" } } });
  f.store.close();
});

test("reconnecting reconciles runs in progress through run.status and the stored reply", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Reconnect", false);
  const task = f.store.enqueue(scope, created.id, "Long job");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  f.link.emit("state", { path: "" });
  const reply = f.backend.addMessage(remote, "assistant", "Done while offline", { run_id: runID });
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "completed", final_message: reply });
  await f.conversations.reconcilePending();
  assert.equal(f.store.linkTask(scope, task.request_id).status, "delivered");
  assert.equal(f.store.read(scope, created.id).messages.at(-1).content, "Done while offline");
  f.store.close();
});

test("rename, archive and delete go to the backend first; generated files download on demand", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Files", false);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  f.backend.addMessage(remote, "assistant", "Here is your report", { attachments: [{ object_id: "ws_report", name: "report.txt", size: 6, content_type: "text/plain" }] });
  await f.conversations.refreshMessages(scope, created.id);
  const attachment = f.store.read(scope, created.id).messages[0].attachments[0];
  assert.equal(attachment.name, "report.txt");
  f.backend.handlers["object.read"] = (p) => ({ object: { object_id: p.object_id, name: "report.txt", size: 6 }, offset: p.offset, data: Buffer.from("report").toString("base64"), eof: true });
  await f.conversations.ensureFile(scope, attachment.artifact_id);
  assert.equal(Buffer.from(f.store.file(scope, attachment.artifact_id).content).toString(), "report");
  assert.equal(f.store.read(scope, created.id).messages[0].attachments.length, 1, "a downloaded file is listed once");
  await f.conversations.rename(scope, created.id, "Quarterly files");
  assert.equal(f.backend.sessions.get(remote).title, "Quarterly files");
  await f.conversations.archive(scope, created.id, true);
  assert.equal(f.backend.sessions.get(remote).archived, true);
  assert.deepEqual(f.conversations.archivedIDs(scope), [created.id]);
  assert.deepEqual(await f.conversations.remove(scope, created.id), { deleted: true });
  assert.equal(f.backend.sessions.get(remote).deleted, true);
  f.link.online = false;
  const other = f.store.list(scope);
  assert.equal(other.length, 0);
  f.store.close();
});

test("cutover clears old local conversations once and keeps the welcome draft", async () => {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "link-cutover-"));
  const store = new ClientStore(path.join(directory, "workbench"));
  const old = { deployment_id: "old-deployment", owner_id: "owner", client_id: "old-client" };
  const conversation = store.create(old, "Old local conversation");
  store.saveFile(old, conversation.id, "old.txt", new Uint8Array([1, 2, 3]));
  store.enqueue(old, conversation.id, "old question");
  store.saveDraft(old, "", "unsent welcome text", [], 0);
  assert.equal(store.linkCutover(scope), true);
  assert.equal(store.list(old).length, 0);
  assert.equal(store.listFiles(old).length, 0);
  assert.equal(store.draft(scope, "").content, "unsent welcome text");
  assert.equal(store.linkCutover(scope), false, "only once");
  store.close();
});

test("a device-scoped feed clears the cache once and syncs again from the start", async () => {
  const f = await fixture();
  const shared = f.backend.createSession("Seen before the scope");
  await f.conversations.sync();
  assert.equal(f.store.list(scope).length, 1);
  f.store.saveDraft(scope, "", "unsent welcome text", [], 0);
  // The backend now answers only this device's conversations.
  f.backend.deleteSession(shared.id);
  f.backend.sessions.delete(shared.id);
  const own = f.backend.createSession("Created on this desktop");
  f.backend.scope = "device";
  const before = f.backend.calls.filter(c => c.op === "sync.changes").length;
  await f.conversations.sync();
  const calls = f.backend.calls.filter(c => c.op === "sync.changes").slice(before);
  assert.ok(calls[0].params.cursor > 0 && calls[1].params.cursor === 0, "the feed is read again from cursor 0");
  assert.deepEqual(f.store.list(scope).map(c => c.title), ["Created on this desktop"]);
  assert.ok(f.store.linkConversationByRemote(scope, own.id));
  assert.equal(f.store.draft(scope, "").content, "unsent welcome text", "the welcome draft is kept");
  const again = f.backend.calls.filter(c => c.op === "sync.changes").length;
  await f.conversations.sync();
  assert.ok(f.backend.calls.filter(c => c.op === "sync.changes").slice(again).every(c => c.params.cursor > 0), "the cache is cleared only once");
  assert.equal(f.store.list(scope).length, 1);
  f.store.close();
});

test("a path switch during a run subscribes again and the stream continues", async () => {
  const f = await fixture();
  f.conversations.start();
  await until(() => f.backend.calls.some(c => c.op === "sync.changes"));
  const created = await f.conversations.create(scope, "Switch", false);
  const task = f.store.enqueue(scope, created.id, "Long answer");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  f.run(remote, runID, "delta", { text: "one ", seq: 1 });
  f.run(remote, runID, "delta", { text: "two ", seq: 2 });
  assert.equal(f.conversations.progressContent(scope, task.request_id), "one two ");
  f.backend.handlers["run.subscribe"] = (p) => ({ subscription: `run:${p.session_id}`, status: { session_id: p.session_id, run_id: runID, state: "running", preview: "one two ", seq: 2 } });
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "running", preview: "one two ", seq: 2 });
  const before = f.backend.calls.filter(c => c.op === "run.subscribe").length;
  f.link.emit("state", { path: "iscp", previous: "lan" });
  await until(() => f.backend.calls.filter(c => c.op === "run.subscribe").length > before);
  await until(() => f.backend.calls.some(c => c.op === "run.status"));
  f.run(remote, runID, "delta", { text: "three", seq: 3 });
  assert.equal(f.conversations.progressContent(scope, task.request_id), "one two three", "the stream continues on the new path");
  f.store.close();
});

test("run events apply in seq order: a repeat is dropped and a gap reads the run back", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Order", false);
  const task = f.store.enqueue(scope, created.id, "Count");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  f.run(remote, runID, "delta", { text: "a", seq: 1 });
  f.run(remote, runID, "delta", { text: "a", seq: 1 });
  assert.equal(f.conversations.progressContent(scope, task.request_id), "a", "the same event over a second path counts once");
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "running", preview: "abc", seq: 3 });
  f.run(remote, runID, "delta", { text: "c", seq: 3 });
  await until(() => f.conversations.progressContent(scope, task.request_id) === "abc");
  f.run(remote, runID, "delta", { text: "d", seq: 4 });
  assert.equal(f.conversations.progressContent(scope, task.request_id), "abcd");
  f.store.close();
});

test("only not_sent marks a message unsent; a lost reply is retried with its attachments", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Lost reply", false);
  const file = f.store.saveFile(scope, created.id, "a.txt", new Uint8Array(Buffer.from("abc")));
  f.backend.handlers["object.upload.begin"] = () => ({ upload_id: "up_1", received: 3, chunk_size: 262144, object_id: "ws_a" });
  // The backend admits the message, then the reply is lost.
  let lose = true;
  f.backend.handlers["message.send"] = (p) => {
    const prior = f.backend.messages.get(p.session_id).find(m => m.client_message_id === p.client_message_id);
    if (prior) { assert.deepEqual(p.attachments, prior.attachments, "the retry digests like the original"); return { message: prior, run_id: prior.run_id, replayed: true }; }
    const user = f.backend.addMessage(p.session_id, "user", p.content, { client_message_id: p.client_message_id, attachments: p.attachments, run_id: "run_lost" });
    if (lose) { lose = false; throw new LinkError("backend_unavailable", "the reply did not arrive", true, false); }
    return { message: user, run_id: user.run_id };
  };
  f.backend.runStatus = () => ({ session_id: f.store.linkConversation(scope, created.id).remote_id, run_id: "run_lost", state: "running" });
  const task = f.store.enqueue(scope, created.id, "With a file", [file.id]);
  await assert.rejects(f.conversations.submit(scope, task.request_id));
  assert.equal(f.store.linkTask(scope, task.request_id).status, "submission_pending", "a sent request without a reply is not marked unsent");
  await f.conversations.reconcilePending();
  const sends = f.backend.calls.filter(c => c.op === "message.send");
  assert.equal(sends.length, 2);
  assert.deepEqual(sends[1].params.attachments, sends[0].params.attachments, "the retry carries the original attachments");
  assert.equal(sends[1].params.client_message_id, task.request_id);
  assert.equal(sends[1].params.replay_only, true, "the retry only learns the outcome");
  assert.equal(f.store.linkTask(scope, task.request_id).run_id, "run_lost", "the retry adopts the original run");
  assert.equal(f.store.linkTask(scope, task.request_id).status, "running");

  // A send whose original never arrived is reported not sent, not run late.
  f.backend.handlers["message.send"] = (p) => {
    if (!p.replay_only) throw new LinkError("timeout", "no reply in time", true, false);
    throw Object.assign(new Error("this message never reached the backend"), { code: "not_found", notSent: true });
  };
  const lost = f.store.enqueue(scope, created.id, "Lost before arrival");
  await assert.rejects(f.conversations.submit(scope, lost.request_id));
  await f.conversations.reconcilePending();
  assert.equal(f.store.linkTask(scope, lost.request_id).status, "failed");
  assert.match(f.store.read(scope, created.id).messages.at(-1).content, /never reached the backend/u);

  f.backend.handlers["message.send"] = () => { throw new LinkError("backend_unavailable", "connection lost before the reply", true, true); };
  const second = f.store.enqueue(scope, created.id, "Not delivered");
  await assert.rejects(f.conversations.submit(scope, second.request_id), /offline/u);
  assert.equal(f.store.linkTask(scope, second.request_id).status, "failed", "not_sent decides, not the message text");
  f.store.close();
});

test("approving a browser handoff returns the owner's pages before the decision and takes them back when the run pauses", async () => {
  const f = await fixture();
  const returned = [], ended = [];
  f.conversations.onHandoffReturned = (binding, taskID) => { returned.push({ binding, taskID }); return 1; };
  f.conversations.onTaskTerminal = (binding, reason) => ended.push({ binding, reason });
  const created = await f.conversations.create(scope, "Handoff", false);
  const task = f.store.enqueue(scope, created.id, "点击当前页面的发送按钮");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const approval = { id: "ap_handoff", session_id: remote, run_id: runID, title: "“发送”无法撤销，请在浏览器中自己操作", status: "pending",
    tool_name: "notify.ask_approval", created_at: new Date().toISOString(),
    detail: { arguments: { summary: "s", reason: "r", input_context: { kind: "browser_handoff" } }, presentation: { kind: "browser_handoff" } } };
  const paused = { session_id: remote, run_id: runID, state: "approval_pending", browser_login_pending: true, pending_approvals: [approval] };
  f.run(remote, runID, "final", { status: paused });
  await until(() => f.store.linkTask(scope, task.request_id).status === "approval_pending");
  assert.deepEqual(ended.map(e => e.reason), ["browser_login_pending"], "the pause hands the pages to the owner");
  const [local] = f.conversations.approvals(scope, task.request_id);
  assert.equal(local.presentation_kind, "browser_handoff");

  // A decision that never reached the backend gives the pages back to the owner.
  f.backend.handlers["approval.resolve"] = () => { throw new LinkError("backend_unavailable", "down", true, true); };
  await assert.rejects(f.conversations.decideApproval(scope, task.request_id, "ap_handoff", local.digest, "approve"));
  assert.equal(returned.length, 1);
  assert.equal(returned[0].taskID, "ap_handoff");
  assert.equal(returned[0].binding.local_task_id, runID, "the first return takes the paused run's pages");
  assert.deepEqual(ended.at(-1), { reason: "browser_handoff_not_sent", binding: { ...returned[0].binding, local_task_id: "ap_handoff" } });

  const order = [];
  f.conversations.onHandoffReturned = (binding, taskID) => { order.push("returned"); returned.push({ binding, taskID }); return 1; };
  f.backend.handlers["approval.resolve"] = () => { order.push("resolved"); return { approval: { ...approval, status: "approved" } }; };
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "running" });
  assert.deepEqual(await f.conversations.decideApproval(scope, task.request_id, "ap_handoff", local.digest, "approve"), { resolved: true });
  assert.deepEqual(order, ["returned", "resolved"], "the pages are back with the agent before the run resumes");
  assert.equal(returned.at(-1).binding.local_task_id, "ap_handoff", "a later return takes the pages from the last return's binding");
  const approvalBinding = { ...returned.at(-1).binding, local_task_id: "ap_handoff" };
  assert.deepEqual(f.conversations.handoffTask(scope, approvalBinding),
    { binding: { ...approvalBinding, local_conversation_id: created.id, local_task_id: task.id }, active: true },
    "the resumed run's pages stay under the local conversation and task");
  assert.equal(f.conversations.handoffTask(scope, { ...approvalBinding, local_task_id: "ap_other" }), null);

  // The resumed run pauses for the owner again: the returned pages go back.
  const before = ended.length;
  f.run(remote, runID, "final", { status: { ...paused, pending_approvals: [{ ...approval, id: "ap_handoff_2" }] } });
  await until(() => ended.length > before);
  assert.equal(ended.at(-1).binding.local_task_id, "ap_handoff");
  assert.equal(ended.at(-1).reason, "browser_login_pending");
  assert.equal(f.conversations.handoffTask(scope, approvalBinding).active, false, "a paused run no longer drives the pages");
  f.store.close();
});

test("the browser's control swap button hands back the pages of a run that waits on a browser handoff", async () => {
  const f = await fixture();
  const returned = [];
  f.conversations.onHandoffReturned = (binding, taskID) => { returned.push({ binding, taskID }); return 1; };
  const created = await f.conversations.create(scope, "Takeover", false);
  const task = f.store.enqueue(scope, created.id, "在当前页面填写姓名");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const pageBinding = { owner_id: scope.owner_id, client_id: scope.client_id, installation_id: f.store.installationID,
    local_conversation_id: remote, local_task_id: runID, connection_epoch: "epoch" };
  assert.equal(f.conversations.pendingBrowserHandoff(scope, pageBinding), null);
  assert.equal(f.conversations.browserRunActive(scope, pageBinding), true, "the run the owner took the page from is still on its way to its pause");
  assert.equal(await f.conversations.returnBrowserControl(scope, pageBinding), false, "nothing to hand back before the run pauses");

  const approval = { id: "ap_takeover", session_id: remote, run_id: runID, title: "你已接管浏览器页面", status: "pending",
    tool_name: "notify.ask_approval", created_at: new Date().toISOString(),
    detail: { arguments: { summary: "s", reason: "r", input_context: { kind: "browser_handoff", handoff_reason: "owner_takeover" } }, presentation: { kind: "browser_handoff" } } };
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "approval_pending", browser_login_pending: true, pending_approvals: [approval] } });
  await until(() => f.store.linkTask(scope, task.request_id).status === "approval_pending");
  const pending = f.conversations.pendingBrowserHandoff(scope, pageBinding);
  assert.equal(pending?.approval.approval_id, "ap_takeover");
  assert.equal(f.conversations.pendingBrowserHandoff(scope, { ...pageBinding, local_task_id: "run_other" }), null);

  let resolved;
  f.backend.handlers["approval.resolve"] = (p) => { resolved = p; return { approval: { ...approval, status: "approved" } }; };
  f.backend.runStatus = () => ({ session_id: remote, run_id: runID, state: "running" });
  assert.equal(await f.conversations.returnBrowserControl(scope, pageBinding), true);
  assert.equal(resolved.approval_id, "ap_takeover");
  assert.equal(resolved.decision, "approve", "handing control back is the approval box's 已完成");
  assert.equal(returned.at(-1).taskID, "ap_takeover", "the pages go back to the run under the handoff's binding");
  assert.equal(f.conversations.pendingBrowserHandoff(scope, pageBinding), null);
  f.store.close();
});

test("a lost form receipt stays uncertain until the run reaches a terminal state", async () => {
  const f = await fixture();
  const created = await f.conversations.create(scope, "Form", false);
  const task = f.store.enqueue(scope, created.id, "Pick");
  await f.conversations.submit(scope, task.request_id);
  const remote = f.store.linkConversation(scope, created.id).remote_id;
  const runID = f.store.linkTask(scope, task.request_id).run_id;
  const expires = new Date(Date.now() + 60000).toISOString();
  const approval = { id: "ap_form", run_id: runID, status: "pending", expires_at: expires,
    detail: { input_form: { schema_version: 1 }, input_form_digest: "a".repeat(64) } };
  const status = { session_id: remote, run_id: runID, state: "approval_pending", pending_approvals: [approval] };
  f.run(remote, runID, "final", { status });
  const approvals = () => f.conversations.approvals(scope, task.request_id);
  await until(() => approvals().length === 1);
  const [local] = approvals();
  assert.equal(local.expires_at, expires);
  approval.detail.input_form_digest = "b".repeat(64);
  f.run(remote, runID, "final", { status });
  await until(() => approvals()[0].digest !== local.digest);
  await assert.rejects(f.conversations.decideApproval(scope, task.request_id, approval.id, local.digest, "approve", {}), /digest mismatch/);
  f.backend.handlers["approval.resolve"] = () => { throw new LinkError("backend_unavailable", "reply lost", true); };
  const [current] = approvals();
  await assert.rejects(f.conversations.decideApproval(scope, task.request_id, approval.id, current.digest, "approve", {}));
  assert.equal(approvals()[0].state, "decision_unknown");
  assert.equal(approvals()[0].actionable, false);
  await assert.rejects(f.conversations.decideApproval(scope, task.request_id, approval.id, current.digest, "reject"), /cannot be changed/);
  f.run(remote, runID, "final", { status: { session_id: remote, run_id: runID, state: "blocked" } });
  await until(() => approvals().length === 0);
  f.store.close();
});
