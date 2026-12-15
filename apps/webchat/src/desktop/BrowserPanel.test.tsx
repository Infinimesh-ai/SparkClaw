// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BrowserPanel, resolveBrowserInput, type BrowserPanelProps } from "./BrowserPanel";
import type { DesktopPage, DesktopState, SparkClawDesktop } from "./types";

const page = (id: number, url = "about:blank", role: "personal" | "task" = "personal"): DesktopPage => ({
  page_ref: `page_${String(id).padStart(32, "0")}`, url, role, title: url, task_id: "", presented: false,
  loading: false, crashed: false, can_go_back: false, can_go_forward: false,
});
const empty: DesktopState = { schema_version: 1, capability_version: 1, runtime_kind: "electron", runtime_generation: "a".repeat(32),
  revision: 1, pages: [], downloads: [], permissions: [], presentation: {
    panel_bounds: { x: 680, y: 70, width: 640, height: 720 }, insufficient_space: false, presented_page_ref: "", layout_revision: 0,
  } };
let observers: ResizeObserverCallback[];
beforeEach(() => {
  observers = [];
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("ResizeObserver", class { constructor(callback: ResizeObserverCallback) { observers.push(callback); } observe() {} disconnect() {} });
});
afterEach(() => { delete window.sparkclawDesktop; document.body.replaceChildren(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

async function fixture(pages: DesktopPage[] = []) {
  let state = { ...empty, pages };
  let listener = (_: DesktopState) => {};
  const push = (next = state) => { state = next; listener(next); };
  const desktop = {
    runtimeKind: "electron", capabilityVersion: 1, state: vi.fn(async () => state), onState: (fn: typeof listener) => { listener = fn; return () => {}; },
    createPersonal: vi.fn(async (url?: string) => { const created = page(state.pages.length + 10, url); push({ ...state, pages: [...state.pages, created] }); return { page_ref: created.page_ref }; }),
    hideBrowser: vi.fn(async () => ({ completed: true })),
    setBounds: vi.fn(async () => ({ completed: true })),
    presentPersonal: vi.fn(async () => ({ completed: true })), observeTask: vi.fn(async () => ({ completed: true })),
    navigatePersonal: vi.fn(async () => ({ completed: true })),
    personalNavigation: vi.fn(async () => ({ completed: true })),
    closePersonal: vi.fn(async (ref: string) => { push({ ...state, pages: state.pages.filter(p => p.page_ref !== ref) }); return { completed: true }; }),
  } as unknown as SparkClawDesktop;
  window.sparkclawDesktop = desktop;
  const host = document.createElement("div"); host.className = "workspace"; document.body.append(host);
  const root = createRoot(host), collapse = vi.fn();
  const render = async (open = true, visible = open, conversation?: string, extra: Partial<BrowserPanelProps> = {}) => {
    await act(async () => { root.render(<BrowserPanel language="en" open={open} visible={visible} localConversationID={conversation} onCollapse={collapse} {...extra} />); });
  };
  await render();
  const input = () => host.querySelector<HTMLInputElement>(".desktopAddressBar input")!;
  const type = async (value: string) => act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input(), value);
    input().dispatchEvent(new Event("input", { bubbles: true }));
  });
  return { host, desktop, render, input, type, collapse, push, state: () => state, cleanup: () => act(async () => root.unmount()) };
}

