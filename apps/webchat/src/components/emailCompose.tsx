import { useEffect, useRef, useState } from "react";
import { Reply, Send } from "lucide-react";
import { api, APIError } from "../api/client";
import type { EmailComposeCapabilities, EmailDraft, EmailMailbox, EmailMessage } from "../api/email";
import type { Copy, Language } from "../i18n";
import { formatDateTime } from "../lib/format";
import { emailErrorLabel, emailMailboxLabel, emailSendFailureLabel, sendAdmissionStopped } from "./emailCommon";
import { MailAttachmentManifest, WorkspaceMailAttachments } from "../desktop/MailDraftAttachments";
import { useMailWorkspace } from "../desktop/MailWorkspaceContext";
import type { LocalFile } from "../desktop/clientStore";

export type EmailComposeTarget = { mode: "compose" | "reply" | "reply_all"; mailId?: string; mailboxId?: string; draftId?: string; instanceId?: string; replyRecipient?: string; sendingAddress?: string };
const splitAddresses = (value: string) => value.split(/[,;\n]/).map((x) => x.trim()).filter(Boolean);
// Text of a reply that has no draft yet, kept only in this application session.
// Persisted bodies stay in the server draft; failed saves never enter this cache.
const replyWork = new Map<string, { body: string; id: string; draftId?: string }>();

