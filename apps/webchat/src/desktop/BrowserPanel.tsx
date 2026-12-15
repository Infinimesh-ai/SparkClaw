import { FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  Download,
  EllipsisVertical,
  Eye,
  FolderOpen,
  Globe2,
  Hand,
  LockKeyhole,
  Maximize2,
  Minimize2,
  PanelRightClose,
  Plus,
  RefreshCw,
  ShieldCheck,
  Undo2,
  X,
} from "lucide-react";
import type { Language } from "../i18n";
import { desktopCapability } from "./capability";
import type { DesktopPage, DesktopState } from "./types";
import { useDismissibleLayer } from "../hooks/useDismissibleLayer";
import { ClientTitlebarBrowser } from "../components/clientWindow";

const copy = {
  en: {
    browser: "Browser", collapse: "Collapse browser", newTab: "New tab",
    address: "Search or enter an address", go: "Open", start: "Start browsing", startHint: "Enter a URL to open a page",
    taskPage: "Task page", readOnly: "Read-only task page",
    takeControl: "Take over", takeControlHint: "Operate this page yourself; the agent pauses",
    returnControl: "Hand back", returnControlHint: "Give the page back to the agent to continue",
    switching: "Switching control…", ownerHolds: "You are using the browser", agentHolds: "SparkX is using the browser",
    close: "Close tab", back: "Back", forward: "Forward", reload: "Reload", expand: "Widen browser", restore: "Restore browser width", more: "More browser actions",
    transfers: "Downloads & permissions", allow: "Allow", deny: "Deny", cancel: "Cancel", show: "Show in folder",
  },
  zh: {
    browser: "浏览器", collapse: "收起浏览器", newTab: "新标签页",
    address: "搜索或输入网址", go: "打开", start: "开始浏览", startHint: "输入 URL 以打开页面",
    taskPage: "任务页面", readOnly: "任务页面 · 只读",
    takeControl: "接管", takeControlHint: "由你操作此页面，agent 暂停",
    returnControl: "交还", returnControlHint: "把页面交还给 agent 继续",
    switching: "正在交接控制权…", ownerHolds: "你正在使用浏览器", agentHolds: "SparkX 正在使用浏览器",
    close: "关闭标签页", back: "后退", forward: "前进", reload: "刷新", expand: "加宽浏览器", restore: "恢复浏览器宽度", more: "更多浏览器操作",
    transfers: "下载与权限", allow: "允许", deny: "拒绝", cancel: "取消", show: "在文件夹中显示",
  },
} as const;

const userAction = (page: DesktopPage | undefined, action: "interact" | "navigate" | "close") =>
  Boolean(page && (page.capabilities ? page.capabilities[action] === true : page.role === "personal"));

export type BrowserPanelProps = {
  language: Language;
  localConversationID?: string;
  open?: boolean;
  visible?: boolean;
  onCollapse?: () => void;
  wide?: boolean;
  onWideChange?: (wide: boolean) => void;
  // Set while the browser covers the conversation: the client then keeps the
  // tabs in its title bar even with the conversation in front, none selected.
  conversationInFront?: boolean;
  onShowBrowser?: () => void;
};

