package channel

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
)

// Vocabulary is the set of text replies a channel accepts as an approval
// decision. Trim lists the characters stripped from both ends after the
// reply is trimmed and lower-cased.
type Vocabulary struct {
	Trim    string
	Approve []string
	Reject  []string
}

// ParseApprovalReply reads text as an approval decision. ok is false when
// text is not a decision word.
func ParseApprovalReply(text string, vocabulary Vocabulary) (approved, ok bool) {
	value := strings.Trim(strings.ToLower(strings.TrimSpace(text)), vocabulary.Trim)
	switch {
	case slices.Contains(vocabulary.Approve, value):
		return true, true
	case slices.Contains(vocabulary.Reject, value):
		return false, true
	default:
		return false, false
	}
}

// PendingApproval returns the latest pending approval of the agent session.
// A chat without a linked session has none: approvals that belong to no
// session are never decided from a chat.
func (d Dispatcher) PendingApproval(ctx context.Context, sessionID string) (app.Approval, bool, error) {
	if strings.TrimSpace(sessionID) == "" {
		return app.Approval{}, false, nil
	}
	approvals, err := d.store.ListApprovals(ctx, app.ApprovalStatusPending)
	if err != nil {
		return app.Approval{}, false, err
	}
	for index := len(approvals) - 1; index >= 0; index-- {
		if approvals[index].SessionID == sessionID {
			return approvals[index], true, nil
		}
	}
	return app.Approval{}, false, nil
}

// ApprovalByID returns the approval with id.
func (d Dispatcher) ApprovalByID(ctx context.Context, id string) (app.Approval, bool, error) {
	found, ok, err := d.store.GetApproval(ctx, id)
	if err != nil {
		return app.Approval{}, false, err
	}
	if ok && found.ID == id {
		return found, true, nil
	}
	return app.Approval{}, false, nil
}

// ApprovalNotes are the audit notes a channel's decisions carry.
type ApprovalNotes struct {
	Approved     string
	Rejected     string
	RejectReason string
}

// NoticeKind classifies how an approval decision ended when there is no
// resumed run to deliver.
type NoticeKind int

const (
	// NoticeGone: the approval was not found or already resolved.
	NoticeGone NoticeKind = iota
	// NoticeNotWaiting: the MCP operation behind it no longer waits or is unavailable.
	NoticeNotWaiting
	// NoticeInputRequired: approving needs input values only the app can collect.
	NoticeInputRequired
	// NoticeHostOnly: the approval can only be decided on the host.
	NoticeHostOnly
	// NoticeFailed: the approved action failed; Notice.Cause holds why.
	NoticeFailed
	// NoticeRejected: the user rejected; nothing ran.
	NoticeRejected
	// NoticeExecuted: the approved action ran; Notice.Outcome holds the call.
	NoticeExecuted
)

// Notice is one approval decision end the channel answers.
type Notice struct {
	Kind    NoticeKind
	Cause   error
	Outcome approval.Outcome
}

// ApprovalReplies is how a channel answers an approval decision.
type ApprovalReplies interface {
	// Notice answers a decision that left no resumed run; runID is the run
	// the answer belongs to.
	Notice(ctx context.Context, notice Notice, runID string) error
	// Prompt asks for the next approval the resumed run waits on.
	Prompt(ctx context.Context, next app.Approval, runID string) error
	// Deliver hands the resumed run's result to the channel.
	Deliver(ctx context.Context, result agent.Result) error
}

// ResolveApproval applies the user's decision on pending, made in chat, and
// answers through replies. The decision only applies to approvals of the
// chat's own conversation; a chat without one decides nothing.
func (d Dispatcher) ResolveApproval(ctx context.Context, chat app.ExternalChatSession, pending app.Approval, approved bool, notes ApprovalNotes, replies ApprovalReplies) error {
	approvals, err := d.Approvals()
	if err != nil {
		return err
	}
	decision := approval.Decision{ApprovalID: pending.ID, Status: app.ApprovalStatusRejected, Note: notes.Rejected, RejectReason: notes.RejectReason}
	if approved {
		decision.Status, decision.Note = app.ApprovalStatusApproved, notes.Approved
	}
	outcome, err := approvals.Decide(ctx, decision, func(candidate app.Approval) bool {
		return strings.TrimSpace(chat.LinkedSessionID) != "" && candidate.SessionID == chat.LinkedSessionID
	})
	notice := func(kind NoticeKind, cause error) error {
		return replies.Notice(ctx, Notice{Kind: kind, Cause: cause, Outcome: outcome}, pending.RunID)
	}
	var executionErr *approval.ExecutionError
	switch {
	case errors.Is(err, approval.ErrNotFound), errors.Is(err, approval.ErrAlreadyResolved):
		return notice(NoticeGone, nil)
	case errors.Is(err, approval.ErrInputRequired):
		return notice(NoticeInputRequired, nil)
	case errors.Is(err, approval.ErrResolveOnHost):
		return notice(NoticeHostOnly, nil)
	case errors.Is(err, approval.ErrMCPNotWaiting), errors.Is(err, approval.ErrMCPUnavailable):
		return notice(NoticeNotWaiting, nil)
	case errors.As(err, &executionErr):
		return notice(NoticeFailed, executionErr.Cause)
	case err != nil:
		return err
	}
	if !approved {
		return replies.Notice(ctx, Notice{Kind: NoticeRejected, Outcome: outcome}, outcome.Approval.RunID)
	}
	if continuation := outcome.Continuation; continuation != nil && continuation.Resumed {
		result := continuation.Result
		if len(result.Approvals) > 0 {
			return replies.Prompt(ctx, result.Approvals[len(result.Approvals)-1], result.Run.ID)
		}
		return replies.Deliver(ctx, result)
	}
	return notice(NoticeExecuted, nil)
}
