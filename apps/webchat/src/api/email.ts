import type { EmailProviderStatus } from "./types";

// A thread of mails, newest first in the list.
export type EmailConversation = {
  id: string;
  version: number;
  title: string;
  participants: string[];
  member_count?: number;
  unseen_count: number;
  last_activity_at?: string;
  processing_state?: string;
};

export type EmailMessage = {
  history_state?: "complete" | "pending" | "partial" | "paused" | "failed";
  history_reason?: string;
  confirmation_source?: string;
  local_send_id?: string;
  reply_mail_id?: string;
  source_state?: string;
  verification?: EmailVerification;
  conversation_id?: string;
  id: string;
  version: number;
  mailbox_id: string;
  receiving_address: string;
  direction: string;
  from: string;
  to: string[];
  cc: string[];
  subject: string;
  sent_at?: string;
  arrived_at: string;
  // The body, the attachments and the verification mark of a mail come with
  // the single message; lists may leave them out.
  body_text?: string;
  body_truncated?: boolean;
  body_available?: boolean;
  body_revision?: string;
  viewed: boolean;
  original_path?: string;
  original_available?: boolean;
  original_purged?: boolean;
  attachments: { id: string; name: string; path?: string; size?: number; available?: boolean; sha256?: string }[];
  processing_state?: string;
};

// The server extracts sender content into this closed semantic tree. WebChat
// maps only known node kinds to React elements. Sender HTML/CSS never enter the
// application document; validated HTTP(S) URLs exist only on user-clicked links.
export type EmailRenderNode = {
  kind: "text" | "section" | "paragraph" | "heading" | "strong" | "emphasis" | "underline" | "strike" | "small" | "mark" | "code" | "preformatted" | "quote" | "list" | "item" | "description_list" | "term" | "description" | "table" | "table_head" | "table_body" | "table_foot" | "row" | "header_cell" | "cell" | "image" | "link" | "line_break" | "divider";
  text?: string;
  source?: string;
  url?: string;
  alt?: string;
  level?: number;
  ordered?: boolean;
  col_span?: number;
  row_span?: number;
  children?: EmailRenderNode[];
};

export type EmailRenderPreview = {
  version: number;
  id: string;
  state: "ready" | "unavailable" | "failed";
  sanitizer_version: string;
  representation_id: string;
  content: EmailRenderNode[];
  embedded_resource_count: number;
  embedded_resource_bytes: number;
  failure_code?: string;
};

export type EmailCapacity = { state: "ok" | "warning" | "critical" | "unknown"; total_bytes: number; free_bytes: number; used_percent: number };
export type EmailCleanupScope = "mail" | "date" | "mailbox" | "all";
export type EmailCleanupResult = { scope: string; purged: number; freed_bytes: number; partial: boolean };

export type EmailMailbox = {
  id: string;
  version: number;
  provider: EmailProviderStatus["provider"];
  account_id?: string;
  address: string;
  delivery_address?: string;
  account_aliases?: string[];
  intake_enabled: boolean;
  active_binding: boolean;
  state: string;
  scope_version?: string;
  provider_mode?: "change_cursor" | "time_range" | "anchored_head" | "unqualified";
  last_sync_at?: string;
  coverage_start?: string;
  coverage_end?: string;
  poll_through?: string;
  inflight_until?: string;
  pending_failure_count?: number;
  suppressed_mail_count?: number;
  coverage_gap_count?: number;
  unacknowledged_warning_count?: number;
  refresh_available?: boolean;
  refresh_pending?: boolean;
  refresh_request_id?: string;
  gap?: string;
  backlog?: number;
  error?: string;
};

export type EmailSyncWarning = {
  id: string;
  mailbox_id: string;
  warning_ref: string;
  stage: string;
  scope: string;
  error_code: string;
  state: "suppressed" | "coverage_gap";
  observed_at?: string;
  attempt_count: number;
  first_failed_at: string;
  last_attempt_at: string;
  acknowledged_at?: string;
};

export type EmailSyncWarningPage = { items: EmailSyncWarning[]; next_cursor?: string };

export type EmailSyncStatus = {
  provider_versions?: Partial<Record<EmailMailbox["provider"], number>>;
  version: number;
  mailboxes: EmailMailbox[];
  backlog: number;
  pending_count: number;
  captured_count?: number;
  capacity?: EmailCapacity;
};

export type EmailSyncSchedule = {
  scheduled: boolean;
  refresh_requests?: { mailbox_id: string; refresh_request_id: string }[];
};

export type EmailFilters = { mailbox_id?: string; q?: string; cursor?: string; limit?: number };
export type EmailConversationPage = { version: number; conversations: EmailConversation[]; next_cursor?: string };
export type EmailConversationDeleteResult = { conversation_id: string; deleted_mails: number; freed_bytes: number };
export type EmailMessagePage = { version: number; messages: EmailMessage[]; server_now?: string; next_cursor?: string };

export function emailQuery(filters: EmailFilters) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (value !== undefined && value !== "") query.set(key, String(value));
  }
  return query.size ? `?${query}` : "";
}

export type EmailDraftAttachment = { local_file_id: string; name: string; size_bytes: number; sha256: string; object?: { object_id: string; version: number; size: number; sha256: string; purpose: string; name?: string; expires_at?: string } };
export type EmailDraft = {
  id: string; version: number; mailbox_id: string; mode: "compose" | "reply" | "reply_all";
  receipt?: {provider:string;status:string;recipient_digest:string;provider_message_id?:string;provider_thread_id?:string};
  reply_mail_id?: string; conversation_id?: string; to: string[]; cc: string[]; subject: string; body: string;
  attachments?: EmailDraftAttachment[];
  state: "draft" | "sending" | "sent" | "failed" | "unknown"; error_code?: string; send_key?: string; sent_mail_id?: string; timeline_mail_id?: string; confirmation_source?: string; reconciled_at?: string;
};
export type EmailDraftInput = Pick<EmailDraft, "mailbox_id" | "mode" | "reply_mail_id" | "to" | "cc" | "subject" | "body"> & { id?: string; expected_version: number; attachments?: { local_file_id: string }[] };
export type EmailComposeCapabilities = { compose: boolean; reply: boolean; reply_all: boolean; cc: boolean; max_to: number; reply_reason?: string; workspace_attachments?: boolean; max_attachments?: number; max_attachment_bytes?: number };

// Only marks the mail; the code itself is read in the body.
export type EmailVerification = { state: "validity_unknown" | "not_expired" | "expired" };
