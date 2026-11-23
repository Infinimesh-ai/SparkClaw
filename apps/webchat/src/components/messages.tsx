// Chat message rendering: bubbles, attachments, inline markdown-ish text,
// workspace images/screenshots, and stream status lines.
import { Component, createRef, Fragment, useEffect, useState } from "react";
import type { ReactNode } from "react";
import { Download, File as PlainFile, FileArchive, FileSearch, FileAudio, FileCode, FileQuestion, FileSpreadsheet, FileText, FileVideo, LoaderCircle, Presentation } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { fetchAuthedBlob, fetchDocumentFile, openDocumentFile, workspaceScreenshotURL } from "../api/client";
import { cssToken, formatTime } from "../lib/format";
import { MESSAGE_STREAM_STARTED_EVENT } from "../lib/messageStream";
import { parseMessageDisclosure } from "../lib/messageDisclosure";
import { readableMath } from "../lib/readableMath";
import { useSmoothReveal } from "../lib/smoothReveal";
import type { Message, MessageAttachment, MessageMediaLocator } from "../api/types";
import type { Copy, Language } from "../i18n";

export type StreamStatus = {
  id: string;
  type: string;
  text: string;
};

export function MessageBubble({
  message,
  streamStatuses,
  text,
  language,
  inProgress = false,
  sessionSource,
  scrollAnchorId
}: {
  message: Message;
  streamStatuses: StreamStatus[];
  text: Copy;
  language: Language;
  inProgress?: boolean;
  sessionSource?: string;
  scrollAnchorId?: string;
}) {
  const anchor = scrollAnchorId ?? message.id;
  // A user's pictures and files sit above the bubble on the right, as ChatGPT shows them.
  const sent = message.role === "user" && Boolean(message.attachments?.length);
  const sentAttachments = sent && (
    <MessageAttachments attachments={message.attachments!} sessionId={message.session_id} text={text} sent
      messageId={message.id} scrollAnchorId={anchor} />
  );
  if (sent && !message.content.trim() && sessionSource !== "mcp" && !message.requested_media?.length) return sentAttachments;
  const bubble = (
    <article className={`message ${message.role}`} data-message-id={message.id} data-scroll-anchor={anchor}>
      {(message.role !== "user" || sessionSource === "mcp") && <div className="messageMeta">
        {message.role === "user" && <span>{text.chat.requirement}</span>}
        {message.role !== "user" && message.created_at && <time>{formatTime(message.created_at, language)}</time>}
      </div>}
      {!sent && message.attachments && message.attachments.length > 0 && (
        <MessageAttachments attachments={message.attachments} sessionId={message.session_id} text={text} inlineOutputs={message.role === "assistant"} />
      )}
      {inProgress && !message.content.trim() && <div className="taskProgress" role="status"><LoaderCircle size={15} aria-hidden="true" /><span>{text.chat.waiting}</span></div>}
      {streamStatuses.length > 0 && <StreamStatusList statuses={inProgress ? streamStatuses.filter(status => status.id !== "waiting") : streamStatuses} />}
      {message.content.trim() && <MessageContent content={message.content} sessionId={message.session_id} text={text} allowDetails={message.role === "assistant"} inProgress={inProgress} />}
      {message.requested_media && message.requested_media.length > 0 && (
        <RequestedMedia locators={message.requested_media} text={text} />
      )}
    </article>
  );
  return sent ? <>{sentAttachments}{bubble}</> : bubble;
}

export function TaskProgressMessage({ id, sessionId, createdAt, text, language, content = "", scrollAnchorId, direct = false }: {
  id: string; sessionId: string; createdAt: string; text: Copy; language: Language; content?: string; scrollAnchorId?: string; direct?: boolean;
}) {
  const shown = useSmoothReveal(direct ? "" : content);
  return <MessageBubble message={{ id: `progress:${id}`, session_id: sessionId, role: "assistant", content: direct ? content : shown, created_at: createdAt }}
    scrollAnchorId={scrollAnchorId} inProgress streamStatuses={[]} text={text} language={language} />;
}