// Keep this component mounted when collapsed: address drafts belong to tabs,
// and native views must be hidden without destroying their browsing state.
export function BrowserPanel({ language, localConversationID, open = true,
  visible = open, onCollapse, wide: controlledWide, onWideChange, conversationInFront, onShowBrowser }: BrowserPanelProps) {
  const desktop = desktopCapability();
  const text = copy[language];
  const hostRef = useRef<HTMLDivElement | null>(null);
  const panelRef = useRef<HTMLElement | null>(null);
  const addressRef = useRef<HTMLInputElement | null>(null);
  const boundsRevision = useRef(0);
  const boundsError = useRef("");
  const nativePresented = useRef("");
  const [state, setState] = useState<DesktopState | null>(null);
  const [selectedPageRef, setSelectedPageRef] = useState("");
  const [address, setAddress] = useState("");
  const drafts = useRef(new Map<string, string>());
  const [error, setError] = useState("");
  const [showTransfers, setShowTransfers] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const menuRef = useDismissibleLayer<HTMLDivElement>({ open: menuOpen, onDismiss: () => setMenuOpen(false) });
  const [localWide, setLocalWide] = useState(false);
  const wide = controlledWide ?? localWide;
  const setWide = (next: boolean) => { setLocalWide(next); onWideChange?.(next); };
  const [collapsed, setCollapsed] = useState(false);
  const shown = visible && open && !collapsed;
  const shownRef = useRef(shown); shownRef.current = shown;
  const creating = useRef<Promise<string> | null>(null);
  const selectionRequest = useRef(0);
  // Closing is confirmed by the page's removal (beforeunload may keep it open);
  // the neighbor chosen at click time is selected once the tab is gone.
  const closing = useRef<{ pageRef: string; neighbor: string } | null>(null);
  const [focusRequest, setFocusRequest] = useState(0);
  const focusedRequest = useRef(0);
  const opened = useRef<string | null>(null);
  const seenTasks = useRef(new Set<string>());
  const [occluded, setOccluded] = useState(false);

  const run = useCallback((action: Promise<unknown>) => {
    void action.then(() => setError("")).catch((reason) => setError(message(reason)));
  }, []);

  useEffect(() => {
    if (!desktop) return;
    let active = true;
    const acceptState = (next: DesktopState) => {
      if (!active) return;
      boundsRevision.current = Math.max(boundsRevision.current, next.presentation.layout_revision ?? 0);
      nativePresented.current = next.presentation.presented_page_ref;
      setState(next);
    };
    void desktop.state().then(acceptState).catch((reason) => { if (active) setError(message(reason)); });
    const remove = desktop.onState(acceptState);
    return () => { active = false; remove(); void desktop.hideBrowser().catch(() => undefined); };
  }, [desktop]);

  const pages = useMemo(() => (state?.pages ?? []).filter((page) => localConversationID === undefined || page.role === "personal" ||
    (page as DesktopPage & { local_conversation_id?: string }).local_conversation_id === localConversationID), [state, localConversationID]);
  const activePage = pages.find((page) => page.page_ref === selectedPageRef);
  const blankPage = !activePage || activePage.url === "about:blank";
  useEffect(() => {
    // Drafts of closed tabs are dropped once the page is gone, not at click time.
    const live = new Set((state?.pages ?? []).map(candidate => candidate.page_ref));
    for (const ref of drafts.current.keys()) if (ref && !live.has(ref)) drafts.current.delete(ref);
  }, [state]);
  useEffect(() => {
    if (!selectedPageRef || activePage || creating.current) return;
    const closed = closing.current?.pageRef === selectedPageRef ? closing.current : null;
    closing.current = null;
    const neighbor = closed && pages.some(candidate => candidate.page_ref === closed.neighbor) ? closed.neighbor : "";
    setSelectedPageRef(neighbor);
    if (closed) { setAddress(""); setFocusRequest(value => value + 1); }
  }, [selectedPageRef, activePage, pages]);

  const create = useCallback((url?: string): Promise<string> => {
    if (!desktop) return Promise.resolve("");
    if (creating.current) return creating.current;
    const selection = ++selectionRequest.current;
    const operation = desktop.hideBrowser().then(() => desktop.createPersonal(url)).then(async ({ page_ref }) => {
      // Creating a tab may finish after the user explicitly selects a task.
      // Keep the new personal tab, without hiding or replacing that selection.
      if (selection !== selectionRequest.current) return page_ref;
      setSelectedPageRef(page_ref);
      setAddress(url ?? "");
      if (!url) { await desktop.hideBrowser(); setFocusRequest(value => value + 1); }
      setError("");
      return page_ref;
    }).catch(reason => { setError(message(reason)); return ""; }).finally(() => { creating.current = null; });
    creating.current = operation;
    return operation;
  }, [desktop]);

  useEffect(() => {
    if (!open) { opened.current = null; setCollapsed(false); return; }
    const conversation = localConversationID ?? "";
    if (!state || opened.current === conversation || !desktop) return;
    const switchingConversation = opened.current !== null;
    opened.current = conversation;
    setCollapsed(false);
    setMenuOpen(false);
    const selection = ++selectionRequest.current;
    void (async () => {
      // The main process restores only this identity's verified local result.
      // Refresh after selection because the panel may mount after task delivery
      // or after the process/transport has discarded its native views.
      if (conversation) await desktop.selectConversation?.(conversation);
      const latest = await desktop.state();
      if (selection !== selectionRequest.current || opened.current !== conversation) return;
      setState(latest);
      const task = latest.pages.find(page => page.role === "task" && page.local_conversation_id === conversation && conversation);
      if (task) {
        seenTasks.current.add(task.page_ref);
        setSelectedPageRef(task.page_ref);
      } else {
        if (switchingConversation) return;
        const blank = latest.pages.find(page => page.role === "personal" && page.url === "about:blank" && !drafts.current.get(page.page_ref));
        await desktop.hideBrowser();
        if (selection !== selectionRequest.current || opened.current !== conversation) return;
        if (blank) { setSelectedPageRef(blank.page_ref); setAddress(""); setFocusRequest(value => value + 1); }
        else void create();
      }
    })().catch(reason => { if (selection === selectionRequest.current) setError(message(reason)); });
  }, [open, state, desktop, create, localConversationID]);

  useEffect(() => {
    if (!shown || !localConversationID) return;
    const task = pages.find(page => page.role === "task" && page.local_conversation_id === localConversationID && page.url.startsWith("https://"));
    if (!task || seenTasks.current.has(task.page_ref)) return;
    seenTasks.current.add(task.page_ref);
    // A completed task can arrive while the owner has the empty browser open.
    // Preserve an active personal page or an address draft they are editing.
    if ((!activePage || activePage.url === "about:blank") && !drafts.current.get(selectedPageRef)) {
      selectionRequest.current++;
      setSelectedPageRef(task.page_ref);
    }
  }, [shown, localConversationID, pages, activePage, selectedPageRef]);

  // Only an explicit open/new-tab action requests focus. State pushes and
  // unrelated task updates never overwrite a partially typed address.
  useEffect(() => {
    if (!focusRequest || focusedRequest.current === focusRequest || !shown) return;
    const frame = requestAnimationFrame(() => {
      if (shownRef.current) { addressRef.current?.focus(); focusedRequest.current = focusRequest; }
    });
    return () => cancelAnimationFrame(frame);
  }, [focusRequest, shown]);
  useEffect(() => {
    setAddress(drafts.current.get(selectedPageRef) ?? (activePage?.url.startsWith("https://") ? activePage.url : ""));
  }, [selectedPageRef, activePage?.url]);

  // A native WebContentsView paints above DOM overlays. Suspend presentation
  // while an app dialog/menu is visible or a drag previews a layout that hides
  // or covers the panel, then restore the same page.
  useEffect(() => {
    const update = () => setOccluded(Boolean(document.querySelector('dialog[open], [aria-modal="true"], [role="menu"], .notificationInbox, [data-browser-suspended]')));
    const observer = new MutationObserver(update);
    observer.observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ["open", "aria-modal", "data-browser-suspended"] });
    update();
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    if (!desktop || !state) return;
    if (!shown || occluded || blankPage) { nativePresented.current = ""; run(desktop.hideBrowser()); return; }
    const host = hostRef.current;
    if (!host || !activePage) return;
    let cancelled = false;
    const update = async () => {
      const bounds = host.getBoundingClientRect();
      const x = Math.ceil(bounds.x), y = Math.ceil(bounds.y);
      const width = Math.floor(bounds.x + bounds.width) - x, height = Math.floor(bounds.y + bounds.height) - y;
      if (width <= 0 || height <= 0) return;
      const revision = ++boundsRevision.current;
      try {
        await desktop.setBounds({ x, y, width, height }, revision);
        if (cancelled || !shownRef.current || revision !== boundsRevision.current) return;
        // Main can reject a measurement made before a window resize/zoom
        // reaches the renderer. A later accepted layout clears only that error.
        const recovered = boundsError.current;
        if (recovered) { setError(current => current === recovered ? "" : current); boundsError.current = ""; }
        if (nativePresented.current !== activePage.page_ref) {
          if (activePage.role === "personal") await desktop.presentPersonal(activePage.page_ref);
          else await desktop.observeTask(activePage.page_ref);
          nativePresented.current = activePage.page_ref;
        }
      } catch (reason) {
        if (!cancelled && revision === boundsRevision.current) { boundsError.current = message(reason); setError(boundsError.current); }
      }
    };
    const observer = new ResizeObserver(() => { void update(); });
    observer.observe(host);
    const workspace = host.closest(".workspace");
    if (workspace) observer.observe(workspace);
    window.addEventListener("resize", update);
    void update();
    return () => { cancelled = true; observer.disconnect(); window.removeEventListener("resize", update); };
  }, [desktop, Boolean(state), shown, occluded, blankPage, activePage?.page_ref, wide, run]);

  // Bounds also stay current on the new-tab surface, before the first navigation.
  useEffect(() => {
    if (!desktop || !state || !shown || !blankPage || !hostRef.current) return;
    const host = hostRef.current;
    const update = () => {
      const bounds = host.getBoundingClientRect();
      const x = Math.ceil(bounds.x), y = Math.ceil(bounds.y);
      const width = Math.floor(bounds.x + bounds.width) - x, height = Math.floor(bounds.y + bounds.height) - y;
      if (width > 0 && height > 0) run(desktop.setBounds({ x, y, width, height }, ++boundsRevision.current));
    };
    const observer = new ResizeObserver(update); observer.observe(host);
    const workspace = host.closest(".workspace"); if (workspace) observer.observe(workspace);
    window.addEventListener("resize", update); update();
    return () => { observer.disconnect(); window.removeEventListener("resize", update); };
  }, [desktop, Boolean(state), shown, blankPage, wide, run]);

  useEffect(() => {
    if (!desktop || !shown) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || !(event.ctrlKey || event.metaKey) || event.altKey ||
        event.key.toLowerCase() !== "t" || document.querySelector('dialog[open], [aria-modal="true"]')) return;
      event.preventDefault(); void create();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [create, desktop, shown]);

  if (!desktop) return <aside className="taskInspector emptyTaskInspector" hidden={!shown} />;
  const navigate = (event: FormEvent) => {
    event.preventDefault();
    if (!address.trim()) return;
    const target = resolveBrowserInput(address);
    drafts.current.delete(selectedPageRef);
    if (userAction(activePage, "navigate") && activePage) run(desktop.navigatePersonal(activePage.page_ref, target));
    else void create(target); // A read-only task page opens the address in a new tab, as before.
  };
  const choose = (page: DesktopPage) => { selectionRequest.current++; setSelectedPageRef(page.page_ref); setMenuOpen(false); onShowBrowser?.(); };
  const browserSelected = !conversationInFront;
  const close = (page: DesktopPage) => {
    if (page.page_ref === selectedPageRef) {
      const remaining = pages.filter(candidate => candidate.page_ref !== page.page_ref);
      const neighbor = remaining[Math.min(pages.indexOf(page), remaining.length - 1)];
      closing.current = { pageRef: page.page_ref, neighbor: neighbor?.page_ref ?? "" };
    }
    // The page leaves the state once it is really closed; beforeunload may keep it.
    run(desktop.closePersonal(page.page_ref));
  };
  const leaveBrowser = () => {
    setShowTransfers(false); setMenuOpen(false); setWide(false);
    run(desktop.hideBrowser());
    if (onCollapse) onCollapse(); else setCollapsed(true);
  };
  const toggleTransfers = () => { setShowTransfers(current => !current); setMenuOpen(false); };

  return <aside ref={panelRef} className={`taskInspector desktopBrowserPanel ${wide ? "wide" : ""}`} hidden={!shown} aria-label={text.browser}>
      <ClientTitlebarBrowser active={shown || Boolean(conversationInFront && open)} panel={panelRef}><div className="desktopBrowserTabBar">
        <div className="desktopTabStrip" role="tablist" aria-label={text.browser}>
          {!activePage && <div className={`desktopTab desktopTabPlaceholder ${browserSelected ? "selected" : ""}`} role="tab" aria-selected={browserSelected} onClick={onShowBrowser}>
            <span className="desktopTabPlaceholderLabel"><Globe2 size={12} /><span>{text.newTab}</span></span>
          </div>}
          {pages.map((page) => <div key={page.page_ref} className={`desktopTab ${browserSelected && page.page_ref === activePage?.page_ref ? "selected" : ""}`}>
            <button type="button" className="desktopTabSelect" onClick={() => choose(page)} title={page.title || page.url} role="tab" aria-selected={browserSelected && page.page_ref === activePage?.page_ref}>
              {page.role === "task" ? <Eye size={12} aria-hidden="true" /> : <Globe2 size={12} aria-hidden="true" />}
              <span>{page.url === "about:blank" ? text.newTab : page.title || page.url || (page.role === "task" ? text.taskPage : text.newTab)}</span>
            </button>
            {userAction(page, "close") && <button type="button" className="desktopTabClose" onClick={() => close(page)} title={text.close} aria-label={text.close}><X size={12} /></button>}
          </div>)}
        </div>
        <button type="button" className="desktopNewTab" onClick={() => { onShowBrowser?.(); void create(); }} title={text.newTab} aria-label={text.newTab}><Plus size={15} /></button>
        <div className="desktopBrowserWindowActions">
          <button type="button" onClick={() => setWide(!wide)} title={wide ? text.restore : text.expand} aria-label={wide ? text.restore : text.expand}>
            {wide ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
          </button>
          <button type="button" onClick={leaveBrowser} title={text.collapse} aria-label={text.collapse}><PanelRightClose size={15} /></button>
        </div>
      </div></ClientTitlebarBrowser>
      <form className="desktopAddressBar" onSubmit={navigate}>
        <button type="button" disabled={!userAction(activePage, "navigate") || !activePage?.can_go_back} onClick={() => activePage && userAction(activePage, "navigate") && run(desktop.personalNavigation(activePage.page_ref, "back"))} title={text.back}><ArrowLeft size={15} /></button>
        <button type="button" disabled={!userAction(activePage, "navigate") || !activePage?.can_go_forward} onClick={() => activePage && userAction(activePage, "navigate") && run(desktop.personalNavigation(activePage.page_ref, "forward"))} title={text.forward}><ArrowRight size={15} /></button>
        <button type="button" disabled={!userAction(activePage, "navigate")} onClick={() => activePage && userAction(activePage, "navigate") && run(desktop.personalNavigation(activePage.page_ref, "reload"))} title={text.reload}><RefreshCw size={14} /></button>
        <div className="desktopOmnibox">
          <input ref={addressRef} aria-label={text.address} placeholder={text.address} value={address} onChange={(event) => { setAddress(event.target.value); drafts.current.set(selectedPageRef, event.target.value); }} autoComplete="off" spellCheck={false} />
          <button type="submit" disabled={!address.trim()} title={text.go} aria-label={text.go}><ArrowUpRight size={14} /></button>
        </div>
        <button type="button" className={`desktopTransfersButton ${showTransfers ? "selected" : ""}`} onClick={toggleTransfers} title={text.transfers} aria-label={text.transfers}>
          <Download size={14} />{(state?.downloads.length ?? 0) + (state?.permissions.length ?? 0) > 0 && <small>{(state?.downloads.length ?? 0) + (state?.permissions.length ?? 0)}</small>}
        </button>
        <div className="desktopBrowserOverflow">
          <button type="button" onClick={() => setMenuOpen((current) => !current)} title={text.more} aria-label={text.more} aria-expanded={menuOpen}><EllipsisVertical size={15} /></button>
          {menuOpen && <div ref={menuRef} className="desktopBrowserMenu" role="menu">
            <button type="button" role="menuitem" onClick={() => { void create(); setMenuOpen(false); }}><Plus size={14} /><span>{text.newTab}</span></button>
            <button type="button" role="menuitem" onClick={toggleTransfers}><Download size={14} /><span>{text.transfers}</span></button>
            <button type="button" role="menuitem" onClick={leaveBrowser}><PanelRightClose size={14} /><span>{text.collapse}</span></button>
          </div>}
        </div>
      </form>
      {activePage?.role === "task" && (!userAction(activePage, "interact") || activePage.control_swap === "return" || activePage.control_swap === "switching") &&
        <TaskControlNotice page={activePage} text={text} onSwap={() => desktop.swapControl && run(desktop.swapControl(activePage.page_ref))} />}
      {showTransfers && <div className="desktopTransfers">
        {(state?.permissions ?? []).map((request) => <div className="desktopPermissionRequest" key={request.permission_ref}>
          <ShieldCheck size={15} /><span><strong>{request.permission}</strong><small>{request.origin}{request.media_types.length ? ` · ${request.media_types.join(", ")}` : ""}</small></span>
          <button onClick={() => run(desktop.respondPermission(request.permission_ref, false))}>{text.deny}</button>
          <button className="allow" onClick={() => run(desktop.respondPermission(request.permission_ref, true))}>{text.allow}</button>
        </div>)}
        {(state?.downloads ?? []).map((download) => <div className="desktopDownload" key={download.download_ref}>
          <Download size={14} /><span><strong>{download.filename}</strong><small>{download.state} · {formatBytes(download.received_bytes)}{download.total_bytes ? ` / ${formatBytes(download.total_bytes)}` : ""}</small></span>
          {download.state === "in_progress"
            ? <button onClick={() => run(desktop.cancelDownload(download.download_ref))}>{text.cancel}</button>
            : download.state === "complete" && <button onClick={() => run(desktop.showDownload(download.download_ref))} title={text.show}><FolderOpen size={14} /></button>}
        </div>)}
        {!(state?.permissions.length || state?.downloads.length) && <p>{text.transfers}</p>}
      </div>}
      {error && <div className="desktopBrowserError" role="alert">{error}</div>}
      <div ref={hostRef} className="desktopBrowserHost">
        {(!activePage || blankPage) && <div className="desktopBrowserEmptyState"><Globe2 size={30} /><h2>{text.start}</h2><p>{text.startHint}</p></div>}
      </div>
  </aside>;
}

