// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApprovalArguments, ComposerApproval } from "./composerApproval";
import { SessionComposerApprovals } from "./sessionComposerApprovals";
import { LocalComposerApprovals } from "../desktop/localComposerApprovals";
import { dictionaries } from "../i18n";
import type { Approval } from "../api/types";
import type { LocalTask } from "../desktop/clientStore";
import { supportedApprovalForm, type ApprovalInputForm } from "./approvalInputForm";

let host: HTMLDivElement, root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.useRealTimers(); vi.unstubAllGlobals(); });
const button = (choice: string) => host.querySelector<HTMLButtonElement>(`footer button[data-choice="${choice}"]`)!;
const label = (choice: string) => button(choice).querySelector("span")!.textContent;
const decideWith = (choice: string) => act(async () => button(choice)?.click());
const press = (key: string, init: KeyboardEventInit = {}, target: Element = host.querySelector("section")!) =>
  act(async () => { target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init })); });

it("sends nothing by itself, preserves a failed decision and retries only that choice", async () => {
  const decide = vi.fn().mockRejectedValueOnce(new Error("Receipt not confirmed")).mockResolvedValue(undefined);
  await act(async () => root.render(<ComposerApproval text={dictionaries.zh} summary="发送这封邮件？" details={<pre>Recipient and body</pre>} lockOnAttempt onDecide={decide} />));
  expect(host.querySelectorAll("footer button")).toHaveLength(2);
  expect(host.querySelector("details")!.open).toBe(true);
  expect(decide).not.toHaveBeenCalled();
  await decideWith("approve"); expect(decide).toHaveBeenCalledExactlyOnceWith("approve");
  expect(host.querySelector('[role="alert"]')?.textContent).toBe("Receipt not confirmed");
  expect(button("reject")).toBeNull();
  expect(label("approve")).toBe(dictionaries.zh.approval.composer.retry);
  await press("Escape"); expect(decide).toHaveBeenCalledTimes(1);
  await decideWith("approve");
  expect(decide.mock.calls).toEqual([["approve"], ["approve"]]);
  expect([...host.querySelectorAll<HTMLButtonElement>("footer button")].every(item => item.disabled)).toBe(true);
});

it("lets an unbound approval change its answer after a failed submission", async () => {
  const decide = vi.fn().mockRejectedValueOnce(new Error("Server error")).mockResolvedValue(undefined);
  await act(async () => root.render(<ComposerApproval text={dictionaries.en} summary="Run" details={null} onDecide={decide} />));
  await decideWith("approve");
  expect(host.querySelector('[role="alert"]')?.textContent).toBe("Server error");
  expect(button("reject").disabled).toBe(false);
  await decideWith("reject");
  expect(decide.mock.calls).toEqual([["approve"], ["reject"]]);
  expect(host.querySelector('[role="status"]')?.textContent).toBe("Decision received.");
});

it("expires without polling or a rerender and cannot submit a choice after expiry", async () => {
  vi.useFakeTimers(); vi.setSystemTime(new Date("2026-10-20T08:00:00Z"));
  const decide = vi.fn();
  await act(async () => root.render(<ComposerApproval text={dictionaries.en} summary="Edit file" details={null}
    expiresAt="2026-10-20T08:00:01Z" onDecide={decide} />));
  await act(async () => { vi.advanceTimersByTime(1001); });
  await decideWith("approve"); await press("Enter", { metaKey: true }); await press("Escape");
  expect(host.textContent).toContain("Approval expired");
  expect(decide).not.toHaveBeenCalled();
});

const approval = { id: "a", session_id: "first", status: "pending", summary: "Run the plan", source: "tool",
  arguments: { command: "echo hello" }, reason: "Approval required", resources: [], tool: "shell.exec",
  run_id: "run", tool_call_id: "call", risk: "dangerous", created_at: "" } satisfies Approval;