export function RequestedMedia({ locators, text }: { locators: MessageMediaLocator[]; text: Copy }) {
  return (
    <div className="requestedMedia" aria-label={text.chat.requestedMedia}>
      <small>{text.chat.requestedMediaUnverified}</small>
      {locators.map((locator, index) => {
        const value = locator.path || locator.name || locator.query || text.common.notSet;
        return (
          <div className="requestedMediaItem" key={`${value}-${index}`}>
            <FileQuestion size={15} />
            <span>
              {locator.caption && <strong>{locator.caption}</strong>}
              <span>{value}</span>
            </span>
          </div>
        );
      })}
    </div>
  );
}

export function MessageAttachments({
  attachments,
  sessionId,
  text,
  inlineOutputs = false,
  sent = false,
  messageId,
  scrollAnchorId
}: {
  attachments: MessageAttachment[];
  sessionId: string;
  text: Copy;
  inlineOutputs?: boolean;
  /** Attachments of a user's message, shown above its bubble. */
  sent?: boolean;
  messageId?: string;
  scrollAnchorId?: string;
}) {
  const inlineImages = inlineOutputs ? attachments.filter(isImageAttachment) : [];
  const outputFiles = inlineOutputs ? attachments.filter((attachment) => !isImageAttachment(attachment)) : [];
  const ordinaryAttachments = inlineOutputs ? [] : attachments;
  const pictures = ordinaryAttachments.filter(isImageAttachment);
  const files = ordinaryAttachments.filter((attachment) => !isImageAttachment(attachment));
  const open = (attachment: MessageAttachment) => void openDocumentFile(attachment.rel_path, sessionId).catch(() => undefined);
  return (
    <>
      {inlineImages.map((attachment) => (
        <WorkspaceMediaImage
          key={`${attachment.artifact_id ?? attachment.rel_path}-${attachment.rel_path}`}
          path={attachment.rel_path}
          sessionId={sessionId}
          alt={attachment.caption || attachment.name || attachment.rel_path}
        />
      ))}
      {outputFiles.map((attachment) => (
        <WorkspaceDocumentResult
          key={`${attachment.artifact_id ?? attachment.rel_path}-${attachment.rel_path}`}
          path={attachment.rel_path}
          sessionId={sessionId}
          label={text.chat.modifiedFile}
          text={text}
        />
      ))}
      {ordinaryAttachments.length > 0 && (
        <div className={`messageAttachments${sent ? " sent" : ""}`} {...(sent ? { "data-message-id": `${messageId}:attachments`, "data-scroll-anchor": scrollAnchorId } : {})}>
          {pictures.length > 0 && (
            <div className={`messageAttachmentPictures${pictures.length > 1 ? " several" : ""}`}>
              {pictures.map((attachment) => {
                const name = attachment.name || attachment.rel_path;
                return (
                  <button
                    key={`${attachment.artifact_id ?? attachment.rel_path}-${attachment.rel_path}`}
                    className="messageAttachment image"
                    type="button"
                    title={`${text.chat.openAttachment}: ${name}`}
                    aria-label={`${text.chat.openAttachment}: ${name}`}
                    onClick={() => open(attachment)}
                  >
                    <WorkspaceFileImage path={attachment.rel_path} sessionId={sessionId} alt={name} />
                  </button>
                );
              })}
            </div>
          )}
          {files.map((attachment) => {
            const name = attachment.name || attachment.rel_path;
            const kind = attachmentKind(name, attachment.content_type);
            const Icon = ATTACHMENT_ICONS[kind];
            return (
              <button
                key={`${attachment.artifact_id ?? attachment.rel_path}-${attachment.rel_path}`}
                className="messageAttachment file"
                type="button"
                title={`${text.chat.openAttachment}: ${name}`}
                onClick={() => open(attachment)}
              >
                <span className="messageAttachmentIcon" data-kind={kind} aria-hidden="true"><Icon size={20} /></span>
                <span className="messageAttachmentText">
                  <strong>{name}</strong>
                  <small>{text.chat.attachmentKinds[kind]}</small>
                </span>
              </button>
            );
          })}
        </div>
      )}
    </>
  );
}

