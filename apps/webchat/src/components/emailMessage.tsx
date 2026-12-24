import { useState } from "react";
import { useMailWorkspace } from "../desktop/MailWorkspaceContext";
import { EmailRenderPreview } from "./emailRenderPreview";
import { FileDown, Paperclip } from "lucide-react";
import type { EmailMessage } from "../api/email";
import { openEmailFile } from "../api/client";
import type { Copy, Language } from "../i18n";
import { formatDateTime } from "../lib/format";

export function EmailMessageCard({ mail, viewed, text, language, onError, expanded = false, receivingAddressLabel }: {
  mail: EmailMessage; viewed: boolean; text: Copy; language: Language;
  onError: (reason: unknown) => void;
  expanded?: boolean;
  receivingAddressLabel?: string;
}) {
  const workspace = useMailWorkspace();
  // Lists carry only the headers; the rest arrives when the mail is expanded.
  const [detail, setDetail] = useState<EmailMessage | null>(null);
  const attachments = detail?.attachments ?? mail.attachments ?? [];
  const download = (part = "", name = "original.eml") => workspace ? workspace.download(mail.mailbox_id, mail.id, part) : openEmailFile(mail.id, part, name);
  const time = mail.sent_at || mail.arrived_at;
  const outgoing = ["sent", "outbound"].includes(mail.direction);
  const direction = outgoing ? text.email.outgoing : ["received", "inbound"].includes(mail.direction) ? text.email.incoming : text.email.title;
  const sender = outgoing ? text.email.me : mail.from || text.common.notSet;
  return (
    <article className={`emailMessage emailConversationMessage ${outgoing ? "outgoing" : "incoming"} ${viewed ? "" : "unseen"}`} data-email-mail-id={mail.id} aria-label={mail.subject || text.email.untitled}>
      <header className="emailMessageHeading">
        <span className="emailConversationAvatar" aria-hidden="true">{sender.trim().slice(0, 1).toUpperCase() || "@"}</span>
        <span className="emailConversationSender"><strong>{sender}</strong><small>{direction}</small></span>
        {!viewed && <span className="emailUnseen">{text.email.unseen}</span>}
        <time dateTime={time}>{!mail.sent_at && `${text.email.arrivalTime}: `}{formatDateTime(time, language)}</time>
      </header>
      <p className="emailReplyRecipient emailMessageIdentity" aria-label={outgoing ? text.email.sendingAddress : text.email.receivingAddress}>
        {outgoing ? <>{text.email.from}: {mail.from || text.common.notSet}{" → "}{text.email.to}: {(mail.to ?? []).join(", ") || text.common.notSet}</> : <>{text.email.receivingAddress}: {receivingAddressLabel || mail.receiving_address || text.common.notSet}</>}
      </p>
      {mail.local_send_id && !mail.original_available && <p className="emailNotice">{mail.confirmation_source === "owner_confirmed_capture" ? text.email.sendOwnerConfirmed : text.email.sendSucceeded} · {text.email.sendEvidencePending}</p>}
      {(detail ?? mail).verification && <p className="emailNotice emailVerificationMark">{text.email.verification}</p>}
      <EmailRenderPreview mail={mail} text={text} initiallyOpen={expanded} onDetail={setDetail} />
      <div className="emailMessageActions">
        {mail.original_purged && <span className="emailNotice">{text.email.originalPurged}</span>}
        {mail.original_available && <button className="emailTextButton" onClick={() => void download().catch(onError)}><FileDown size={14} />{text.email.originalDownload}</button>}
        {attachments.map((attachment) => <button className="emailTextButton" key={attachment.id} disabled={!attachment.available} onClick={() => void download(attachment.id, attachment.name).catch(onError)} title={attachment.available ? attachment.name : text.email.sourceUnavailable}>
          <Paperclip size={14} /><span>{attachment.name}</span>{attachment.size !== undefined && <small>{Math.ceil(attachment.size / 1024)} KB</small>}
        </button>)}
      </div>
    </article>
  );
}