export function resolveBrowserInput(value: string) {
  const trimmed = value.trim();
  if (!trimmed) return "https://www.google.com/";

  const explicit = trimmed.replace(/^http:\/\//iu, "https://");
  if (/^https:\/\//iu.test(explicit)) {
    try {
      const url = new URL(explicit);
      if (url.hostname && !url.username && !url.password) return url.toString();
    } catch {
      // Invalid URL-shaped input is searched instead of being sent to the desktop URL boundary.
    }
  } else if (looksLikeAddress(trimmed)) {
    try {
      return new URL(`https://${trimmed}`).toString();
    } catch {
      // Fall through to search.
    }
  }

  const search = new URL("https://www.google.com/search");
  search.searchParams.set("q", trimmed);
  return search.toString();
}

function looksLikeAddress(value: string) {
  if (/\s/u.test(value)) return false;
  try {
    const { hostname } = new URL(`https://${value}`);
    if (hostname === "localhost" || hostname.includes(":")) return true;
    if (/^(?:\d{1,3}\.){3}\d{1,3}$/u.test(hostname)) {
      return hostname.split(".").every((part) => Number(part) <= 255);
    }
    return /^(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z]{2,63}|xn--[a-z0-9-]{2,59})$/iu.test(hostname);
  } catch {
    return false;
  }
}