type AttachmentKind = keyof Copy["chat"]["attachmentKinds"];

const ATTACHMENT_ICONS: Record<AttachmentKind, LucideIcon> = {
  pdf: FileText, document: FileText, spreadsheet: FileSpreadsheet, presentation: Presentation, archive: FileArchive,
  code: FileCode, text: FileText, audio: FileAudio, video: FileVideo, file: PlainFile
};

/** The kind a file card names, from its content type or extension. */
export function attachmentKind(name: string, contentType = ""): AttachmentKind {
  const type = contentType.toLowerCase();
  const ext = (name.toLowerCase().match(/\.([a-z0-9]+)$/)?.[1]) ?? "";
  if (type === "application/pdf" || ext === "pdf") return "pdf";
  if (["xls", "xlsx", "csv", "tsv", "ods", "numbers"].includes(ext) || type.includes("spreadsheet") || type === "text/csv") return "spreadsheet";
  if (["ppt", "pptx", "odp", "key"].includes(ext) || type.includes("presentation")) return "presentation";
  if (["doc", "docx", "rtf", "odt", "pages"].includes(ext) || type.includes("wordprocessing") || type === "application/msword") return "document";
  if (["zip", "rar", "7z", "gz", "tgz", "tar", "bz2", "xz"].includes(ext) || /zip|compressed|x-tar/.test(type)) return "archive";
  if (["js", "ts", "tsx", "jsx", "py", "go", "java", "kt", "swift", "c", "cc", "cpp", "h", "rs", "rb", "php", "sh", "json", "yaml", "yml", "xml", "html", "css", "sql"].includes(ext)) return "code";
  if (["txt", "md", "markdown", "log"].includes(ext) || type.startsWith("text/")) return "text";
  if (type.startsWith("audio/")) return "audio";
  if (type.startsWith("video/")) return "video";
  return "file";
}

export function isImageContentType(contentType?: string) {
  return (contentType || "").toLowerCase().startsWith("image/");
}

export function isImageAttachment(attachment: MessageAttachment) {
  if (isImageContentType(attachment.content_type)) return true;
  return attachment.rel_path.startsWith("media/");
}

export function StreamStatusList({ statuses }: { statuses: StreamStatus[] }) {
  if (statuses.length === 0) return null;
  return (
    <div className="streamStatusList">
      {statuses.map((status) => (
        <span key={status.id} className={`streamStatus ${cssToken(status.type)}`}>
          {status.text}
        </span>
      ))}
    </div>
  );
}

export function streamStatusFromEvent(event: string, data: unknown, text: Copy): StreamStatus | null {
  if (event === MESSAGE_STREAM_STARTED_EVENT) {
    return { id: "waiting", type: "waiting", text: text.chat.waiting };
  }
  const payload = streamPayload(data);
  if (event.startsWith("tool_call.")) {
    const tool = stringField(payload, "tool");
    const label = tool ? `：${tool}` : "";
    if (event === "tool_call.started") {
      // A running call may carry a short progress note, such as a document
      // index being built; it replaces the generic started line.
      const progress = stringField(payload, "progress");
      return { id: `tool:${tool || "unknown"}`, type: "tool_started", text: progress || `${text.chat.toolStarted}${label}` };
    }
    if (event === "tool_call.completed" || event === "tool_call.completed_after_approval") {
      return { id: `tool:${tool || "unknown"}`, type: "tool_completed", text: `${text.chat.toolCompleted}${label}` };
    }
    if (event === "tool_call.failed" || event === "tool_call.failed_after_approval" || event === "tool_call.blocked") {
      return { id: `tool:${tool || "unknown"}`, type: "tool_failed", text: `${text.chat.toolFailed}${label}` };
    }
    if (event === "tool_call.approval_pending") {
      return { id: `approval:${tool || "unknown"}`, type: "approval_pending", text: `${text.chat.approvalPending}${label}` };
    }
  }
  if (event.startsWith("approval.")) {
    const tool = stringField(payload, "tool");
    const label = tool ? `：${tool}` : "";
    if (event === "approval.pending") {
      return { id: `approval:${tool || "unknown"}`, type: "approval_pending", text: `${text.chat.approvalPending}${label}` };
    }
    if (event === "approval.approved") {
      return { id: `approval:${tool || "unknown"}`, type: "approval_approved", text: `${text.chat.approvalApproved}${label}` };
    }
    if (event === "approval.rejected") {
      return { id: `approval:${tool || "unknown"}`, type: "approval_rejected", text: `${text.chat.approvalRejected}${label}` };
    }
  }
  return null;
}

