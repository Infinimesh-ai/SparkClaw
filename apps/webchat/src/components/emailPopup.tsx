import { createPortal } from "react-dom";
import { useMailWorkspace } from "../desktop/MailWorkspaceContext";
import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowLeft, AtSign, ChevronDown, Mail, Trash2, X } from "lucide-react";
import { api } from "../api/client";
import type { EmailMessage } from "../api/email";
import type { Copy, Language } from "../i18n";
import { formatDateTime } from "../lib/format";
import { useEmailPages } from "../hooks/useEmailPages";
import { useEmailLoginAlert } from "../hooks/useEmailLoginAlert";
import { useEmailStatus } from "../hooks/useEmailStatus";
import { useEmailViewing } from "../hooks/useEmailViewing";
import { EmailMessageCard } from "./emailMessage";
import { EmailSync } from "./emailSync";
import { EmailProgress, emailErrorLabel, emailMailboxLabel } from "./emailCommon";
import { EmailCompose, EmailDraftList, type EmailComposeTarget } from "./emailCompose";
import { ActionIcon } from "./ActionIcon";

type EmailViewScope = { mailboxId: string; query: string; searchDraft: string };
function uniqueAddresses(values: string[]) {
  const seen = new Set<string>();
  return values.map((value) => value.trim()).filter((value) => {
    const key = value.toLocaleLowerCase();
    if (!key || seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}
function emailInitials(value: string) {
  const name = value.split("@")[0]?.trim() || "?";
  return name.split(/[\s._-]+/).filter(Boolean).slice(0, 2).map((part) => part[0]?.toLocaleUpperCase()).join("") || "?";
}
export function EmailPopupEntry({ text, language, enabled = true, suspended = false, home = false }: { text: Copy; language: Language; enabled?: boolean; suspended?: boolean; home?: boolean }) {
  const workspace = useMailWorkspace();
  return <EmailPopupEntryContent key={workspace?.identity ?? "host"} text={text} language={language} entryEnabled={enabled} suspended={suspended} home={home} />;
}

function EmailPopupEntryContent({ text, language, entryEnabled, suspended, home }: { text: Copy; language: Language; entryEnabled: boolean; suspended: boolean; home: boolean }) {
  const workspace = useMailWorkspace();
  const enabled = entryEnabled && (workspace?.enabled ?? true);
  const loginRequired = useEmailLoginAlert(enabled);
  const [open, setOpen] = useState(false);
  const [selection, setSelection] = useState("");
  const [scope, setScope] = useState<EmailViewScope>(() => ({ mailboxId: "", query: "", searchDraft: "" }));
  return <>
    <button type="button" disabled={!enabled} className="iconButton emailEntryButton" title={loginRequired ? text.email.loginExpired : text.email.title} aria-label={text.email.title} aria-describedby={loginRequired ? "email-login-alert" : undefined} aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(true)}>{home ? <ActionIcon name="mail" active={open} /> : <Mail size={18} />}{loginRequired && <span className="emailLoginDot" aria-hidden="true" />}</button>
    {loginRequired && <span id="email-login-alert" className="emailAlertAccessible" role="status">{text.email.loginExpired}</span>}
    {open && createPortal(<EmailPopup text={text} language={language} selection={selection} onSelect={setSelection} initialScope={scope} onScopeChange={setScope} onClose={() => setOpen(false)} suspended={suspended} />, document.body)}
  </>;
}

export function EmailPopup({ text, language, selection, onSelect, onClose, suspended = false, initialScope, onScopeChange }: {
  text: Copy; language: Language; selection: string; onSelect: (id: string) => void; onClose: () => void; suspended?: boolean;
  initialScope?: EmailViewScope; onScopeChange?: (scope: EmailViewScope) => void;
}) {
  const workspace = useMailWorkspace();
  const enabled = !suspended && (workspace?.enabled ?? true);
  const dialog = useRef<HTMLDialogElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const [mailboxId, setMailboxId] = useState(initialScope?.mailboxId ?? "");
  const [query, setQuery] = useState(initialScope?.query ?? "");
  const [searchDraft, setSearchDraft] = useState(initialScope?.searchDraft ?? "");
  const [composeTarget, setComposeTarget] = useState<EmailComposeTarget | null>(null);
  const [draftsOpen, setDraftsOpen] = useState(false);
  const beforeClose = useRef<(() => Promise<boolean>) | null>(null);
  const registerBeforeClose = useCallback((handler: (() => Promise<boolean>) | null) => { beforeClose.current = handler; }, []);
  const viewChangeLock = useRef(false);
  const [viewChanging, setViewChanging] = useState(false);
  const [replyEditing, setReplyEditing] = useState(false);
  const onReplyEditingChange = useCallback((editing: boolean) => setReplyEditing(editing), []);
  async function changeView(action: () => void | Promise<void>) {
    if (viewChangeLock.current) return false;
    viewChangeLock.current = true; setViewChanging(true);
    try {
      if (beforeClose.current && !await beforeClose.current()) return false;
      await action();
      return true;
    } catch (reason) { setActionError(reason); return false; }
    finally { viewChangeLock.current = false; setViewChanging(false); }
  }
  async function closePopup() { await changeView(onClose); }
  async function openComposer(target: EmailComposeTarget) {
    return changeView(() => setComposeTarget({ ...target, instanceId: crypto.randomUUID() }));
  }
  const [detailVisible, setDetailVisible] = useState(Boolean(selection));
  const [viewport, setViewport] = useState<HTMLDivElement | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [deleteConfirm, setDeleteConfirm] = useState(false);
  const [deletingConversation, setDeletingConversation] = useState(false);
  const filters = `${mailboxId}\n${query}`;
  const loadConversations = useCallback(async (cursor: string, signal: AbortSignal) => {
    const result = await api.emailConversations({ mailbox_id: mailboxId, q: query, cursor, limit: 30 }, signal);
    return { ...result, items: result.conversations ?? [] };
  }, [mailboxId, query]);
  const conversations = useEmailPages(filters, loadConversations, enabled, `conversations\n${filters}`);
  const loadMessages = useCallback(async (cursor: string, signal: AbortSignal) => {
    const result = await api.emailMessages(selection, { cursor, limit: 30 }, signal);
    return { ...result, items: result.messages ?? [] };
  }, [selection]);
  const mails = useEmailPages<EmailMessage>(selection, loadMessages, enabled && Boolean(selection), `mails\n${selection}`);
  const overview = useEmailStatus(selection, enabled);
  const refresh = useCallback(async () => { await Promise.all([conversations.refresh(), mails.refresh(), overview.refresh()]); }, [conversations.refresh, mails.refresh, overview.refresh]);
  const selected = overview.detail;
  const displayMails = [...mails.items].sort((left, right) => Date.parse(left.sent_at || left.arrived_at) - Date.parse(right.sent_at || right.arrived_at));
  const viewed = useEmailViewing(enabled ? viewport : null, displayMails, () => { void refresh(); }, setActionError);
  const error = actionError || conversations.error || mails.error || overview.error;
  const title = selected?.title.trim() || text.email.untitled;
  // A mailbox that was never signed in has no ID and holds no mail to filter.
  const mailboxes = (overview.status?.mailboxes ?? []).filter((mailbox) => mailbox.id);
  const receivingLabel = (mail: EmailMessage) => {
    const mailbox = mailboxes.find((item) => item.id === mail.mailbox_id);
    return mailbox ? emailMailboxLabel(mailbox) : mail.receiving_address;
  };
  const receivingAddresses = uniqueAddresses(displayMails.map(receivingLabel));
  const senderAddresses = uniqueAddresses(displayMails.map((mail) => mail.from));
  const addressFallback = mails.loading ? text.email.loading : text.common.notSet;
  const latestReplyTarget = displayMails.filter((mail) => ["inbound", "received"].includes(mail.direction)).at(-1);
  const replyAnchor = useRef<{ selection: string; mail?: EmailMessage }>({ selection });
  if (replyAnchor.current.selection !== selection) replyAnchor.current = { selection };
  if (!replyAnchor.current.mail || !replyEditing) replyAnchor.current.mail = latestReplyTarget;
  const replyTarget = selected ? replyAnchor.current.mail : undefined;
  const historyState = displayMails.some((mail) => mail.history_state === "failed") ? "failed"
    : displayMails.some((mail) => mail.history_state === "pending") ? "pending"
    : displayMails.some((mail) => mail.history_state && mail.history_state !== "complete") ? "partial" : "complete";

  useEffect(() => {
    onScopeChange?.({ mailboxId, query, searchDraft });
  }, [mailboxId, query, searchDraft, onScopeChange]);
  useEffect(() => {
    if (suspended) return;
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const element = dialog.current;
    if (element?.showModal) element.showModal(); else element?.setAttribute("open", "");
    return () => { if (element?.close) element.close(); previous?.focus(); };
  }, [suspended]);
  useEffect(() => { if (viewport) viewport.scrollTop = 0; }, [viewport, selection]);
  useEffect(() => { setDeleteConfirm(false); }, [selection]);
  useEffect(() => {
    if (detailVisible && selected) dialog.current?.querySelector<HTMLElement>(".emailDetailHeader h2")?.focus({ preventScroll: true });
  }, [detailVisible, selected?.id]);
  async function select(id: string) {
    if (id === selection) { setDetailVisible(true); return; }
    await changeView(() => { onSelect(id); setDetailVisible(true); setActionError(null); });
  }
  async function changeFilters(nextMailbox: string, nextQuery: string) {
    if (nextMailbox === mailboxId && nextQuery === query) return;
    await changeView(() => {
      setMailboxId(nextMailbox); setQuery(nextQuery);
      onSelect(""); setDetailVisible(false); setComposeTarget(null); setActionError(null);
    });
  }
  async function deleteConversation() {
    if (!selected || deletingConversation) return;
    await changeView(async () => {
      setDeletingConversation(true); setActionError(null);
      try {
        await api.deleteEmailConversation(selected.id, { expected_version: selected.version, command_key: crypto.randomUUID() });
        onSelect(""); setDetailVisible(false); setDeleteConfirm(false);
        await conversations.refresh();
      } finally { setDeletingConversation(false); }
    });
  }
  return (
    <dialog ref={dialog} hidden={suspended} inert={suspended} className={`emailPopup ${detailVisible ? "detailVisible" : ""}`} aria-labelledby="email-popup-title" onSubmit={event => event.stopPropagation()} onCancel={(event) => { event.preventDefault(); void closePopup(); }} onKeyDown={(event) => {
      event.stopPropagation();
      if (event.key !== "Escape") return;
      const picker = event.target instanceof Element ? event.target.closest("select") : null;
      // Escape dismisses any open native picker before closing its mail window.
      if (picker && window.CSS?.supports("selector(select:open)") && picker.matches(":open")) return;
      event.preventDefault();
      void closePopup();
    }}>
      <header className="emailPopupHeader">
        <div className="emailPopupTitle"><span className="emailPopupTitleIcon"><ActionIcon name="mail" /></span><span><h2 id="email-popup-title">{text.email.title}</h2><p>{text.email.windowDescription}</p></span></div>
        <button className="iconButton emailPopupClose" onClick={() => void closePopup()} aria-label={text.common.close} title={text.common.close}><X size={19} /></button>
      </header>
      <fieldset disabled={!enabled || viewChanging} aria-busy={viewChanging} style={{ display: "contents", border: 0, padding: 0, margin: 0 }}>
      <form className="emailFilters" onSubmit={(event) => { event.preventDefault(); void changeFilters(mailboxId, searchDraft.trim()); }}>
        <label className="emailAddressFilter"><AtSign size={16} /><span className="emailAddressValue" aria-hidden="true">{mailboxId ? (() => { const selected = mailboxes.find((mailbox) => mailbox.id === mailboxId); return selected ? emailMailboxLabel(selected) : text.common.notSet; })() : text.email.allAddresses}</span><ChevronDown aria-hidden="true" /><select aria-label={text.email.receivingAddress} value={mailboxId} onChange={(event) => void changeFilters(event.target.value, query)}>
          <option value="">{text.email.allAddresses}</option>
          {mailboxes.map((mailbox) => <option value={mailbox.id} key={mailbox.id}>{emailMailboxLabel(mailbox)}</option>)}
        </select></label>
        <label className="emailSearch"><ActionIcon name="search" /><input ref={searchInput} type="search" aria-label={text.email.search} placeholder={text.email.search} value={searchDraft} onChange={(event) => setSearchDraft(event.target.value)} /><button type="submit" aria-label={text.email.searchAction} title={text.email.searchAction}><ActionIcon name="search" /></button></label>
        <div className="emailToolbarActions">
          <button className="emailTextButton" type="button" aria-expanded={Boolean(composeTarget)} onClick={() => void (composeTarget ? changeView(() => setComposeTarget(null)) : openComposer({ mode: "compose", mailboxId: mailboxId || undefined }))}><ActionIcon name="compose" active={Boolean(composeTarget)} /><span>{text.email.compose}</span></button>
          <button className="emailTextButton" type="button" aria-expanded={draftsOpen} onClick={() => setDraftsOpen(!draftsOpen)}><ActionIcon name="document" active={draftsOpen} /><span>{text.email.drafts}</span></button>
        </div>
      </form>
      {composeTarget && <EmailCompose key={composeTarget.instanceId ?? composeTarget.draftId ?? `${composeTarget.mode}:${composeTarget.mailId ?? "new"}`} target={composeTarget} language={language} mailboxes={mailboxes} text={text} onClose={() => setComposeTarget(null)} onBeforeClose={registerBeforeClose} onSent={() => { void refresh(); }} />}
      {draftsOpen && <EmailDraftList text={text} onSelect={(target) => { void openComposer(target).then((changed) => { if (changed) setDraftsOpen(false); }); }} />}
      <EmailSync status={overview.status} providers={overview.providers} mailboxId={mailboxId} text={text} language={language} onRefresh={refresh} onError={setActionError} />
      {error ? <div className="emailError" role="alert">{actionError ? emailErrorLabel(error, text) : text.email.loadFailed}<button className="emailTextButton" onClick={() => { setActionError(null); void refresh(); }}>{text.common.refresh}</button></div> : null}
      <div className={`emailPanes ${detailVisible ? "detailVisible" : ""}`}>
        <section className="emailConversationPane" aria-label={text.email.conversations}>
          <header className="emailConversationHeader"><h3 className="emailListTitle">{text.email.conversations}</h3><button type="button" onClick={() => searchInput.current?.focus()} aria-label={text.email.search} title={text.email.search}><ActionIcon name="search" /></button></header>
          <div className="emailConversationList" onKeyDown={(event) => {
            if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
            const buttons = [...event.currentTarget.querySelectorAll<HTMLButtonElement>(".emailConversationRow")];
            if (!buttons.length) return;
            const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
            const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 : (index + (event.key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
            buttons[next]?.focus(); event.preventDefault();
          }}>
            {conversations.items.length === 0 && <p className="emailEmpty">{conversations.loading ? text.email.loading : text.email.emptyConversations}</p>}
            {conversations.items.map((conversation) => {
              const sender = conversation.participants?.[0] || text.email.conversations;
              return <button key={conversation.id} className={`emailConversationRow ${selection === conversation.id ? "selected" : ""}`} aria-current={selection === conversation.id ? "true" : undefined} onClick={() => select(conversation.id)}>
                <span className="emailThreadAvatar" aria-hidden="true">{emailInitials(sender)}</span><span className="emailThreadCopy"><span className="emailThreadMeta"><strong>{sender}</strong>{conversation.last_activity_at && <time dateTime={conversation.last_activity_at}>{formatDateTime(conversation.last_activity_at, language)}</time>}</span><b>{conversation.title.trim() || text.email.untitled}</b><small>{(conversation.participants ?? []).slice(1).join(", ") || sender}</small><span className="emailThreadLabels">{conversation.unseen_count > 0 && <span className="emailUnseen">{conversation.unseen_count}</span>}</span></span>
              </button>;
            })}
            {conversations.nextCursor && <button className="emailLoadMore" disabled={conversations.loading} onClick={() => void conversations.loadMore()}>{text.email.moreConversations}</button>}
          </div>
        </section>
        <section className="emailDetailPane" aria-label={text.email.conversationDetail}>
          <button className="emailMobileBack emailTextButton" onClick={() => setDetailVisible(false)}><ArrowLeft size={16} />{text.email.conversations}</button>
          <div className="emailTimeline" ref={setViewport}>
            {selected ? <header className="emailDetailHeader">
              <div className="emailReaderHeading"><span className="emailThreadAvatar" aria-hidden="true">{emailInitials(replyTarget?.from || selected.participants?.[0] || title)}</span><span><h2 tabIndex={-1}>{title}</h2><p>{replyTarget?.from || selected.participants?.[0] || text.email.loading}</p></span></div>
              <dl className="emailConversationAddresses">
                <div><dt>{text.email.conversationReceivingEmail}</dt><dd>{receivingAddresses.length ? receivingAddresses.map((address) => <span key={address}>{address}</span>) : addressFallback}</dd></div>
                <div><dt>{text.email.conversationSenderEmail}</dt><dd>{senderAddresses.length ? senderAddresses.map((address) => <span key={address}>{address}</span>) : addressFallback}</dd></div>
              </dl>
              <div className="emailConversationDelete">
                {!deleteConfirm ? <button className="emailTextButton emailDangerText" type="button" disabled={deletingConversation} onClick={() => setDeleteConfirm(true)}><Trash2 size={14} />{text.email.deleteConversation}</button>
                  : <div className="emailDeleteConfirm" role="alert"><span>{text.email.deleteConversationConfirm}</span><button className="emailDangerButton" type="button" disabled={deletingConversation} onClick={() => void deleteConversation()}>{text.email.deleteConversation}</button><button className="emailTextButton" type="button" disabled={deletingConversation} onClick={() => setDeleteConfirm(false)}>{text.common.cancel}</button></div>}
              </div>
              <EmailProgress state={selected.processing_state} text={text} />
              {historyState !== "complete" && <p className="emailWarning" role="status">{historyState === "pending" ? text.email.historyPending : historyState === "failed" ? text.email.historyFailed : text.email.historyMissing}</p>}
            </header> : <p className="emailEmpty">{selection ? text.email.loading : text.email.selectConversation}</p>}
            {displayMails.map((mail, index) => <div key={mail.id}><EmailMessageCard mail={mail} receivingAddressLabel={receivingLabel(mail)} viewed={mail.viewed || viewed(mail.id)} text={text} language={language} expanded={index === displayMails.length - 1} onError={setActionError} /></div>)}
            {mails.nextCursor && <button className="emailLoadMore" disabled={mails.loading} onClick={() => void mails.loadMore()}>{text.email.moreMessages}</button>}
          </div>
          {replyTarget && !composeTarget && <EmailCompose key={`${selection}:${replyTarget.id}`} target={{ mode: "reply", mailId: replyTarget.id, mailboxId: replyTarget.mailbox_id, replyRecipient: replyTarget.from, sendingAddress: replyTarget.receiving_address }} variant="conversation" language={language} mailboxes={mailboxes} text={text} onClose={() => {}} onBeforeClose={registerBeforeClose} onEditingChange={onReplyEditingChange} onSent={() => { void refresh(); }} />}
        </section>
      </div>
      </fieldset>
    </dialog>
  );
}
