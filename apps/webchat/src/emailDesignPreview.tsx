import { useState } from "react";
import { createRoot } from "react-dom/client";
import { api } from "./api/client";
import type { EmailConversation, EmailDraft, EmailMessage } from "./api/email";
import { EmailPopup } from "./components/emailPopup";
import { dictionaries } from "./i18n";
import "./styles/app.css";

const conversation: EmailConversation = {
  id: "launch",
  version: 4,
  title: "产品发布内容最终确认",
  participants: ["陈晓雯", "我"],
  unseen_count: 1,
  last_activity_at: "2026-09-17T07:38:00Z"
};

const messages: EmailMessage[] = [
  {
    id: "launch-1", version: 1, mailbox_id: "gmail-main", receiving_address: "me@example.com", direction: "inbound",
    from: "陈晓雯 <xiaowen@example.com>", to: ["me@example.com"], cc: [], subject: "Re: 产品发布内容最终确认",
    arrived_at: "2026-09-16T08:15:00Z", sent_at: "2026-09-16T08:15:00Z", viewed: true, original_available: true, attachments: [],
    body_text: "你好，\n\n发布文章已经完成最终校对，我们计划下周二上午正式上线。请确认这个时间是否可行；上线前我会再发一次最终链接给你。\n\n谢谢！"
  },
  {
    id: "launch-2", version: 2, mailbox_id: "gmail-main", receiving_address: "me@example.com", direction: "outbound",
    from: "我 <me@example.com>", to: ["xiaowen@example.com"], cc: [], subject: "Re: 产品发布内容最终确认",
    arrived_at: "2026-09-16T09:02:00Z", sent_at: "2026-09-16T09:02:00Z", viewed: true, original_available: false, attachments: [],
    body_text: "晓雯你好，\n\n下周二上午没问题。麻烦上线前把官网和公众号的最终链接都发我一份，我会再做一次快速确认。"
  },
  {
    id: "launch-3", version: 3, mailbox_id: "gmail-main", receiving_address: "me@example.com", direction: "inbound",
    from: "陈晓雯 <xiaowen@example.com>", to: ["me@example.com"], cc: [], subject: "Re: 产品发布内容最终确认",
    arrived_at: "2026-09-17T07:38:00Z", sent_at: "2026-09-17T07:38:00Z", viewed: false, original_available: true, attachments: [],
    body_text: "好的，我会在周一下午把两个最终链接一起发给你。若发布时间有调整，也会第一时间同步。"
  }
];

let previewReplyDraft: EmailDraft = {
  id: "preview-reply", version: 1, mailbox_id: "gmail-main", mode: "reply", reply_mail_id: "launch-3",
  to: ["xiaowen@example.com"], cc: [], subject: "Re: 产品发布内容最终确认",
  body: "晓雯你好，\n\n收到，谢谢。周一下午发来后我会尽快完成最终确认；如果发布时间有调整，也请及时同步。",
  state: "draft"
};

Object.assign(api, {
  emailProviders: async () => ({ providers: [{ provider: "gmail", display_name: "Gmail", enabled: true, default: true, account: "default", state: "ready", version: 1 }] }),
  emailSyncStatus: async () => ({ version: 8, backlog: 0, pending_count: 0, mailboxes: [{ id: "gmail-main", version: 8, provider: "gmail", address: "me@example.com", active_binding: true, intake_enabled: true, state: "active" }] }),
  emailConversations: async () => ({ version: 4, conversations: [conversation, { ...conversation, id: "budget", title: "Q4 预算调整", unseen_count: 0, participants: ["财务团队", "我"] }, { ...conversation, id: "interview", title: "候选人面试时间", unseen_count: 0, participants: ["招聘团队", "我"] }] }),
  emailConversation: async () => ({ version: 4, conversation }),
  emailMessages: async () => ({ version: 4, messages }),
  emailMessage: async (id: string) => messages.find((mail) => mail.id === id),
  emailRenderPreview: async (id: string) => ({ version: 1, id, state: "ready", sanitizer_version: "preview", representation_id: id, embedded_resource_count: 0, embedded_resource_bytes: 0,
    content: [{ kind: "preformatted", children: [{ kind: "text", text: messages.find((mail) => mail.id === id)?.body_text ?? "" }] }] }),
  emailComposeCapabilities: async () => ({ compose: true, reply: true, reply_all: true, cc: true, max_to: 100 }),
  saveEmailDraft: async (draft: object) => {
    previewReplyDraft = { ...previewReplyDraft, ...draft, to: previewReplyDraft.to, subject: previewReplyDraft.subject, id: "preview-reply", version: previewReplyDraft.version + 1, state: "draft" };
    return { ...previewReplyDraft };
  },
  sendEmailDraft: async () => {
    previewReplyDraft = { ...previewReplyDraft, version: previewReplyDraft.version + 1, state: "sent" };
    return { ...previewReplyDraft };
  },
  markEmailViewed: async (ids: string[]) => ({ version: 4, mail_ids: ids })
});

function Preview() {
  const [selection, setSelection] = useState("launch");
  return <EmailPopup text={dictionaries.zh} language="zh" selection={selection} onSelect={setSelection} onClose={() => {}} />;
}

createRoot(document.getElementById("root")!).render(<Preview />);