export function streamPayload(data: unknown): Record<string, unknown> {
  if (!data || typeof data !== "object") return {};
  if ("payload" in data && data.payload && typeof data.payload === "object") {
    return data.payload as Record<string, unknown>;
  }
  return data as Record<string, unknown>;
}

export function stringField(value: Record<string, unknown>, key: string) {
  const field = value[key];
  return typeof field === "string" ? field : "";
}

export function upsertStreamStatus(statuses: StreamStatus[], next: StreamStatus) {
  const filtered = statuses.filter((status) => status.id !== next.id && !(next.type !== "waiting" && status.id === "waiting"));
  return [...filtered, next].slice(-5);
}

export function MessageContent({ content, sessionId, text, allowDetails = false, inProgress = false }: {
  content: string; sessionId: string; text: Copy; allowDetails?: boolean; inProgress?: boolean;
}) {
  // Assistant answers may cite sources inline and contain LaTeX-style
  // arithmetic; earlier search answers may still end with a details block.
  if (allowDetails) content = readableMath(content);
  const disclosure = allowDetails ? parseMessageDisclosure(content, inProgress) : null;
  if (disclosure) return (
    <>
      <RenderedMessageText content={disclosure.answer} allowLinks />
      {disclosure.details && (
        <details className="messageDetails">
          <summary>{text.chat.viewDetails}</summary>
          <RenderedMessageText content={disclosure.details} allowLinks />
        </details>
      )}
    </>
  );
  const documentResult = parseDocumentResultContent(content);
  if (documentResult) return <WorkspaceDocumentResult path={documentResult.path} sessionId={sessionId} label={documentResult.label || text.chat.modifiedFile} text={text} />;
  const mediaImage = parseSingleMediaImageContent(content);
  if (mediaImage) return <WorkspaceMediaImage path={mediaImage.path} sessionId={sessionId} alt={mediaImage.alt} />;
  const screenshot = parseScreenshotContent(content);
  if (!screenshot) return <RenderedMessageText content={content} allowLinks={allowDetails} />;
  return (
    <div className="messageContent">
      {screenshot.text ? <RenderedMessageText content={screenshot.text} allowLinks={allowDetails} /> : null}
      <WorkspaceScreenshot path={screenshot.path} />
      <p>截图已保存到：{screenshot.path}</p>
    </div>
  );
}

export function WorkspaceDocumentResult({ path, sessionId, label, text }: { path: string; sessionId: string; label: string; text: Copy }) {
  const fileName = path.split("/").pop() || path;
  return (
    <div className="messageContent">
      <button
        className="messageDocumentResult"
        type="button"
        onClick={() => void openDocumentFile(path, sessionId).catch(() => undefined)}
        title={text.chat.openFile}
      >
        <FileSearch size={18} />
        <span>
          <strong>{label}</strong>
          <small>{fileName}</small>
        </span>
        <Download size={15} />
      </button>
    </div>
  );
}