it("shows only the active session and pending requests; switching context decides only the shown one", async () => {
  const decide = vi.fn();
  const render = (sessionID: string) => act(async () => root.render(<SessionComposerApprovals key={sessionID}
    approvals={[approval, { ...approval, id: "other", session_id: "second" }, { ...approval, id: "resolved", status: "approved" }]}
    sessionID={sessionID} text={dictionaries.en} enabled onDecide={decide} />));
  await render("first"); expect(host.querySelectorAll("section")).toHaveLength(1);
  await render("second"); await decideWith("reject");
  expect(decide).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: "other", session_id: "second" }), "reject");
});

it("keeps both choices disabled offline, and permits rejecting an unavailable Happy plan", async () => {
  const decide = vi.fn();
  const render = (enabled: boolean) => act(async () => root.render(<SessionComposerApprovals
    approvals={[{ ...approval, source: "happy_team_plan", external_context: { provider: "happy", title: "Plan", goal_prompt: "Goal", plan_availability: "temporarily_unavailable" } }]}
    sessionID="first" text={dictionaries.en} enabled={enabled} onDecide={decide} />));
  await render(false); await decideWith("reject"); expect(decide).not.toHaveBeenCalled();
  await render(true);
  expect(button("approve").disabled).toBe(true);
  await decideWith("reject");
  expect(decide).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: "a" }), "reject");
});

it("disables unverified or unavailable local approvals and retires terminated task approvals", async () => {
  const decide = vi.fn();
  const task: LocalTask = { id: "t", request_id: "r", status: "running", created_at: "", approvals: [{
    approval_id: "a", digest: "d", state: "pending", tool: "browser.type", summary: "Type text", arguments: {},
    expires_at: new Date(Date.now() + 60000).toISOString(), actionable: true,
  }] };
  const render = (tasks: LocalTask[], enabled: boolean) => act(async () => root.render(<LocalComposerApprovals tasks={tasks} text={dictionaries.en} enabled={enabled} onDecide={decide} />));
  await render([task], false); await decideWith("approve"); expect(decide).not.toHaveBeenCalled();
  await render([task], true); await decideWith("approve");
  expect(decide).toHaveBeenCalledExactlyOnceWith(task, task.approvals![0], "approve");
  await render([{ ...task, termination_reason: "gateway_restart" }], true); expect(host.querySelector("section")).toBeNull();
});

it("describes workspace-data requests in the composer as the approval inbox does", async () => {
  const workspace = { ...approval, summary: "raw tool summary", reason: "raw reason", resources: ["/private/path"],
    presentation: { kind: "external_mcp_workspace_data_access", session_id: "first", requester: "AI", return_route: {}, scope: "single_operation" } } satisfies Approval;
  await act(async () => root.render(<SessionComposerApprovals approvals={[workspace]} sessionID="first" text={dictionaries.en} enabled onDecide={vi.fn()} />));
  expect(host.querySelector(".composerApprovalQuestion")?.textContent).toBe(dictionaries.en.approval.workspaceDataTitle);
  expect(host.textContent).toContain(dictionaries.en.approval.workspaceDataReason);
  expect(host.textContent).not.toContain("raw tool summary");
  expect(host.textContent).not.toContain("/private/path");
});