export function EmailCompose({ target, mailboxes, text, language, onClose, onBeforeClose, onEditingChange, onSent, variant = "full" }: {
  target: EmailComposeTarget; mailboxes: EmailMailbox[]; text: Copy; language: Language; onClose: () => void;
  onBeforeClose: (handler: (() => Promise<boolean>) | null) => void;
  onEditingChange?: (editing: boolean) => void;
  onSent?: (draft: EmailDraft) => void;
  variant?: "full" | "conversation";
}) {
  const workspace = useMailWorkspace();
  const replyWorkKey = variant === "conversation" && target.mailId && !target.draftId ? `${workspace?.identity ?? "browser"}:${target.mailboxId ?? ""}:${target.mailId}` : "";
  const previousReply = useRef(replyWorkKey ? replyWork.get(replyWorkKey) : undefined);
  const [draft, setDraft] = useState<EmailDraft | null>(null);
  const [capabilities, setCapabilities] = useState<EmailComposeCapabilities | null>(null);
  const [mailbox, setMailbox] = useState(target.mailboxId ?? mailboxes.find((m) => m.id && m.active_binding)?.id ?? "");
  const [to, setTo] = useState("");
  const [cc, setCC] = useState("");
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState(previousReply.current?.draftId ? "" : previousReply.current?.body ?? "");
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [selectingSource, setSelectingSource] = useState(false);
  const [saved, setSaved] = useState(false);
  const [attachmentIDs, setAttachmentIDs] = useState<string[]>([]);
  const [localFiles, setLocalFiles] = useState<LocalFile[]>([]);
  const [pendingFile, setPendingFile] = useState("");
  const [fileRevision, setFileRevision] = useState(0);
  const [review, setReview] = useState<EmailDraft | null>(null);
  const [requiresReview, setRequiresReview] = useState(false);
  const [reloadRequired, setReloadRequired] = useState(false);
  const active = useRef(true);
  const executing = useRef(false);
  const sendKey = useRef("");
  const initialId = useRef(previousReply.current?.id ?? crypto.randomUUID());
  const actionsEnabled = !workspace || workspace.enabled && workspace.sendEnabled;
  const actionsAllowed = useRef(actionsEnabled);
  actionsAllowed.current = actionsEnabled;
  const previousConnectionEnabled = useRef(workspace?.enabled);
  const attachmentsEnabled = Boolean(workspace?.enabled && workspace.attachmentsEnabled && capabilities?.workspace_attachments);
  function rememberReply(content: string, value = draft) {
    if (!replyWorkKey) return;
    if (!content && !value) { replyWork.delete(replyWorkKey); return; }
    replyWork.set(replyWorkKey, { body: value ? "" : content, id: initialId.current, draftId: value?.id });
  }
  function populate(value: EmailDraft) {
    setDraft(value); setMailbox(value.mailbox_id); setTo((value.to ?? []).join(", ")); setCC((value.cc ?? []).join(", ")); setSubject(value.subject); setBody(value.body);
    setAttachmentIDs((value.attachments ?? []).map(item => item.local_file_id));
    if (value.attachments?.length) setRequiresReview(true);
    setPendingFile(""); setReloadRequired(false); setSaved(true);
    if (value.state === "sent") replyWork.delete(replyWorkKey);
    else rememberReply("", value);
  }
  useEffect(() => {
    active.current = true;
    let mounted = true;
    async function load() {
      try {
        const caps = await api.emailComposeCapabilities();
        if (mounted) setCapabilities(caps);
        const savedDraftId = target.draftId ?? previousReply.current?.draftId;
        if (savedDraftId) {
          const value = await api.emailDraft(savedDraftId);
          if (mounted) populate(value);
        } else if (target.mode !== "compose" && variant !== "conversation") {
          const value = await api.saveEmailDraft({ id: initialId.current, expected_version: 0, mailbox_id: target.mailboxId ?? "", mode: target.mode, reply_mail_id: target.mailId, to: [], cc: [], subject: "", body: "" }).catch(async (reason) => {
            try { return await api.emailDraft(initialId.current); } catch { throw reason; }
          });
          if (mounted) populate(value);
        }
      } catch (reason) {
        if (mounted) {
          setError(reason);
          if (reason instanceof APIError && reason.status === 404 && previousReply.current?.draftId) {
            replyWork.delete(replyWorkKey); previousReply.current = undefined; initialId.current = crypto.randomUUID();
          }
        }
      }
      finally { if (mounted) setBusy(false); }
    }
    void load();
    return () => { mounted = false; active.current = false; };
  }, [target.mode, target.mailId, target.mailboxId, target.draftId, target.instanceId, variant]);
  useEffect(() => {
    const previous = previousConnectionEnabled.current;
    previousConnectionEnabled.current = workspace?.enabled;
    if (previous === workspace?.enabled || !workspace?.enabled) return;
    const controller = new AbortController();
    void api.emailComposeCapabilities().then(value => {
      if (!controller.signal.aborted) setCapabilities(value);
    }).catch(reason => { if (!controller.signal.aborted) setError(reason); });
    return () => controller.abort();
  }, [workspace?.enabled]);
  const listFiles = workspace?.listFiles;
  useEffect(() => {
    if (!attachmentsEnabled || !listFiles) return;
    let alive = true;
    void listFiles().then(files => { if (alive) setLocalFiles(files); }).catch(reason => { if (alive) setError(reason); });
    return () => { alive = false; };
  }, [attachmentsEnabled, listFiles, fileRevision]);
  const mode = draft?.mode ?? target.mode;
  const hasWorkspaceAttachments = !!draft?.attachments?.length;
  const locked = Boolean(draft && !["draft", "failed"].includes(draft.state));
  const canSave = actionsEnabled && !busy && !locked && !review && !reloadRequired && !pendingFile && (attachmentsEnabled || !attachmentIDs.length);
  const tooManyRecipients = Boolean(capabilities && splitAddresses(to).length + splitAddresses(cc).length > capabilities.max_to);
  const unsupported = tooManyRecipients || !capabilities || !capabilities[mode] || !capabilities.cc && splitAddresses(cc).length > 0 || splitAddresses(to).length > capabilities.max_to;
  const hasUnsavedWork = !saved && Boolean(to || cc || subject || body || attachmentIDs.length || pendingFile);
  const editing = busy || Boolean(review) || hasUnsavedWork || variant === "conversation" && Boolean(draft && !locked);
  useEffect(() => { onEditingChange?.(editing); }, [editing, onEditingChange]);
  useEffect(() => () => onEditingChange?.(false), [onEditingChange]);
  useEffect(() => {
    if (!hasUnsavedWork || locked) return;
    const protect = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", protect);
    return () => window.removeEventListener("beforeunload", protect);
  }, [hasUnsavedWork, locked]);
  function edited() { setSaved(false); setReview(null); }
  function addAttachment() {
    const file = localFiles.find(item => item.id === pendingFile);
    if (!attachmentsEnabled || !file || attachmentIDs.includes(file.id) || attachmentIDs.length >= 5) return;
    setAttachmentIDs(ids => [...ids, file.id]); setPendingFile(""); setRequiresReview(true); edited();
  }
  // The server finds the recipients and the subject in the original mail. They
  // come back in the draft, to be checked before anything is sent.
  async function startReply(replyMode: "reply" | "reply_all") {
    if (!actionsAllowed.current || executing.current || !target.mailId || !body.trim()) return;
    executing.current = true; setBusy(true); setError(null); setSaved(false);
    try {
      let recovered = false;
      const value = await api.saveEmailDraft({ id: initialId.current, expected_version: 0, mailbox_id: target.mailboxId ?? "", mode: replyMode, reply_mail_id: target.mailId, to: [], cc: [], subject: "", body }).catch(async (reason) => {
        // The answer to an earlier attempt may have been lost.
        try { const existing = await api.emailDraft(initialId.current); recovered = true; return existing; } catch { throw reason; }
      });
      if (active.current) {
        populate(value);
        if (recovered && value.state === "draft" && value.body !== body) { setBody(body); setSaved(false); }
      }
    } catch (reason) { if (active.current) setError(reason); }
    finally { executing.current = false; if (active.current) setBusy(false); }
  }
  async function save(send: boolean) {
    if (executing.current) return false;
    if (locked) return true;
    if (!canSave || send && unsupported) return false;
    executing.current = true; setBusy(true); setError(null); setSaved(false);
    try {
      const value = await api.saveEmailDraft({ id: draft?.id ?? initialId.current, expected_version: draft?.version ?? 0, mailbox_id: mailbox, mode, reply_mail_id: draft?.reply_mail_id ?? target.mailId, to: splitAddresses(to), cc: splitAddresses(cc), subject, body, ...(workspace || requiresReview ? { attachments: attachmentIDs.map(local_file_id => ({ local_file_id })) } : {}) });
      if (!active.current) return false;
      populate(value); setSaved(true);
      if (send) {
        if (requiresReview || value.attachments?.length) setReview(structuredClone(value));
        else if (actionsAllowed.current) await deliver(value);
      }
      return true;
    } catch (reason) {
      if (active.current) {
        setError(reason);
        if (reason instanceof APIError && reason.code === "email_conflict") { setReview(null); setReloadRequired(true); }
      }
      return false;
    }
    finally { executing.current = false; if (active.current) setBusy(false); }
  }
  async function deliver(value: EmailDraft) {
    sendKey.current = crypto.randomUUID(); setReview(null);
    setDraft({ ...value, state: "sending" });
    try {
      const sent = await api.sendEmailDraft(value.id, value.version, sendKey.current);
      if (active.current) { populate(sent); if (sent.state === "sent") onSent?.(sent); }
    } catch (reason) {
      if (active.current) {
        if (sendAdmissionStopped(reason)) {
          setDraft(value);
        } else if (reason instanceof APIError && ["email_conflict", "email_attachment_changed", "email_attachment_invalid"].includes(reason.code)) {
          // These errors precede send intent. Keep local content and require an
          // explicit reload before reviewing another authoritative version.
          setDraft(value); setReloadRequired(true);
        } else {
          // A stale draft read cannot disprove an uncertain send. Only explicit
          // reconciliation of the original send can unlock this message.
          setDraft({ ...value, state: "unknown" });
        }
      }
      throw reason;
    }
  }
  async function confirmSend() {
    const snapshot = review;
    if (!actionsAllowed.current || executing.current || !snapshot || snapshot.id !== draft?.id || snapshot.version !== draft.version || locked || unsupported || snapshot.attachments?.length && !attachmentsEnabled) return;
    executing.current = true; setBusy(true); setError(null);
    try { await deliver(snapshot); }
    catch (reason) { if (active.current) setError(reason); }
    finally { executing.current = false; if (active.current) setBusy(false); }
  }
  async function reload() {
    if (!actionsAllowed.current || executing.current) return;
    executing.current = true; setBusy(true); setError(null);
    try { const value = await api.emailDraft(draft?.id ?? initialId.current); if (active.current) { populate(value); setReview(null); setSaved(true); } }
    catch (reason) { if (active.current) setError(reason); }
    finally { executing.current = false; if (active.current) setBusy(false); }
  }
  async function reconcile(sentMailId?: string) {
    if (!actionsAllowed.current || !draft || executing.current) return;
    executing.current = true; setBusy(true); setError(null);
    try {
      const result = sentMailId ? await api.reconcileEmailDraft(draft.id, sentMailId) : await api.reconcileEmailDraft(draft.id);
      if (active.current) { populate(result); setSelectingSource(false); if (result.state === "sent") onSent?.(result); }
    } catch (reason) { if (active.current) setError(reason); }
    finally { executing.current = false; if (active.current) setBusy(false); }
  }
  async function resolve(resolution: "confirmed_sent" | "confirmed_not_sent" | "accept_unknown") {
    if (!actionsAllowed.current || !draft || executing.current) return;
    executing.current = true; setBusy(true); setError(null);
    try {
      const result = await api.resolveEmailDraft(draft.id, draft.version, resolution);
      if (active.current) populate(result);
    } catch (reason) { if (active.current) setError(reason); }
    finally { executing.current = false; if (active.current) setBusy(false); }
  }
  const sentLabel = (value: EmailDraft) => value.confirmation_source === "owner_confirmed_capture" ? text.email.sendOwnerConfirmed :
    value.confirmation_source === "user_confirmed" ? text.email.sendUserConfirmed : text.email.sendSucceeded;
  const closeHandler = useRef<() => Promise<boolean>>(async () => true);
  closeHandler.current = async () => {
    if (locked) return true;
    if (busy || executing.current) return false;
    if (!draft && variant === "conversation") { rememberReply(body); return true; }
    if (saved || (!draft && !to && !cc && !subject && !body && !attachmentIDs.length && !pendingFile)) return true;
    return save(false);
  };
  useEffect(() => {
    onBeforeClose(() => closeHandler.current());
    return () => onBeforeClose(null);
  }, [onBeforeClose]);
  async function close() { if (await closeHandler.current()) onClose(); }
  const compact = variant === "conversation";
  const sendingMailbox = mailboxes.find(item => item.id === (draft?.mailbox_id ?? mailbox));
  const sendingAddress = sendingMailbox ? emailMailboxLabel(sendingMailbox) : target.sendingAddress || text.common.notSet;
  if (compact && !draft) {
    const ready = !busy && actionsEnabled && Boolean(body.trim());
    return <section className="emailReplyComposer" aria-label={text.email.reply}>
      <header><span className="emailReplyIcon"><Reply size={16} /></span><h3>{text.email.reply}</h3></header>
      <p className="emailReplyRecipient" aria-label={language === "zh" ? "回复身份" : "Reply identity"}><span>{text.email.sendingAddress}: {sendingAddress}</span>{" → "}<span>{text.email.replyRecipient}: {target.replyRecipient || text.common.notSet}</span></p>
      <textarea aria-label={text.email.body} rows={3} value={body} placeholder={text.email.bodyPlaceholder} disabled={busy} onChange={(event) => { const value = event.target.value; setBody(value); rememberReply(value); }} />
      {error ? <p role="alert">{emailErrorLabel(error, text)}</p> : null}
      {!busy && capabilities && !capabilities.reply && <p className="emailWarning">{text.email.sendUnsupported}</p>}
      <footer><span>{text.email.replyHelp}</span><div className="emailReplyActions">
        <button className="emailTextButton" type="button" disabled={!ready || !capabilities?.reply_all} onClick={() => void startReply("reply_all")}>{text.email.replyAll}</button>
        <button className="emailReplyPrimary" type="button" disabled={!ready || !capabilities?.reply} onClick={() => void startReply("reply")}><Reply size={15} />{busy ? text.common.running : text.email.reply}</button>
      </div></footer>
    </section>;
  }
  const canSend = canSave && !unsupported && Boolean(mailbox) && splitAddresses(to).length > 0 && Boolean(subject.trim()) && Boolean(body.trim());
  return <section className={compact ? "emailReplyComposer emailReplyDraft" : "emailComposer"} aria-label={mode === "compose" ? text.email.compose : mode === "reply_all" ? text.email.replyAll : text.email.reply}>
    <header><h3>{mode === "compose" ? text.email.compose : mode === "reply_all" ? text.email.replyAll : text.email.reply}</h3>{!compact && <button className="emailTextButton" disabled={busy && !locked} onClick={() => void close()}>{text.common.close}</button>}</header>
    <fieldset disabled={busy || locked || !!review}>
      {compact ? <p className="emailReplyRecipient">{text.email.sendingAddress}: {sendingAddress}</p> : <label>{text.email.sendingAddress}<select value={mailbox} disabled={mode !== "compose"} onChange={(e) => { setMailbox(e.target.value); edited(); }}>
        {!mailbox && <option value="">{text.email.noSendingAccount}</option>}
        {mailboxes.filter((m) => m.id && (m.active_binding || m.id === mailbox)).map((m) => <option key={m.id} value={m.id}>{emailMailboxLabel(m)}</option>)}
      </select></label>}
      <label>{text.email.to}<input value={to} placeholder={text.email.recipientHint} onChange={(e) => { setTo(e.target.value); edited(); }} /></label>
      <label>{text.email.cc}<input value={cc} placeholder={text.email.recipientHint} onChange={(e) => { setCC(e.target.value); edited(); }} /></label>
      {!compact && <label>{text.email.subject}<input value={subject} required placeholder={text.email.subjectRequired} onChange={(e) => { setSubject(e.target.value); edited(); }} /></label>}
      <label className={compact ? "emailReplyBody" : undefined}>{text.email.body}<textarea rows={compact ? 7 : 8} value={body} placeholder={text.email.bodyPlaceholder} onChange={(e) => { setBody(e.target.value); edited(); }} /></label>
      {!locked && (attachmentsEnabled || attachmentIDs.length > 0) && <WorkspaceMailAttachments language={language} ids={attachmentIDs} files={localFiles} saved={draft?.attachments ?? []} pendingFile={pendingFile} onPendingFile={value => { setPendingFile(value); edited(); }} onRefresh={() => setFileRevision(value => value + 1)} onAdd={addAttachment} onRemove={id => { setAttachmentIDs(ids => ids.filter(item => item !== id)); setRequiresReview(true); edited(); }} enabled={attachmentsEnabled}/>}
    </fieldset>
    {review && <section role="region" aria-label={language === "zh" ? "发送确认" : "Send confirmation"}>
      <p>{language === "zh" ? `确认发送版本 ${review.version}` : `Confirm sending version ${review.version}`}</p>
      <p>{text.email.from}: {mailboxes.find(item => item.id === review.mailbox_id)?.address || target.sendingAddress || text.common.notSet}</p>
      <p>{review.to.join(", ")}{review.cc.length ? ` · CC: ${review.cc.join(", ")}` : ""}</p>
      <strong>{review.subject}</strong><pre className="emailOriginalBody">{review.body}</pre>
      <MailAttachmentManifest language={language} attachments={review.attachments ?? []}/>
      <button className="emailTextButton" type="button" disabled={busy} onClick={() => setReview(null)}>{language === "zh" ? "返回修改" : "Edit message"}</button>
      <button className="emailTextButton emailComposeSend" type="button" disabled={busy || !actionsEnabled || unsupported || (!!review.attachments?.length && !attachmentsEnabled)} onClick={() => void confirmSend()}>{language === "zh" ? "确认发送此版本" : "Confirm sending this version"}</button>
    </section>}
    {!review && hasWorkspaceAttachments && <MailAttachmentManifest language={language} attachments={draft?.attachments ?? []}/>}
    {!actionsEnabled && <p role="status">{language === "zh" ? "邮件操作暂不可用。未保存的编辑保留在本窗口中；连接与授权恢复后可继续。" : "Mail actions are unavailable. Unsaved edits remain in this window until connection and authorization recover."}</p>}
    {reloadRequired && <p role="status">{language === "zh" ? "草稿或附件已变化，此次未发送。请重新读取草稿，再保存并确认当前文件。重新读取会替换未保存的编辑。" : "The draft or its attachments changed; this attempt was not sent. Reload the draft, then save and review the current files. Reloading replaces unsaved edits."} <button className="emailTextButton" type="button" disabled={busy || !actionsEnabled} onClick={() => void reload()}>{language === "zh" ? "重新读取草稿" : "Reload draft"}</button></p>}
    {error ? <p role="alert">{emailErrorLabel(error, text)}</p> : null}
    {unsupported && !busy && <p className="emailWarning">{tooManyRecipients ? text.email.recipientLimit : text.email.sendUnsupported}</p>}
    {draft?.state === "sent" && <div role="status"><p>{sentLabel(draft)}</p><p>{draft.sent_mail_id ? text.email.sendEvidenceLinked : text.email.sendEvidencePending}</p></div>}
    {draft && ["sent", "sending", "unknown"].includes(draft.state) && !draft.sent_mail_id && <button className="emailTextButton" disabled={busy || !actionsEnabled} onClick={() => void reconcile()}>{text.email.reconcileSend}</button>}
    {draft && ["sent", "sending", "unknown"].includes(draft.state) && !draft.sent_mail_id && <button className="emailTextButton" disabled={busy || !actionsEnabled} onClick={() => setSelectingSource(!selectingSource)}>{text.email.selectSentSource}</button>}
    {selectingSource && draft && <EmailSentSources mailboxId={draft.mailbox_id} text={text} language={language} disabled={busy || !actionsEnabled} onConfirm={(id) => void reconcile(id)} />}
    {draft && ["sending", "unknown"].includes(draft.state) && <p role="status">{busy ? text.email.sending : text.email.sendUnknown}</p>}
    {draft?.state === "unknown" && !busy && <p>{text.email.resolveSendPrompt}{" "}
      <button className="emailTextButton" type="button" disabled={!actionsEnabled} onClick={() => void resolve("confirmed_sent")}>{text.email.resolveConfirmedSent}</button>
      <button className="emailTextButton" type="button" disabled={!actionsEnabled} onClick={() => void resolve("confirmed_not_sent")}>{text.email.resolveConfirmedNotSent}</button>
      <button className="emailTextButton" type="button" disabled={!actionsEnabled} onClick={() => void resolve("accept_unknown")}>{text.email.resolveAcceptUnknown}</button></p>}
    {draft?.state === "failed" && <p role="alert">{emailSendFailureLabel(draft.error_code, text)}</p>}
    {saved && draft?.state === "draft" && <p role="status">{text.email.draftSaved}</p>}
    {!review && <footer><button className="emailTextButton" disabled={!canSave || !mailbox} onClick={() => void save(false)}>{text.email.saveDraft}</button>{compact ? <button className="emailReplyPrimary" disabled={!canSend} onClick={() => void save(true)}><Send size={15} />{text.email.sendReply}</button> : <button className="emailTextButton emailComposeSend" disabled={!canSend} onClick={() => void save(true)}>{text.email.send}</button>}</footer>}
  </section>;
}