export function WorkspaceMediaImage({ path, sessionId, alt }: { path: string; sessionId: string; alt: string }) {
  return (
    <div className="messageContent mediaOnly">
      <button
        className="messageMediaImageButton"
        type="button"
        onClick={() => void openDocumentFile(path, sessionId).catch(() => undefined)}
        title={alt || path}
      >
        <WorkspaceFileImage className="messageMediaImage" path={path} sessionId={sessionId} alt={alt || "media image"} />
      </button>
    </div>
  );
}

export function WorkspaceFileImage({ path, sessionId, alt, className = "" }: { path: string; sessionId: string; alt: string; className?: string }) {
  const [src, setSrc] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    let cancelled = false;
    let objectURL = "";
    fetchDocumentFile(path, sessionId, controller.signal)
      .then((blob) => {
        if (cancelled) return;
        objectURL = URL.createObjectURL(blob);
        setSrc(objectURL);
      })
      .catch(() => {
        if (!controller.signal.aborted) setSrc("");
      });
    return () => {
      cancelled = true;
      controller.abort();
      if (objectURL) URL.revokeObjectURL(objectURL);
    };
  }, [path, sessionId]);

  if (!src) return <span className={`workspaceImagePlaceholder ${className}`} aria-hidden="true" />;
  return <img className={className || undefined} src={src} alt={alt} />;
}

export function parseSingleMediaImageContent(content: string): { alt: string; path: string } | null {
  const trimmed = content.trim();
  const match = trimmed.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
  if (!match) return null;
  const rawPath = normalizeWorkspaceMediaPath(match[2].trim());
  if (!rawPath) return null;
  return { alt: match[1].trim(), path: rawPath };
}