describe("browser control swap", () => {
  it("takes a page the agent holds, points at the button on refused input, and hands the page back", async () => {
    const task = { ...page(1, "https://example.test/form", "task"), local_conversation_id: "a",
      interaction_state: "agent" as const, capabilities: { interact: false, navigate: false, close: false },
      control_swap: "take" as const, control_attention: 0 };
    const f = await fixture([task]);
    const swapControl = vi.fn(async () => ({ control: "owner" as const }));
    (f.desktop as { swapControl?: typeof swapControl }).swapControl = swapControl;
    try {
      await f.render(true, true, "a");
      const button = () => f.host.querySelector<HTMLButtonElement>(".desktopControlSwap")!;
      expect(f.host.querySelector(".desktopTaskNotice")?.textContent).toContain("SparkX is using the browser");
      expect(button().textContent).toBe("Take over");
      expect(button().disabled).toBe(false);
      expect(button().classList.contains("attention")).toBe(false);

      // The page refused the owner's input: the button pulses.
      await act(async () => f.push({ ...f.state(), revision: 2, pages: [{ ...task, control_attention: 1 }] }));
      expect(button().classList.contains("attention")).toBe(true);

      await act(async () => { button().click(); });
      expect(swapControl).toHaveBeenCalledWith(task.page_ref);
      await act(async () => f.push({ ...f.state(), revision: 3, pages: [{ ...task, control_attention: 1, control_swap: "switching" }] }));
      expect(button().disabled).toBe(true);
      expect(f.host.querySelector(".desktopTaskNotice")?.textContent).toContain("Switching control");

      // The owner holds the page while the run waits: the button hands it back.
      const held = { ...task, interaction_state: "human" as const, capabilities: { interact: true, navigate: true, close: true }, control_swap: "return" as const };
      await act(async () => f.push({ ...f.state(), revision: 4, pages: [held] }));
      expect(f.host.querySelector(".desktopTaskNotice")?.textContent).toContain("You are using the browser");
      expect(button().textContent).toBe("Hand back");
      expect(f.host.querySelector<HTMLButtonElement>('[title="Reload"]')!.disabled).toBe(false);
      await act(async () => { button().click(); });
      expect(swapControl).toHaveBeenCalledTimes(2);

      // A page whose run has ended keeps the owner's controls and no swap row.
      await act(async () => f.push({ ...f.state(), revision: 5, pages: [{ ...held, control_swap: "unavailable" }] }));
      expect(f.host.querySelector(".desktopTaskNotice")).toBeNull();
    } finally { await f.cleanup(); }
  });

  it("keeps the take-over entry disabled while the page cannot be swapped", async () => {
    const task = { ...page(1, "https://example.test/form", "task"), local_conversation_id: "a",
      interaction_state: "agent" as const, capabilities: { interact: false, navigate: false, close: false }, control_swap: "unavailable" as const };
    const f = await fixture([task]);
    try {
      await f.render(true, true, "a");
      expect(f.host.querySelector<HTMLButtonElement>(".desktopControlSwap")!.disabled).toBe(true);
    } finally { await f.cleanup(); }
  });
});

