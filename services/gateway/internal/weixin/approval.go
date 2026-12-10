package weixin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/channel"
)

func (d *Dispatcher) handleApprovalReply(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, externalID, retryID, text string, receivedAt time.Time) (bool, error) {
	pending, ok, err := d.pendingApprovalForChatSession(ctx, chatSession)
	if err != nil {
		return true, fmt.Errorf("load pending approval: %w", err)
	}
	if !ok {
		return false, nil
	}
	// One inbound record per external message: reusing retryID keeps the
	// delivery bookkeeping on a single record, so a failed answer send is
	// retried as a plain resend instead of re-entering this flow (where the
	// approval would no longer be pending and the reply would leak to the
	// agent as an ordinary message).
	record, err := d.core.SaveInbound(ctx, chatSession, inbound.Binding.ID, channel.Record{
		ID:           retryID,
		ExternalID:   externalID,
		Content:      text,
		ContextToken: inbound.ContextToken,
		RunID:        pending.RunID,
		Status:       "received",
		CreatedAt:    receivedAt,
	})
	if err != nil {
		return true, fmt.Errorf("persist weixin approval reply: %w", err)
	}
	decision, ok := channel.ParseApprovalReply(text, weixinVocabulary)
	if !ok {
		_, err := d.finishControlReply(ctx, inbound, chatSession, record, weixinApprovalPrompt(pending), pending.RunID, "needs_clear_approval_reply")
		return true, err
	}
	notes := channel.ApprovalNotes{Approved: "confirmed from vx", Rejected: "rejected from vx", RejectReason: "user rejected approval from vx"}
	return true, d.core.ResolveApproval(ctx, chatSession, pending, decision, notes, weixinApprovalReplies{
		dispatcher: d, inbound: inbound, chatSession: chatSession, record: record, pending: pending,
	})
}

// weixinVocabulary lists the text replies WeChat reads as approval decisions.
var weixinVocabulary = channel.Vocabulary{
	Trim:    " \t\r\n。.!！,，",
	Approve: []string{"是", "确认", "同意", "可以", "执行", "继续", "好", "好的", "yes", "y", "ok", "approve", "approved", "confirm"},
	Reject:  []string{"否", "不", "不要", "取消", "拒绝", "不同意", "停止", "no", "n", "reject", "rejected", "cancel"},
}

// weixinApprovalReplies answers an approval decision on the inbound record
// of the reply, so a failed send is retried on the provider's redelivery.
type weixinApprovalReplies struct {
	dispatcher  *Dispatcher
	inbound     InboundMessage
	chatSession app.ExternalChatSession
	record      app.ExternalChatMessage
	pending     app.Approval
}

func (r weixinApprovalReplies) reply(ctx context.Context, text, runID, status string) error {
	_, err := r.dispatcher.finishControlReply(ctx, r.inbound, r.chatSession, r.record, text, runID, status)
	return err
}

func (r weixinApprovalReplies) Notice(ctx context.Context, notice channel.Notice, runID string) error {
	switch notice.Kind {
	case channel.NoticeGone, channel.NoticeNotWaiting:
		return r.reply(ctx, "这项确认已经处理过了。", runID, "processed")
	case channel.NoticeInputRequired, channel.NoticeHostOnly:
		return r.reply(ctx, "这项确认需要在 SparkClaw 应用里完成。", runID, "processed")
	case channel.NoticeFailed:
		return r.reply(ctx, "确认失败："+notice.Cause.Error(), runID, "failed")
	case channel.NoticeRejected:
		return r.reply(ctx, "已取消，本次需要确认的操作没有执行。", runID, "processed")
	}
	if notice.Outcome.Call != nil {
		if answer := weixinApprovedToolAnswer(*notice.Outcome.Call); answer != "" {
			return r.reply(ctx, answer, runID, "processed")
		}
	}
	return r.reply(ctx, "已确认并执行。", runID, "processed")
}

func (r weixinApprovalReplies) Prompt(ctx context.Context, next app.Approval, runID string) error {
	return r.reply(ctx, weixinApprovalPrompt(next), runID, "processed")
}