export function normalizeWorkspaceMediaPath(path: string) {
  const clean = path.replace(/^workspace:\/\//, "").replace(/^\/+/, "");
  if (!clean.startsWith("media/")) return "";
  if (!/\.(png|jpe?g|gif|webp)$/i.test(clean)) return "";
  return clean;
}

export function parseDocumentResultContent(content: string): { label: string; path: string } | null {
  const trimmed = content.trim();
  const match = trimmed.match(/^(修改好的文件|输出文件|Modified file|Output file)[：:]\s*(?:workspace:\/\/)?((?:outputs|uploads)\/[^\s]+\.(?:docx|xlsx|pptx|pdf|txt|md|csv|tsv))$/i);
  if (!match) return null;
  const path = normalizeWorkspaceDocumentPath(match[2]);
  if (!path) return null;
  return { label: match[1], path };
}

export function normalizeWorkspaceDocumentPath(path: string) {
  const clean = path.replace(/^workspace:\/\//, "").replace(/^\/+/, "");
  if (!/^(outputs|uploads)\//.test(clean)) return "";
  if (!/\.(docx|xlsx|pptx|pdf|txt|md|csv|tsv)$/i.test(clean)) return "";
  if (clean.includes("..")) return "";
  return clean;
}

type TextSelectionSnapshot = {
  anchor: number; focus: number; prefix: string;
  anchorNode: Node; anchorOffset: number; focusNode: Node; focusOffset: number;
};

export class RenderedMessageText extends Component<{ content: string; allowLinks?: boolean }, Record<string, never>, TextSelectionSnapshot | null> {
  private contentRef = createRef<HTMLDivElement>();

  getSnapshotBeforeUpdate(previous: Readonly<{ content: string }>): TextSelectionSnapshot | null {
    const root = this.contentRef.current;
    const selection = root?.ownerDocument.getSelection();
    if (previous.content === this.props.content || !root || !selection || selection.isCollapsed ||
      !selection.anchorNode || !selection.focusNode || !root.contains(selection.anchorNode) || !root.contains(selection.focusNode)) return null;
    // React's text-node update collapses a native Range even when it only
    // appends text. Snapshot before DOM mutation, then restore the same offsets
    // only if the rendered prefix containing the selection remains unchanged.
    const offset = (node: Node, at: number) => {
      const range = root.ownerDocument.createRange(); range.selectNodeContents(root); range.setEnd(node, at);
      return range.toString().length;
    };
    const anchor = offset(selection.anchorNode, selection.anchorOffset);
    const focus = offset(selection.focusNode, selection.focusOffset);
    return { anchor, focus, prefix: (root.textContent ?? "").slice(0, Math.max(anchor, focus)),
      anchorNode: selection.anchorNode, anchorOffset: selection.anchorOffset, focusNode: selection.focusNode, focusOffset: selection.focusOffset };
  }

  componentDidUpdate(_previous: Readonly<{ content: string }>, _state: Readonly<Record<string, never>>, snapshot: TextSelectionSnapshot | null) {
    const root = this.contentRef.current;
    if (!root || !snapshot || !(root.textContent ?? "").startsWith(snapshot.prefix)) return;
    const point = (offset: number, original: Node, at: number): [Node, number] | undefined => {
      // Prefer the original boundary when it still identifies the same text.
      // A line's start and the previous line's end have the same text offset,
      // but selecting between them would include a BR/paragraph boundary.
      if (root.contains(original) && at <= (original.nodeType === Node.TEXT_NODE ? original.textContent?.length ?? 0 : original.childNodes.length)) {
        const range = root.ownerDocument.createRange(); range.selectNodeContents(root); range.setEnd(original, at);
        if (range.toString().length === offset) return [original, at];
      }
      const walker = root.ownerDocument.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      let node;
      while ((node = walker.nextNode())) {
        const length = node.textContent?.length ?? 0;
        if (offset < length || (offset === length && at !== 0)) return [node, offset];
        offset -= length;
      }
    };
    const anchor = point(snapshot.anchor, snapshot.anchorNode, snapshot.anchorOffset);
    const focus = point(snapshot.focus, snapshot.focusNode, snapshot.focusOffset);
    if (anchor && focus) root.ownerDocument.getSelection()?.setBaseAndExtent(...anchor, ...focus);
  }

  render() {
    const blocks = parseMessageBlocks(this.props.content);
    return (
    <div className="messageContent" ref={this.contentRef}>
      {blocks.map((block, index) => {
        if (block.type === "heading") {
          return (
            <p key={index} className={`messageHeading level${block.level}`}>
              {renderInlineMessageText(block.text, index, this.props.allowLinks)}
            </p>
          );
        }
        if (block.type === "list") {
          return (
            <ul key={index} className="messageList">
              {block.items.map((item, itemIndex) => (
                <li key={itemIndex}>{renderInlineMessageText(item, itemIndex, this.props.allowLinks)}</li>
              ))}
            </ul>
          );
        }
        return <p key={index}>{renderInlineMessageText(block.text, index, this.props.allowLinks)}</p>;
      })}
    </div>
    );
  }
}

export function WorkspaceScreenshot({ path }: { path: string }) {
  const [src, setSrc] = useState("");

  useEffect(() => {
    let cancelled = false;
    let objectURL = "";
    fetchAuthedBlob(workspaceScreenshotURL(path))
      .then((blob) => {
        if (cancelled) return;
        objectURL = URL.createObjectURL(blob);
        setSrc(objectURL);
      })
      .catch(() => {
        if (!cancelled) setSrc("");
      });
    return () => {
      cancelled = true;
      if (objectURL) URL.revokeObjectURL(objectURL);
    };
  }, [path]);

  if (!src) return null;
  return <img className="messageScreenshot" src={src} alt="browser screenshot" />;
}

export function parseScreenshotContent(content: string): { text: string; path: string } | null {
  const markdown = content.match(/!\[[^\]]*\]\(([^)]+?\.(?:png|jpe?g))\)/i);
  const saved = content.match(/截图已保存到：\s*([^\n]+?\.(?:png|jpe?g))/i);
  const path = (saved?.[1] ?? markdown?.[1] ?? "").trim();
  if (!path || !path.includes("/.sparkclaw/screenshots/")) return null;
  const text = content
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/截图已保存到：\s*[^\n]+/g, "")
    .trim();
  return { text, path };
}