describe("desktop browser entry", () => {
  it("uses main capabilities to unlock the same task tab while preserving its draft and original controls", async () => {
    const task = { ...page(1, "https://example.test/result", "task"), local_conversation_id: "a", can_go_back: true,
      interaction_state: "agent" as const, capabilities: { interact: false, navigate: false, close: false } };
    const f = await fixture([task]);
    try {
      await f.render(true, true, "a");
      vi.mocked(f.desktop.createPersonal).mockClear();
      await f.type("https://example.test/user-draft");
      expect(f.host.querySelector(".desktopTaskNotice")).not.toBeNull();
      expect(f.host.querySelector<HTMLButtonElement>('[title="Reload"]')!.disabled).toBe(true);
      await act(async () => { f.host.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
      expect(f.desktop.navigatePersonal).not.toHaveBeenCalled();
      expect(f.desktop.createPersonal).toHaveBeenCalledWith("https://example.test/user-draft");
      vi.mocked(f.desktop.createPersonal).mockClear();
      await act(async () => { f.host.querySelector<HTMLButtonElement>('.desktopTabSelect[title="https://example.test/result"]')!.click(); });
      await f.type("https://example.test/user-draft");
      await act(async () => f.push({ ...f.state(), revision: 2, pages: [{ ...task, interaction_state: "releasing" }] }));
      expect(f.host.querySelector(".desktopTaskNotice")).not.toBeNull();
      await act(async () => f.push({ ...f.state(), revision: 3, pages: [{ ...task, interaction_state: "human",
        capabilities: { interact: true, navigate: true, close: true } }] }));
      expect(f.input().value).toBe("https://example.test/user-draft");
      expect(f.host.querySelector(".desktopTaskNotice")).toBeNull();
      expect(f.host.querySelector<HTMLButtonElement>('[title="Reload"]')!.disabled).toBe(false);
      expect(f.host.querySelector(".desktopTabClose")).not.toBeNull();
      await act(async () => { f.host.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
      expect(f.desktop.navigatePersonal).toHaveBeenCalledWith(task.page_ref, "https://example.test/user-draft");
      expect(f.desktop.createPersonal).not.toHaveBeenCalled();
      f.desktop.closePersonal = vi.fn(async () => ({ completed: true as const }));
      await f.type("cancel-close-draft");
      await act(async () => { f.host.querySelector<HTMLButtonElement>(".desktopTabClose")!.click(); });
      expect(f.input().value).toBe("cancel-close-draft");
      expect(f.host.querySelector('.desktopTabSelect[aria-selected="true"]')).not.toBeNull();
    } finally { await f.cleanup(); }
  });

  it("selects the neighboring tab once a close that the page confirmed later actually removes it", async () => {
    const pages = [page(1, "https://one.test/"), page(2, "https://two.test/"), page(3, "https://three.test/")];
    const f = await fixture(pages);
    try {
      await f.render(true, true);
      await act(async () => { f.host.querySelector<HTMLButtonElement>('.desktopTabSelect[title="https://two.test/"]')!.click(); });
      f.desktop.closePersonal = vi.fn(async () => ({ completed: true as const }));
      await act(async () => { f.host.querySelectorAll<HTMLButtonElement>(".desktopTabClose")[1]!.click(); });
      expect(f.host.querySelector('.desktopTabSelect[aria-selected="true"]')!.getAttribute("title")).toBe("https://two.test/");
      await act(async () => f.push({ ...f.state(), revision: 2, pages: [pages[0], pages[2]] }));
      expect(f.host.querySelector('.desktopTabSelect[aria-selected="true"]')!.getAttribute("title")).toBe("https://three.test/");
    } finally { await f.cleanup(); }
  });

  it("selects the current conversation result on open and on conversation changes without a manual tab click", async () => {
    const a = { ...page(1, "https://a.test/", "task"), local_conversation_id: "a" };
    const b = { ...page(2, "https://b.test/", "task"), local_conversation_id: "b" };
    const f = await fixture([a, b, page(3)]);
    try {
      await f.render(true, true, "a");
      expect(f.host.querySelector('.desktopTabSelect[aria-selected="true"]')?.textContent).toBe(a.url);
      expect(f.input().value).toBe(a.url);
      await f.render(false, false, "a"); await f.render(true, true, "a");
      expect(f.input().value).toBe(a.url);
      await f.render(true, true, "b");
      expect(f.input().value).toBe(b.url);
      expect(f.desktop.createPersonal).not.toHaveBeenCalled();
    } finally { await f.cleanup(); }
  });

  it("refreshes restored main-process pages on lazy open and shows a task arriving on an unused blank", async () => {
    const f = await fixture([page(3)]);
    const task = { ...page(1, "https://restored.test/", "task"), local_conversation_id: "a" };
    try {
      f.desktop.selectConversation = vi.fn(async () => {
        f.push({ ...f.state(), pages: [...f.state().pages, task] });
        return { page_ref: task.page_ref };
      });
      await f.render(true, true, "a");
      expect(f.input().value).toBe(task.url);
      await f.render(true, true, "b");
      const b = { ...page(2, "https://arrived.test/", "task"), local_conversation_id: "b" };
      await act(async () => f.push({ ...f.state(), pages: [...f.state().pages, b] }));
      expect(f.input().value).toBe(b.url);
      await act(async () => f.host.querySelector<HTMLButtonElement>('[aria-label="New tab"]')!.click());
      await f.type("unsent address");
      const next = { ...page(4, "https://next.test/", "task"), local_conversation_id: "b" };
      await act(async () => f.push({ ...f.state(), pages: [...f.state().pages.filter(p => p !== b), next] }));
      expect(f.input().value).toBe("unsent address");
    } finally { await f.cleanup(); }
  });

  it("opens a blank tab directly, retains existing personal/task pages and reuses an unused blank", async () => {
    const f = await fixture([page(1, "https://example.test"), page(2, "https://task.test", "task"), page(3)]);
    try {
      expect(f.host.querySelector(".desktopToolLauncher")).toBeNull();
      expect(f.host.textContent).not.toContain("Back to tools");
      expect(f.host.querySelectorAll(".desktopTab")).toHaveLength(3);
      expect(f.desktop.createPersonal).not.toHaveBeenCalled();
      expect(f.desktop.presentPersonal).not.toHaveBeenCalled();
      expect(f.input().value).toBe("");
      await act(async () => { await new Promise(r => requestAnimationFrame(r)); });
      expect(document.activeElement).toBe(f.input());
      await f.render(false); expect(f.host.querySelector("aside")?.hidden).toBe(true);
      await f.render(); expect(f.desktop.createPersonal).not.toHaveBeenCalled();
      await act(async () => { await new Promise(r => requestAnimationFrame(r)); });
      const control = document.createElement("button"); document.body.append(control); control.focus();
      await f.render(true, false); await f.render(true, true);
      await act(async () => { await new Promise(r => requestAnimationFrame(r)); });
      expect(document.activeElement).toBe(control); // Automatic split recovery is not an open action.
    } finally { await f.cleanup(); }
  });

  it("retains typed addresses across pushes/collapse and does not reuse a dirty blank", async () => {
    const f = await fixture();
    try {
      expect(f.desktop.createPersonal).toHaveBeenCalledTimes(1);
      const first = f.state().pages[0];
      await f.type("not submitted yet");
      await act(async () => f.push({ ...f.state(), revision: 90 }));
      expect(f.input().value).toBe("not submitted yet");
      await f.render(false); await f.render();
      expect(f.desktop.createPersonal).toHaveBeenCalledTimes(2);
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[0].click());
      expect(f.input().value).toBe("not submitted yet");
      await act(async () => f.host.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
      expect(f.desktop.navigatePersonal).toHaveBeenCalledWith(first.page_ref, "https://www.google.com/search?q=not+submitted+yet");
    } finally { await f.cleanup(); }
  });

  it("coalesces rapid reopen while blank creation is pending and preserves the address-ready surface on last close", async () => {
    const f = await fixture([page(1)]);
    try {
      let complete!: (value: { page_ref: string }) => void;
      vi.mocked(f.desktop.createPersonal).mockImplementation(() => new Promise(resolve => { complete = resolve; }));
      await f.type("dirty"); await f.render(false); await f.render(); await f.render(false); await f.render();
      expect(f.desktop.createPersonal).toHaveBeenCalledTimes(1);
      await act(async () => { const added = page(2); f.push({ ...f.state(), pages: [added] }); complete({ page_ref: added.page_ref }); });
      await act(async () => f.host.querySelector<HTMLButtonElement>(".desktopTabClose")!.click());
      expect(f.host.querySelector(".desktopBrowserHost")).not.toBeNull();
      expect(f.host.textContent).toContain("New tab");
      expect(f.collapse).not.toHaveBeenCalled();
      expect(f.input().value).toBe("");
      await act(async () => f.host.querySelector<HTMLButtonElement>('[aria-label="Collapse browser"]')!.click());
      expect(f.collapse).toHaveBeenCalledOnce();
    } finally { await f.cleanup(); }
  });


  it("creates a personal page after a task is filtered away and selects a neighbor on close", async () => {
    const task = { ...page(2, "https://task.test", "task"), local_conversation_id: "a" };
    const f = await fixture([page(1, "https://personal.test"), task, page(3)]);
    try {
      await f.render(true, true, "a");
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[1].click());
      await f.render(true, true, "b");
      await f.type("https://new.test/");
      await act(async () => f.host.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
      expect(f.desktop.navigatePersonal).not.toHaveBeenCalled();
      expect(f.desktop.createPersonal).toHaveBeenCalledWith("https://new.test/");
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[0].click());
      await act(async () => f.host.querySelector<HTMLButtonElement>(".desktopTab.selected .desktopTabClose")!.click());
      expect(f.host.querySelector(".desktopTabPlaceholder")).toBeNull();
      expect(f.host.querySelector(".desktopTab.selected .desktopTabSelect")?.textContent).toContain("New tab");
    } finally { await f.cleanup(); }
  });

  it("keeps an explicit task selection when a previously requested blank finishes creating", async () => {
    const task = page(2, "https://task.test", "task"), blank = page(3);
    const f = await fixture([page(1), task]);
    try {
      let complete!: (value: { page_ref: string }) => void;
      vi.mocked(f.desktop.createPersonal).mockImplementation(() => new Promise(resolve => { complete = resolve; }));
      await act(async () => f.host.querySelector<HTMLButtonElement>('[aria-label="New tab"]')!.click());
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[1].click());
      const hides = vi.mocked(f.desktop.hideBrowser).mock.calls.length;
      await act(async () => { f.push({ ...f.state(), pages: [...f.state().pages, blank] }); complete({ page_ref: blank.page_ref }); });
      expect(f.host.querySelector('.desktopTabSelect[aria-selected="true"]')?.textContent).toContain(task.url);
      expect(f.input().value).toBe(task.url);
      expect(f.desktop.hideBrowser).toHaveBeenCalledTimes(hides);
    } finally { await f.cleanup(); }
  });

  it("rounds bounds inward, tracks layout revisions, and hides native pages under app modals", async () => {
    const f = await fixture([page(1, "https://example.test"), page(2)]);
    try {
      const browser = f.host.querySelector<HTMLElement>(".desktopBrowserHost")!;
      vi.spyOn(browser, "getBoundingClientRect").mockReturnValue({ x: 800.5, y: 224.5, width: 639.5, height: 611.5 } as DOMRect);
      await act(async () => observers.at(-1)!([], {} as ResizeObserver));
      expect(f.desktop.setBounds).toHaveBeenLastCalledWith({ x: 801, y: 225, width: 639, height: 611 }, 1);
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[0].click());
      expect(f.desktop.presentPersonal).toHaveBeenCalledWith(page(1).page_ref);
      const modal = document.createElement("div"); modal.setAttribute("aria-modal", "true");
      await act(async () => { document.body.append(modal); });
      expect(f.desktop.hideBrowser).toHaveBeenCalled();
      const calls = vi.mocked(f.desktop.presentPersonal).mock.calls.length;
      await act(async () => f.push({ ...f.state(), revision: 99 }));
      expect(f.desktop.presentPersonal).toHaveBeenCalledTimes(calls);
      await act(async () => modal.remove());
      expect(f.desktop.presentPersonal).toHaveBeenCalledTimes(calls + 1);
    } finally { await f.cleanup(); }
  });

  it("hides the native page while a resize drag previews a layout without it", async () => {
    const f = await fixture([page(1, "https://example.test")]);
    try {
      const browser = f.host.querySelector<HTMLElement>(".desktopBrowserHost")!;
      vi.spyOn(browser, "getBoundingClientRect").mockReturnValue({ x: 800, y: 224, width: 640, height: 600 } as DOMRect);
      await act(async () => observers.at(-1)!([], {} as ResizeObserver));
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[0].click());
      expect(f.desktop.presentPersonal).toHaveBeenCalledWith(page(1).page_ref);
      const hides = vi.mocked(f.desktop.hideBrowser).mock.calls.length;
      await act(async () => { f.host.setAttribute("data-browser-suspended", ""); });
      expect(f.desktop.hideBrowser).toHaveBeenCalledTimes(hides + 1);
      const presents = vi.mocked(f.desktop.presentPersonal).mock.calls.length;
      await act(async () => { f.host.removeAttribute("data-browser-suspended"); });
      expect(f.desktop.presentPersonal).toHaveBeenCalledTimes(presents + 1);
    } finally { await f.cleanup(); }
  });

  it("keeps unselected tabs while the conversation is in front of a covering browser", async () => {
    const f = await fixture([page(1, "https://example.test"), page(2, "https://second.test")]);
    try {
      const onShowBrowser = vi.fn();
      const tabs = () => [...f.host.querySelectorAll<HTMLElement>(".desktopTab")];
      const selected = () => tabs().map((tab) => tab.classList.contains("selected"));
      await f.render(true, false, undefined, { conversationInFront: true, onShowBrowser });
      expect(f.host.querySelector(".desktopBrowserPanel")!.hasAttribute("hidden")).toBe(true);
      expect(selected().some(Boolean)).toBe(false);
      await act(async () => tabs()[1].querySelector<HTMLButtonElement>(".desktopTabSelect")!.click());
      expect(onShowBrowser).toHaveBeenCalledTimes(1);
      await f.render(true, true, undefined, { conversationInFront: false, onShowBrowser });
      expect(selected()).toEqual(tabs().map((_, index) => index === 1));
    } finally { await f.cleanup(); }
  });

  it("recovers a rejected resize and ignores a late failure from an older measurement", async () => {
    const f = await fixture([page(1, "https://task.test", "task"), page(2)]);
    try {
      const browser = f.host.querySelector<HTMLElement>(".desktopBrowserHost")!;
      vi.spyOn(browser, "getBoundingClientRect").mockReturnValue({ x: 800, y: 224, width: 480, height: 420 } as DOMRect);
      vi.mocked(f.desktop.setBounds).mockRejectedValueOnce(new Error("Desktop browser bounds are outside the workbench"));
      await act(async () => f.host.querySelectorAll<HTMLButtonElement>(".desktopTabSelect")[0].click());
      expect(f.host.querySelector(".desktopBrowserError")?.textContent).toContain("outside the workbench");
      await act(async () => observers.at(-1)!([], {} as ResizeObserver));
      expect(f.host.querySelector(".desktopBrowserError")).toBeNull();
      expect(f.desktop.observeTask).toHaveBeenCalledWith(page(1).page_ref);
      let rejectOld!: (error: Error) => void;
      vi.mocked(f.desktop.setBounds).mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectOld = reject; }));
      await act(async () => observers.at(-1)!([], {} as ResizeObserver));
      await act(async () => observers.at(-1)!([], {} as ResizeObserver));
      await act(async () => rejectOld(new Error("Desktop browser bounds are outside the workbench")));
      expect(f.host.querySelector(".desktopBrowserError")).toBeNull();
    } finally { await f.cleanup(); }
  });
});
it("resolves addresses and searches without permitting credentials", () => {
  expect(resolveBrowserInput("http://example.com/docs")).toBe("https://example.com/docs");
  expect(resolveBrowserInput("example.com/docs")).toBe("https://example.com/docs");
  expect(resolveBrowserInput("React 19.2")).toBe("https://www.google.com/search?q=React+19.2");
});