const completion = { schema_version: 1, entries: [
  { id: 'first', label: '布洛芬', summary: '24 粒，2027-05-31 到期', fields: [] },
  { id: 'second', label: '感冒灵', summary: '6 袋', fields: [{ name: 'expiry', label: '有效期', type: 'date_or_none' as const, required: true }] },
] };
it('collects missing batch fields once, preserves them offline, and freezes the original values on an uncertain submission', async () => {
  const decide = vi.fn().mockRejectedValueOnce(new Error('Receipt lost')).mockResolvedValue(undefined);
  const render = (offline = false) => act(async () => root.render(<ComposerApproval text={dictionaries.zh} summary="补全药品" details={null} lockOnAttempt
    inputForm={completion} unavailable={offline ? dictionaries.zh.approval.composer.offline : undefined} onDecide={decide} />));
  await render();
  expect(button("approve").disabled).toBe(true);
  expect(host.querySelectorAll('.approvalInputForm fieldset')).toHaveLength(2);
  const date = host.querySelector<HTMLInputElement>('input[type="date"]')!;
  await act(async () => { Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(date,'2028-01-31'); date.dispatchEvent(new Event('input',{bubbles:true})); });
  await render(true); expect(date.value).toBe('2028-01-31'); await decideWith("approve"); expect(decide).not.toHaveBeenCalled();
  await render(false); expect(label("approve")).toBe('补全并写入 2 条');
  await decideWith("approve"); expect(decide).toHaveBeenCalledExactlyOnceWith('approve',{second:{expiry:'2028-01-31'}});
  expect(host.querySelector<HTMLFieldSetElement>('.approvalInputForm fieldset')!.disabled).toBe(true);
  await decideWith("approve"); expect(decide.mock.calls).toEqual([['approve',{second:{expiry:'2028-01-31'}}],['approve',{second:{expiry:'2028-01-31'}}]]);
});
it('requires an explicit no-expiry choice and permits cancellation without filling fields', async () => {
  const decide=vi.fn();await act(async()=>root.render(<ComposerApproval text={dictionaries.en} summary="Medicine" details={null} inputForm={completion} onDecide={decide}/>));expect(button("approve").disabled).toBe(true);
  expect(label("approve")).toBe('Complete and write 2 entries');
  await act(async()=>host.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await decideWith("approve");expect(decide).toHaveBeenCalledExactlyOnceWith('approve',{second:{expiry:'no_expiry'}});
  await act(async()=>root.render(<ComposerApproval key="cancel" text={dictionaries.en} summary="Medicine" details={null} inputForm={completion} onDecide={decide}/>));
  await decideWith("reject");expect(decide).toHaveBeenLastCalledWith('reject');
});

it.each([
  { language: 'zh' as const, submitLabel: '确认点餐信息' },
  { language: 'en' as const, submitLabel: 'Confirm order details' },
])('uses the $language form submit label on a form with several questions', async ({ language, submitLabel }) => {
  await act(async () => root.render(<ComposerApproval text={dictionaries[language]} summary="Order" details={<p>Order details</p>}
    inputForm={{ ...completion, submit_label: submitLabel }} onDecide={vi.fn()} />));
  expect(label("approve")).toBe(submitLabel);
  expect(host.querySelector("details")!.open).toBe(false);
  expect(host.querySelector('details summary')!.textContent).toBe(dictionaries[language].approval.composer.viewDetails);
});

const storeQuestion: ApprovalInputForm = { schema_version: 1, submit_label: 'Confirm order details', entries: [{
  id: 'store', label: 'Store', summary: 'Choose a store', fields: [{
    name: 'store', label: 'Store', type: 'select', required: true, options: [{ value: 'store_1', label: 'First store' }, { value: 'store_2', label: 'Second store' }],
  }],
}] };

it('sends a question\'s answer with the key that picks it and retries only that answer', async () => {
  const copy = dictionaries.en.approval.composer;
  const decide = vi.fn().mockRejectedValueOnce(new Error('Receipt lost')).mockResolvedValue(undefined);
  await act(async () => root.render(<ComposerApproval text={dictionaries.en} summary="Which store?" details={<p>Order details</p>}
    inputForm={storeQuestion} lockOnAttempt onDecide={decide} />));
  // The rows are the answer: no separate submit button, only Cancel.
  expect(button("approve")).toBeNull();
  expect(label("reject")).toBe(dictionaries.en.common.cancel);
  await press("Enter", { metaKey: true }); await press("3"); expect(decide).not.toHaveBeenCalled();
  await press("2");
  expect(host.querySelector<HTMLInputElement>('input[value="store_2"]')!.checked).toBe(true);
  expect(decide).toHaveBeenCalledExactlyOnceWith('approve', { store: { store: 'store_2' } });
  expect(label("approve")).toBe(copy.retry);
  expect(host.querySelector<HTMLFieldSetElement>('.approvalInputForm fieldset')!.disabled).toBe(true);
  expect(button("reject")).toBeNull();
  await decideWith("approve");
  expect(decide.mock.calls).toEqual([['approve', { store: { store: 'store_2' } }], ['approve', { store: { store: 'store_2' } }]]);
  expect(host.querySelector('[role="status"]')!.textContent).toBe(copy.received);
});

it('sends a question\'s answer on a click, while a keyboard-made selection only moves the choice', async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  await act(async () => root.render(<ComposerApproval text={dictionaries.zh} summary="Which store?" details={null} inputForm={storeQuestion} onDecide={decide} />));
  const row = (value: string) => host.querySelector<HTMLInputElement>(`input[value="${value}"]`)!;
  // Arrow keys and Space select with a click whose detail is 0.
  await act(async () => row('store_1').click());
  expect(row('store_1').checked).toBe(true);
  expect(decide).not.toHaveBeenCalled();
  await act(async () => { row('store_2').dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 })); });
  expect(decide).toHaveBeenCalledExactlyOnceWith('approve', { store: { store: 'store_2' } });
});