export type MessageBlock =
  | { type: "paragraph"; text: string }
  | { type: "heading"; level: 1 | 2 | 3; text: string }
  | { type: "list"; items: string[] };

export function parseMessageBlocks(content: string): MessageBlock[] {
  const blocks: MessageBlock[] = [];
  const lines = content.replace(/\r\n/g, "\n").split("\n");
  let paragraph: string[] = [];
  let listItems: string[] = [];

  const flushParagraph = () => {
    if (paragraph.length === 0) return;
    blocks.push({ type: "paragraph", text: paragraph.join("\n").trim() });
    paragraph = [];
  };
  const flushList = () => {
    if (listItems.length === 0) return;
    blocks.push({ type: "list", items: listItems });
    listItems = [];
  };

  for (const rawLine of lines) {
    const line = rawLine.trimEnd();
    if (!line.trim()) {
      flushParagraph();
      flushList();
      continue;
    }
    const heading = line.match(/^(#{1,3})\s+(.+)$/);
    if (heading) {
      flushParagraph();
      flushList();
      blocks.push({ type: "heading", level: heading[1].length as 1 | 2 | 3, text: heading[2].trim() });
      continue;
    }
    const bullet = line.match(/^\s*(?:[-*+]|\d+[.)])\s+(.+)$/);
    if (bullet) {
      flushParagraph();
      listItems.push(bullet[1].trim());
      continue;
    }
    flushList();
    paragraph.push(line);
  }
  flushParagraph();
  flushList();
  return blocks.length > 0 ? blocks : [{ type: "paragraph", text: content }];
}

export function renderInlineMessageText(text: string, keyPrefix: number, allowLinks = false) {
  const nodes: ReactNode[] = [];
  const pattern = allowLinks
    ? /(\[[^\]\n]+\]\(https?:\/\/[^\s)]+\)|\*\*[^*]+\*\*|`[^`]+`)/g
    : /(\*\*[^*]+\*\*|`[^`]+`)/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let part = 0;
  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(renderPlainMessageText(text.slice(lastIndex, match.index), `${keyPrefix}-${part++}`));
    }
    const token = match[0];
    const link = allowLinks ? token.match(/^\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)$/) : null;
    if (link) {
      let href = "";
      try {
        const parsed = new URL(link[2]);
        if (!parsed.username && !parsed.password && ["http:", "https:"].includes(parsed.protocol)) href = parsed.href;
      } catch { /* Invalid links remain ordinary escaped text. */ }
      nodes.push(href
        ? <a key={`${keyPrefix}-${part++}`} className="messageSourceLink" href={href} target="_blank" rel="noopener noreferrer">{link[1]}</a>
        : renderPlainMessageText(token, `${keyPrefix}-${part++}`));
    } else if (token.startsWith("**")) {
      nodes.push(
        <strong key={`${keyPrefix}-${part++}`} className="messageStrong">
          {renderPlainMessageText(token.slice(2, -2), `${keyPrefix}-${part++}`)}
        </strong>
      );
    } else {
      nodes.push(
        <code key={`${keyPrefix}-${part++}`} className="messageCode">
          {token.slice(1, -1)}
        </code>
      );
    }
    lastIndex = match.index + token.length;
  }
  if (lastIndex < text.length) {
    nodes.push(renderPlainMessageText(text.slice(lastIndex), `${keyPrefix}-${part++}`));
  }
  return nodes.length > 0 ? nodes : text;
}

export function renderPlainMessageText(text: string, keyPrefix: string) {
  const parts = text.split("\n");
  if (parts.length === 1) return <Fragment key={keyPrefix}>{text}</Fragment>;
  return parts.map((part, index) => (
    <Fragment key={`${keyPrefix}-${index}`}>
      {index > 0 ? <br /> : null}
      {part}
    </Fragment>
  ));
}