export function EmailDraftList({ text, onSelect }: { text: Copy; onSelect: (target: EmailComposeTarget) => void }) {
  const [items, setItems] = useState<EmailDraft[]>([]);
  const [cursor, setCursor] = useState("");
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    const controller = new AbortController();
    api.emailDrafts({}, controller.signal).then((r) => { if (!controller.signal.aborted) { setItems(r.items ?? []); setCursor(r.next_cursor ?? ""); } }).catch((e) => { if (!controller.signal.aborted) setError(e); }).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, []);
  async function more() {
    if (busy) return;
    setBusy(true); setError(null);
    try { const r = await api.emailDrafts({ cursor }); setItems((old) => [...old, ...(r.items ?? []).filter((item) => !old.some((previous) => previous.id === item.id))]); setCursor(r.next_cursor ?? ""); }
    catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="emailRules"><h3>{text.email.drafts}</h3>{error ? <p role="alert">{emailErrorLabel(error, text)}</p> : null}
    {!busy && !items.length && <p>{text.email.emptyDrafts}</p>}
    {items.map((item) => <button className="emailTextButton" key={item.id} onClick={() => onSelect({ mode: item.mode, draftId: item.id })}>{item.subject || text.email.untitled}<small aria-label={text.email.draftState}>{item.state === "sent" ? item.confirmation_source === "owner_confirmed_capture" ? text.email.sendOwnerConfirmed : item.confirmation_source === "user_confirmed" ? text.email.sendUserConfirmed : text.email.sendSucceeded : item.state === "unknown" || item.state === "sending" ? text.email.sendUnknown : item.state === "failed" ? text.email.sendFailed : text.email.draftSaved}</small></button>)}
    {cursor && <button className="emailTextButton" disabled={busy} onClick={() => void more()}>{text.email.moreDrafts}</button>}
  </section>;
}