it.each(['zh', 'en'] as const)('keeps the %s medicine-box button label when submit_label is empty', async (language) => {
  await act(async () => root.render(<ComposerApproval text={dictionaries[language]} summary="Medicine" details={null}
    inputForm={{ ...completion, submit_label: '' }} onDecide={vi.fn()} />));
  expect(label("approve")).toBe(dictionaries[language].approval.composer.completeAndWrite.replace('{count}', '2'));
});

it.each([' ', '确'.repeat(81), 'Confirm\norder', 'Confirm\torder', 'Confirm\u007forder', 'Confirm\u0085order', 'Confirm\u2028order', 'Confirm\u2029order', '\ud800', 12, null])(
  'rejects an invalid form submit label: %j', (label) => {
    expect(supportedApprovalForm({ ...completion, submit_label: label } as ApprovalInputForm)).toBe(false);
  },
);

it('counts Unicode code points in submit labels', () => {
  expect(supportedApprovalForm({ ...completion, submit_label: '确'.repeat(80) })).toBe(true);
  expect(supportedApprovalForm({ ...completion, submit_label: '🍟'.repeat(80) })).toBe(true);
  expect(supportedApprovalForm({ ...completion, submit_label: '🍟'.repeat(81) })).toBe(false);
});
it('retains the approval entry but disables unsupported completion form versions', async()=>{
 const decide=vi.fn();await act(async()=>root.render(<ComposerApproval text={dictionaries.en} summary="Medicine" details={null} inputForm={{...completion,schema_version:2}} onDecide={decide}/>));
 expect(button("approve").disabled).toBe(true);
 expect(host.textContent).toContain('client that supports');await decideWith("reject");expect(decide).toHaveBeenCalledExactlyOnceWith('reject');
});

it("labels a browser handoff as a step the owner does, with 已完成 and 取消", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  await act(async () => root.render(<ComposerApproval text={dictionaries.zh} kind="browser_handoff" summary="“发送”无法撤销，请在浏览器中自己操作"
    details={<p>页面已在浏览器中打开。</p>} onDecide={decide} />));
  const copy = dictionaries.zh.approval.composer.handoff;
  expect(host.textContent).toContain(copy.title);
  expect(host.textContent).toContain(copy.hint);
  expect(label("approve")).toBe(copy.done);
  expect(label("reject")).toBe(dictionaries.zh.common.cancel);
  expect(host.textContent).not.toContain(dictionaries.zh.approval.composer.title);
  await decideWith("approve");
  expect(decide).toHaveBeenCalledExactlyOnceWith("approve");
});