func (r weixinApprovalReplies) Deliver(ctx context.Context, result agent.Result) error {
	ingress := weixinIngress(r.inbound, r.chatSession, "approval:"+r.pending.ID)
	_, err := r.dispatcher.finishWorkflowReply(ctx, r.record, result, ingress)
	return err
}

func (d *Dispatcher) pendingApprovalForChatSession(ctx context.Context, chatSession app.ExternalChatSession) (app.Approval, bool, error) {
	if strings.TrimSpace(chatSession.LinkedSessionID) == "" {
		return app.Approval{}, false, nil
	}
	return d.core.PendingApproval(ctx, chatSession.LinkedSessionID)
}

func weixinApprovalPrompt(approval app.Approval) string {
	lines := []string{"需要你确认后才能执行：", "操作：" + approvalActionText(approval)}
	if path := cleanWeixinString(approval.Arguments["path"]); path != "" {
		lines = append(lines, "文件："+path)
	}
	if outputPath := cleanWeixinString(approval.Arguments["output_path"]); outputPath != "" {
		lines = append(lines, "将生成："+outputPath)
	}
	if paragraphIndex := intLikeWeixinValue(approval.Arguments["paragraph_index"]); paragraphIndex > 0 {
		lines = append(lines, fmt.Sprintf("目标段落：第 %d 段", paragraphIndex))
	}
	if oldText := cleanWeixinString(approval.Arguments["old_text"]); oldText != "" {
		lines = append(lines, "原文："+trimWeixinText(oldText, 160))
	}
	if text := cleanWeixinString(approval.Arguments["text"]); text != "" {
		lines = append(lines, "修改为："+trimWeixinText(text, 220))
	}
	if command := cleanWeixinString(approval.Arguments["command"]); command != "" {
		lines = append(lines, "命令："+command)
	}
	lines = append(lines, "", "请回复“是”确认执行，或回复“否”取消执行。")
	return strings.Join(lines, "\n")
}

func approvalActionText(approval app.Approval) string {
	if summary := strings.TrimSpace(approval.Summary); summary != "" && !strings.HasPrefix(summary, "Approve ") {
		return summary
	}
	switch approval.Tool {
	case "docx.replace_paragraph":
		return "修改 Word 文档中的一段正文"
	case "docx.insert_paragraph":
		return "在 Word 文档中插入一段正文"
	case "docx.delete_paragraph":
		return "删除 Word 文档中的一段正文"
	case "docx.set_text_style":
		return "调整 Word 文档段落样式"
	case "office.replace_text":
		return "替换 Office 文档中的指定文本"
	case "shell.exec_sandboxed":
		return "执行一条沙箱命令"
	case "file.delete":
		return "删除文件到回收区"
	case "memory.write_sensitive":
		return "写入敏感记忆"
	default:
		return "执行一个需要确认的操作"
	}
}

func weixinApprovedToolAnswer(call app.ToolCall) string {
	if !isDocumentMutationToolName(call.Tool) {
		return ""
	}
	result, ok := call.Result.(map[string]any)
	if !ok {
		return ""
	}
	outputPath := cleanWeixinString(result["output_path"])
	if outputPath == "" {
		return ""
	}
	return "修改好的文件：" + outputPath
}

func isDocumentMutationToolName(tool string) bool {
	return strings.HasPrefix(tool, "docx.") ||
		strings.HasPrefix(tool, "pptx.") ||
		strings.HasPrefix(tool, "xlsx.") ||
		tool == "office.replace_text" ||
		tool == "pdf.transform"
}

func cleanWeixinString(value any) string {
	text := strings.TrimSpace(fmt.Sprint(value))
	if text == "" || text == "<nil>" {
		return ""
	}
	return text
}

func intLikeWeixinValue(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		var out int
		_, _ = fmt.Sscanf(fmt.Sprint(value), "%d", &out)
		return out
	}
}

func trimWeixinText(value string, limit int) string {
	value = strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	runes := []rune(value)
	if limit <= 0 || len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "..."
}
