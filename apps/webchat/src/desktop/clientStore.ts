import type { ApprovalInputForm, ApprovalInputValues } from "../components/approvalInputForm";
export type LocalConversation = { id: string; title: string; created_at: string; updated_at: string };
export type LocalMessage = { id: string; request_id?: string; role: "user" | "assistant"; content: string; created_at: string; attachments?: import('../api/types').MessageAttachment[] };
export type LocalApproval = { input_form?: ApprovalInputForm; input_values?: ApprovalInputValues; inputs_digest?: string; approval_id: string; digest: string; tool: string; summary: string; arguments: Record<string, unknown>;
  state: "pending" | "decision_pending" | "approved" | "rejected" | "resolved" | "expired" | "decision_unknown";
  decision?: "approve" | "reject" | null; expires_at?: string; actionable?: boolean; presentation_kind?: string };
export type LocalTask = { id: string; request_id: string; status: string; explicitly_submitted?: number; created_at: string; approvals?: LocalApproval[]; revision?: number; termination_reason?: string; approval_receipts?: Array<{ approval_id: string; digest: string; decision: string }>; progress_content?: string; progress_projection?: { request_id: string; input_digest: string; epoch: string; generation: string; revision: number; offset: number; content_digest: string; content: string; state: string } };
export type LocalDraft = { scope_key: string; content: string; local_file_ids: string[]; revision: number };
export type LocalFile = { id: string; name: string; size: number; sha256: string; created_at: string; content_type?: string };
export type LocalSchedule = { request_id: string; schedule_id: string; due_at: string; state: string;
  interval_ms: number; definition_state: "active" | "completed" | "canceled"; missed_count: number;
  missed_until?: string | null; claimed_at?: string | null; recovery_request_id?: string | null };
export type ScheduleViewFilter = { date_start: string; date_end: string; timezone: string };
export type SchedulePresentation = ScheduleViewFilter & { schema_version: 1; type: 'schedule.show'; action_id: string; request_id: string; local_conversation_id: string; expires_at: string };
export type SchedulePresentationReceipt = 'shown' | 'failed' | 'skipped';
export type LocalConversationContent = { messages: LocalMessage[]; tasks: LocalTask[]; files: LocalFile[]; schedules?: LocalSchedule[]; has_older?: boolean;
  client_actions?: Array<SchedulePresentation & { state: 'pending' | 'claimed' | SchedulePresentationReceipt }> };
export type ClientStoreAPI = {
  schemaVersion: 1;
  list: () => Promise<LocalConversation[]>;
  listFiles: () => Promise<LocalFile[]>;
  create: (title: string, autoTitle?: boolean) => Promise<LocalConversation>;
  remove: (id: string) => Promise<{ deleted: true; cleanup_pending?: boolean } | { deleted: false; reason: "pending_execution" }>;
  rename: (id: string, title: string) => Promise<LocalConversation>;
  // Backend-mirrored conversations keep their archive state on the backend
  // and page older messages on demand.
  archive?: (id: string, archived: boolean) => Promise<{ archived: boolean }>;
  archivedIDs?: () => Promise<string[] | null>;
  loadOlder?: (id: string) => Promise<{ has_older: boolean }>;
  read: (id: string) => Promise<LocalConversationContent>;
  draft: (id: string) => Promise<LocalDraft>;
  saveDraft: (id: string, content: string, localFileIDs: string[], revision: number, expectedScope: string, recordingRequestID?: string) => Promise<LocalDraft>;
  recordingApplied?: (id: string, requestID: string, expectedScope: string) => Promise<boolean>;
  moveWelcomeDraft: (id: string, revision: number, expectedScope: string) => Promise<{ source: LocalDraft; draft: LocalDraft }>;
  enqueueDraft: (id: string, draftID: string, revision: number, expectedScope: string) => Promise<{ task: LocalTask; draft: LocalDraft }>;
  enqueue: (id: string, content: string, localFileIDs?: string[]) => Promise<LocalTask>;
  submit: (requestID: string) => Promise<LocalTask>;
  reconcile: (requestID: string) => Promise<LocalTask>;
  cancel: (requestID: string) => Promise<LocalTask>;
  decideApproval: (requestID: string, approvalID: string, digest: string, decision: "approve" | "reject", inputs?: ApprovalInputValues) => Promise<{ resolved: true } | { resolved: false; not_sent: true }>;
  scheduleCreate: (id: string, content: string, dueAt: string, intervalMS?: number) => Promise<LocalSchedule>;
  listSchedules: (filter?: ScheduleViewFilter) => Promise<import('../api/types').Schedule[]>;
  beginSchedulePresentation?: (expectedScope: string) => Promise<{ view_id: string }>;
  claimSchedulePresentation?: (requestID: string, conversationID: string, expectedScope: string, viewID: string) => Promise<{ action: SchedulePresentation; schedules: import('../api/types').Schedule[] } | null>;
  finishSchedulePresentation?: (requestID: string, status: SchedulePresentationReceipt, expectedScope: string, viewID: string) => Promise<{ recorded: true }>;
  createScheduleRequest: (content: string, timezone: string) => Promise<LocalSchedule>;
  editSchedule: (requestID: string, expectedVersion: string, draft: import('../components/schedules').ScheduleEditDraft) => Promise<LocalSchedule>;
  scheduleCheck: (requestID: string) => Promise<LocalSchedule>;
  scheduleCancel: (requestID: string) => Promise<LocalSchedule>;
  scheduleRunNow: (requestID: string) => Promise<LocalSchedule>;
  saveFile: (id: string, name: string, bytes: Uint8Array) => Promise<LocalFile>;
  exportFile: (id: string) => Promise<{ saved: boolean }>;
  readFile: (id: string) => Promise<{ name: string; content_type: string; bytes: Uint8Array }>;
  onChange?: (listener: () => void) => () => void;
};

declare global {
  interface Window { sparkclawClientStore?: ClientStoreAPI }
}

export function clientStore() { return window.sparkclawClientStore; }