it("lets the owner correct or reject a form only after a confirmed pre-decision refusal", async () => {
  const decide = vi.fn().mockResolvedValueOnce({ resolved: false, not_sent: true }).mockResolvedValue(undefined);
  const task: LocalTask = { id: "t", request_id: "r", status: "approval_pending", created_at: "", approvals: [{
    approval_id: "a", digest: "d", state: "pending", tool: "notify.ask_approval", summary: "补全药品", arguments: {},
    input_form: completion, actionable: true,
  }] };
  await act(async () => root.render(<LocalComposerApprovals tasks={[task]} text={dictionaries.zh} enabled onDecide={decide} />));
  await act(async () => host.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await decideWith("approve");
  expect(host.querySelector('[role="alert"]')?.textContent).toBe(dictionaries.zh.approval.composer.notSent);
  expect(host.querySelector<HTMLFieldSetElement>(".approvalInputForm fieldset")!.disabled).toBe(false);
  expect(button("reject").disabled).toBe(false);
  await decideWith("reject");
  expect(decide).toHaveBeenLastCalledWith(task, task.approvals![0], "reject");
  expect(host.querySelector('[role="status"]')?.textContent).toBe(dictionaries.zh.approval.composer.received);
});

it("decides from the keyboard, but never from a key meant for a field or held down", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const render = (key: string, inputForm?: ApprovalInputForm) => act(async () => root.render(<ComposerApproval key={key} text={dictionaries.en} summary="Run" details={null} inputForm={inputForm} onDecide={decide} />));
  await render("plain");
  await press("Enter"); await press("1"); await press("Enter", { metaKey: true, repeat: true }); expect(decide).not.toHaveBeenCalled();
  await press("Enter", { metaKey: true }); expect(decide).toHaveBeenLastCalledWith("approve");
  await render("deny"); await press("Escape"); expect(decide).toHaveBeenLastCalledWith("reject");
  decide.mockClear();
  await render("form", { schema_version: 1, entries: [{ id: "e", label: "Note", summary: "", fields: [{ name: "note", label: "Note", type: "text", required: false }] }] });
  await press("Escape", {}, host.querySelector('input[type="text"]')!); expect(decide).not.toHaveBeenCalled();
});

it("numbers the rows of a single question and keeps long lists in a menu", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const form = (count: number): ApprovalInputForm => ({ schema_version: 1, submit_label: "Continue", entries: [{ id: "q", label: "Which file?", summary: "",
    fields: [{ name: "choice", label: "Choose", type: "select", required: true, options: Array.from({ length: count }, (_, index) => ({ value: `v${index + 1}`, label: `File ${index + 1}` })) }] }] });
  const render = (count: number) => act(async () => root.render(<ComposerApproval key={count} text={dictionaries.en} summary="Which file?" details={null} inputForm={form(count)} onDecide={decide} />));
  await render(7); expect(host.querySelectorAll("select")).toHaveLength(1); expect(host.querySelector(".approvalChoice")).toBeNull();
  await render(2);
  expect([...host.querySelectorAll(".approvalChoiceMark")].map(item => item.textContent)).toEqual(["1", "2"]);
  expect(host.querySelector("legend")!.className).toBe("srOnly");
  await press("2"); await press("Enter", {}, host.querySelector('input[value="v2"]')!);
  expect(decide).toHaveBeenCalledExactlyOnceWith("approve", { q: { choice: "v2" } });
});

it("lists a call's parameters in full, with nested values as JSON", async () => {
  await act(async () => root.render(<ApprovalArguments value={{ to: "a@example.com", files: ["a.txt", "b.txt"], options: { draft: false }, none: null }} />));
  expect([...host.querySelectorAll("dt")].map(item => item.textContent)).toEqual(["to", "files", "options", "none"]);
  expect([...host.querySelectorAll("dd")].map(item => item.textContent)).toEqual(["a@example.com", "a.txt\nb.txt", '{\n  "draft": false\n}', "null"]);
});