function EmailSentSources({ mailboxId, text, language, disabled, onConfirm }: { mailboxId: string; text: Copy; language: Language; disabled: boolean; onConfirm: (id: string) => void }) {
  const [items, setItems] = useState<EmailMessage[]>([]);
  const [selected, setSelected] = useState<EmailMessage | null>(null);
  const [cursor, setCursor] = useState("");
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    const controller = new AbortController(); setBusy(true); setError(null); setSelected(null); setItems([]); setCursor("");
    api.emailSentSources({ mailbox_id: mailboxId, q: query, limit: 20 }, controller.signal).then((r) => {
      if (!controller.signal.aborted) { setItems(r.messages ?? []); setCursor(r.next_cursor ?? ""); }
    }).catch((e) => { if (!controller.signal.aborted) setError(e); }).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, [mailboxId, query]);
  // Lists carry only the headers; the body to compare comes with the mail.
  async function select(item: EmailMessage) {
    setSelected(null); setBusy(true); setError(null);
    try { setSelected(await api.emailMessage(item.id)); }
    catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function more() {
    setBusy(true); setError(null);
    try { const r = await api.emailSentSources({ mailbox_id: mailboxId, q: query, cursor, limit: 20 }); setItems((old) => [...old, ...(r.messages ?? [])]); setCursor(r.next_cursor ?? ""); }
    catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="emailRules" aria-label={text.email.selectSentSource}>
    <p>{text.email.sentSourceHelp}</p>
    <input aria-label={text.email.search} value={query} disabled={busy || disabled} onChange={(e) => setQuery(e.target.value)} />
    {error ? <p role="alert">{emailErrorLabel(error, text)}</p> : null}
    {!busy && !items.length && <p>{text.email.noSentSources}</p>}
    {items.map((item) => <button className="emailTextButton" disabled={busy || disabled} key={item.id} aria-pressed={selected?.id === item.id} onClick={() => void select(item)}>{item.subject || text.email.untitled}<small>{item.to.join(", ")} · {formatDateTime(item.sent_at || item.arrived_at, language)}</small></button>)}
    {cursor && <button className="emailTextButton" disabled={busy || disabled} onClick={() => void more()}>{text.email.moreSentSources}</button>}
    {selected && <div><small>{text.email.originalSubject}</small><h4>{selected.subject}</h4><p>{text.email.to}: {selected.to.join(", ")}</p><p>{text.email.cc}: {selected.cc.join(", ")}</p><pre className="emailOriginalBody">{selected.body_text}</pre><button className="emailTextButton" disabled={busy || disabled} onClick={() => onConfirm(selected.id)}>{text.email.confirmSentSource}</button></div>}
  </section>;
}