function message(reason: unknown) {
  return reason instanceof Error && reason.message ? reason.message : "Desktop browser action failed";
}

function formatBytes(value: number) {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${Math.round(value / 1024)} KB`;
  return `${(value / (1024 * 1024)).toFixed(1)} MB`;
}

// TaskControlNotice is the task page's status row with the control swap
// button. While the run holds the page, input the page refuses makes the
// button pulse: the owner takes the page with it first.
function TaskControlNotice({ page, text, onSwap }: { page: DesktopPage; text: (typeof copy)["en"] | (typeof copy)["zh"]; onSwap: () => void }) {
  const attention = page.control_attention ?? 0;
  const seen = useRef(attention);
  const [pulsing, setPulsing] = useState(false);
  useEffect(() => {
    if (attention <= seen.current) { seen.current = attention; return; }
    seen.current = attention;
    setPulsing(true);
    const timer = window.setTimeout(() => setPulsing(false), 1800);
    return () => window.clearTimeout(timer);
  }, [attention]);
  const swap = page.control_swap ?? "unavailable";
  const owner = page.interaction_state === "human";
  // Says who uses the page now; a page no run holds any more is read-only.
  const status = swap === "switching" ? text.switching : owner ? text.ownerHolds : swap === "take" ? text.agentHolds : text.readOnly;
  const label = owner ? text.returnControl : text.takeControl;
  const hint = owner ? text.returnControlHint : text.takeControlHint;
  const enabled = swap === "take" || swap === "return";
  return <div className={`desktopTaskNotice ${owner ? "owner" : ""}`} role="status">
    {owner ? <Hand size={13} /> : <LockKeyhole size={13} />}<span>{status}</span>
    <button type="button" className={`desktopControlSwap ${pulsing && !owner ? "attention" : ""}`} disabled={!enabled} onClick={onSwap} title={hint} aria-label={hint}>
      {owner ? <Undo2 size={13} aria-hidden="true" /> : <Hand size={13} aria-hidden="true" />}<span>{label}</span>
    </button>
  </div>;
}
