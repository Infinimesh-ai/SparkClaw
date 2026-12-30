package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

func (s *Server) registerLinkHandlers(svc *link.Service) {
	svc.Handle(contract.OpPing, func(context.Context, *link.Request) (any, error) {
		return map[string]string{"time": time.Now().UTC().Format(time.RFC3339Nano)}, nil
	})
	svc.Handle(contract.OpDeviceDescribe, s.linkDeviceDescribe)
	svc.Handle(contract.OpSyncChanges, s.linkSyncChanges)
	svc.Handle(contract.OpSessionCreate, s.linkSessionCreate)
	svc.Handle(contract.OpSessionRename, s.linkSessionRename)
	svc.Handle(contract.OpSessionArchive, s.linkSessionArchive)
	svc.Handle(contract.OpSessionDelete, s.linkSessionDelete)
	svc.Handle(contract.OpSessionMessages, s.linkSessionMessages)
	svc.Handle(contract.OpMessageSend, s.linkMessageSend)
	svc.Handle(contract.OpRunSubscribe, s.linkRunSubscribe)
	svc.Handle(contract.OpRunUnsubscribe, s.linkRunUnsubscribe)
	svc.Handle(contract.OpRunStatus, s.linkRunStatus)
	svc.Handle(contract.OpRunCancel, s.linkRunCancel)
	svc.Handle(contract.OpApprovalList, s.linkApprovalList)
	svc.Handle(contract.OpApprovalResolve, s.linkApprovalResolve)
	svc.Handle(contract.OpSessionSearch, s.linkSessionSearch)
	svc.Handle(contract.OpDevicePushRegister, s.linkDevicePushRegister)
	svc.Handle(contract.OpDevicePushActivity, s.linkDevicePushActivity)
	svc.Handle(contract.OpObjectUploadBegin, s.linkUploadBegin)
	svc.Handle(contract.OpObjectUploadChunk, s.linkUploadChunk)
	svc.Handle(contract.OpObjectUploadCommit, s.linkUploadCommit)
	svc.Handle(contract.OpObjectDescribe, s.linkObjectDescribe)
	svc.Handle(contract.OpObjectRead, s.linkObjectRead)
	svc.Handle(contract.OpDomainCall, s.linkDomainCall)
	svc.Handle(contract.OpProjectionSnapshot, s.linkProjectionSnapshot)
	svc.Handle(contract.OpProjectionActivity, s.linkProjectionActivity)
	svc.Handle(contract.OpMCPDispatch, s.linkMCPDispatch)
}

func linkTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func linkHeader(sess app.Session, running bool) contract.SessionHeader {
	return contract.SessionHeader{ID: sess.ID, Title: sess.Title, Revision: sess.Revision, LastSeq: sess.LastSeq, Preview: sess.Preview, Archived: sess.Archived, CreatedAt: linkTime(sess.CreatedAt), UpdatedAt: linkTime(sess.UpdatedAt), Running: running}
}

func linkMessage(m app.Message) contract.Message {
	out := contract.Message{ID: m.ID, SessionID: m.SessionID, Seq: m.Seq, Role: m.Role, Content: m.Content, RunID: m.RunID, ClientMessageID: m.ClientMessageID, CreatedAt: linkTime(m.CreatedAt)}
	for _, a := range m.Attachments {
		out.Attachments = append(out.Attachments, contract.AttachmentRef{ObjectID: linkAttachmentObjectID(m.SessionID, a), Name: a.Name, Size: int64(a.Bytes), ContentType: a.ContentType, SHA256: a.SHA256})
	}
	return out
}

// projectMessage applies the device projection (design 4.3): the watch
// receives trimmed plain text and only attachment names.
func projectMessage(class string, m contract.Message) contract.Message {
	if class != contract.ClassWatch {
		return m
	}
	m.Extra = nil
	for i := range m.Attachments {
		m.Attachments[i] = contract.AttachmentRef{Name: m.Attachments[i].Name}
	}
	m.Content = trimForWatch(m.Content, 2000)
	return m
}

func trimForWatch(text string, limit int) string {
	text = strings.TrimSpace(text)
	replacer := strings.NewReplacer("**", "", "__", "", "```", "", "`", "", "### ", "", "## ", "", "# ", "")
	text = replacer.Replace(text)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	r := []rune(text)
	return string(r[:limit]) + "…"
}

func (s *Server) linkDeviceDescribe(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.DeviceDescribeParams](req)
	if err != nil {
		return nil, err
	}
	if p.ReverseSession != "" {
		if req.Principal.DeviceID == "" || req.Principal.DeviceID == store.AllDevices {
			return nil, link.Errorf(contract.CodeUnauthorized, "a device identity is required")
		}
		if err := s.link.setReverseSession(req.Principal.DeviceID, p.ReverseSession); err != nil {
			return nil, err
		}
	}
	return contract.DeviceDescribeResult{Principal: req.Principal.Principal, Features: s.link.service.Features(req.Principal.Class, req.Principal.Conditions, req.Principal.Profile), Domains: s.linkDomainNames(req.Principal.Class), Backend: "sparkclaw", DeploymentID: s.cfg.Gateway.DeploymentID}, nil
}

func (s *Server) linkSyncChanges(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SyncChangesParams](req)
	if err != nil {
		return nil, err
	}
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if req.Principal.DeviceID == "" || req.Principal.DeviceID == store.AllDevices {
		return nil, link.Errorf(contract.CodeUnauthorized, "a device identity is required")
	}
	changes, err := s.store.SessionChanges(ctx, req.Principal.OwnerID, req.Principal.DeviceID, p.Cursor, limit+1)
	if err != nil {
		return nil, linkStoreError(err)
	}
	out := contract.SyncChangesResult{Cursor: p.Cursor, Sessions: []contract.SessionHeader{}, Scope: contract.ConversationScopeDevice}
	if len(changes) > limit {
		changes = changes[:limit]
		out.More = true
	}
	goals := s.goalSessionIndex(ctx, req.Principal.OwnerID)
	for _, c := range changes {
		var h contract.SessionHeader
		if goalID := goals[c.Session.ID]; goalID != "" && req.Principal.Class == contract.ClassDesktop {
			// Desktops do not list goal conversations (goals design 5.6).
			out.Cursor = c.Session.Revision
			continue
		}
		if c.Deleted {
			h = contract.SessionHeader{ID: c.Session.ID, Revision: c.Session.Revision, Deleted: true, UpdatedAt: linkTime(c.DeletedAt)}
		} else {
			h = linkHeader(c.Session, s.link.runs.running(c.Session.ID))
			h.GoalID = goals[c.Session.ID]
			if req.Principal.Class == contract.ClassWatch {
				h.Preview = trimForWatch(h.Preview, 120)
			}
		}
		out.Sessions = append(out.Sessions, h)
		out.Cursor = c.Session.Revision
	}
	return out, nil
}

func linkStoreError(err error) error {
	switch store.StoreErrorCodeOf(err) {
	case store.StoreErrorNotFound:
		return link.Errorf(contract.CodeNotFound, "not found")
	case store.StoreErrorConflict:
		return link.Errorf(contract.CodeConflict, "conflict")
	case store.StoreErrorInvalid:
		return link.Errorf(contract.CodeInvalidRequest, "invalid")
	}
	return &contract.Error{Code: contract.CodeBackendUnavailable, Message: "storage unavailable", Retryable: true}
}

func (s *Server) linkSessionCreate(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SessionCreateParams](req)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.ClientRequestID) == "" {
		return nil, link.Errorf(contract.CodeInvalidRequest, "client_request_id is required")
	}
	key := req.Principal.DeviceID + "\x00session.create\x00" + p.ClientRequestID
	raw, err := s.link.receipts.Do(key, linkDigest(p), linkReceiptOptions{}, func() (any, error) {
		profile, found, err := s.store.GetOwnerProfileByID(ctx, req.Principal.OwnerID)
		if err != nil {
			return nil, linkStoreError(err)
		}
		workspace := ""
		if found {
			workspace = profile.WorkspaceRoot
		}
		title := strings.TrimSpace(p.Title)
		sess, err := s.store.CreateDeviceSession(ctx, title, req.Principal.OwnerID, workspace, req.Principal.DeviceID)
		if err != nil {
			return nil, linkStoreError(err)
		}
		header, _, err := s.store.SessionHeader(ctx, sess.ID)
		if err != nil {
			return nil, linkStoreError(err)
		}
		return linkHeader(header, false), nil
	})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func (s *Server) linkOwnedSession(ctx context.Context, req *link.Request, id string) (app.Session, error) {
	sess, ok, err := s.sessionForPrincipal(ctx, linkRequestPrincipal(req), id)
	if err != nil {
		return app.Session{}, linkStoreError(err)
	}
	if !ok || sess.Hidden {
		return app.Session{}, link.Errorf(contract.CodeNotFound, "conversation not found")
	}
	return sess, nil
}

func (s *Server) linkSessionRename(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SessionRenameParams](req)
	if err != nil {
		return nil, err
	}
	sess, err := s.linkOwnedSession(ctx, req, p.SessionID)
	if err != nil {
		return nil, err
	}
	if _, err := s.renameSession(ctx, sess, p.Title); err != nil {
		return nil, linkSessionLifecycleError(err)
	}
	header, _, err := s.store.SessionHeader(ctx, p.SessionID)
	if err != nil {
		return nil, linkStoreError(err)
	}
	return s.withGoalID(ctx, req.Principal.OwnerID, linkHeader(header, s.link.runs.running(p.SessionID))), nil
}

func (s *Server) linkSessionArchive(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SessionArchiveParams](req)
	if err != nil {
		return nil, err
	}
	if _, err := s.linkOwnedSession(ctx, req, p.SessionID); err != nil {
		return nil, err
	}
	if p.Archived {
		if s.link.runs.running(p.SessionID) {
			if goalID := s.goalSessionIndex(ctx, req.Principal.OwnerID)[p.SessionID]; goalID != "" {
				return nil, link.Errorf(contract.CodeBusy, "a message is running in this conversation")
			}
		}
		// A goal conversation's points are taken into the goal's notes
		// before it is archived (goals design 5.5).
		if handled, err := s.goalSessionLeaving(ctx, req.Principal.OwnerID, p.SessionID, false); handled {
			if err != nil {
				return nil, linkStoreError(err)
			}
			header, _, err := s.store.SessionHeader(ctx, p.SessionID)
			if err != nil {
				return nil, linkStoreError(err)
			}
			return map[string]any{"session": s.withGoalID(ctx, req.Principal.OwnerID, linkHeader(header, false)), "session_id": p.SessionID, "state": "noting"}, nil
		}
	}
	header, err := s.store.SetSessionArchived(ctx, p.SessionID, p.Archived)
	if err != nil {
		return nil, linkStoreError(err)
	}
	return s.withGoalID(ctx, req.Principal.OwnerID, linkHeader(header, s.link.runs.running(p.SessionID))), nil
}

func (s *Server) linkSessionDelete(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SessionRef](req)
	if err != nil {
		return nil, err
	}
	sess, ok, err := s.sessionForPrincipal(ctx, linkRequestPrincipal(req), p.SessionID)
	if err != nil {
		return nil, linkStoreError(err)
	}
	if !ok {
		// Deleting twice is a success: the tombstone already exists.
		return map[string]any{"session_id": p.SessionID, "deleted": true}, nil
	}
	deletion, err := s.deleteVisibleSession(ctx, req.Principal.OwnerID, sess)
	if err != nil {
		return nil, linkSessionLifecycleError(err)
	}
	if deletion.Noting {
		return map[string]any{"session_id": sess.ID, "state": "noting"}, nil
	}
	return map[string]any{"session_id": sess.ID, "deleted": true}, nil
}

func linkSessionLifecycleError(err error) error {
	switch {
	case errors.Is(err, errSessionBusy):
		return link.Errorf(contract.CodeBusy, "%s", err.Error())
	case errors.Is(err, errSessionManagedMCP):
		return link.Errorf(contract.CodeConflict, "%s", err.Error())
	case errors.Is(err, errSessionTitleEmpty):
		return link.Errorf(contract.CodeInvalidRequest, "%s", err.Error())
	}
	return linkStoreError(err)
}

func (s *Server) linkSessionMessages(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SessionMessagesParams](req)
	if err != nil {
		return nil, err
	}
	sess, err := s.linkOwnedSession(ctx, req, p.SessionID)
	if err != nil {
		return nil, err
	}
	limit := p.Limit
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if req.Principal.Class == contract.ClassWatch && limit > 20 {
		limit = 20
	}
	messages, more, err := s.store.ListMessagePage(ctx, sess.ID, p.BeforeSeq, p.AfterSeq, limit)
	if err != nil {
		return nil, linkStoreError(err)
	}
	header, _, err := s.store.SessionHeader(ctx, sess.ID)
	if err != nil {
		return nil, linkStoreError(err)
	}
	out := contract.SessionMessagesResult{Session: s.withGoalID(ctx, req.Principal.OwnerID, linkHeader(header, s.link.runs.running(sess.ID))), More: more, Messages: make([]contract.Message, 0, len(messages))}
	cards := s.goalCards(ctx, req.Principal.OwnerID, out.Session.GoalID, sess.ID)
	for _, m := range messages {
		lm := linkMessage(m)
		if card, ok := cards.CardFor(m.ID); ok && req.Principal.Class != contract.ClassWatch {
			lm.GoalCard = card
		}
		out.Messages = append(out.Messages, projectMessage(req.Principal.Class, lm))
	}
	return out, nil
}

func linkApproval(a app.Approval) contract.Approval {
	out := contract.Approval{ID: a.ID, SessionID: a.SessionID, RunID: a.RunID, Title: a.Summary, Summary: a.Reason, Risk: string(a.Risk), Status: string(a.Status), ToolName: a.Tool, CreatedAt: linkTime(a.CreatedAt)}
	if out.Title == "" {
		out.Title = a.Tool
	}
	if a.Presentation == nil {
		a.Presentation = browserHandoffApprovalPresentation(a)
	}
	if a.Presentation != nil && a.Presentation.Kind == app.ApprovalPresentationBrowserHandoff {
		out.Kind = contract.ApprovalKindBrowserHandoff
	}
	if raw, err := json.Marshal(a); err == nil {
		out.Detail = raw
	}
	return out
}

func (s *Server) linkApprovalList(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.ApprovalListParams](req)
	if err != nil {
		return nil, err
	}
	status := app.ApprovalStatus("")
	if p.Pending {
		status = app.ApprovalStatusPending
	}
	approvals, err := s.store.ListApprovals(ctx, status)
	if err != nil {
		return nil, linkStoreError(err)
	}
	principal := linkRequestPrincipal(req)
	out := contract.ApprovalListResult{Approvals: []contract.Approval{}}
	for _, a := range approvals {
		if p.SessionID != "" && a.SessionID != p.SessionID {
			continue
		}
		visible, err := s.approvalVisibleToPrincipal(ctx, principal, a)
		if err != nil || !visible {
			continue
		}
		la := linkApproval(a)
		if req.Principal.Class == contract.ClassWatch {
			la.Detail = nil
			la.Summary = trimForWatch(la.Summary, 300)
		}
		out.Approvals = append(out.Approvals, la)
	}
	return out, nil
}

func (s *Server) linkApprovalResolve(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.ApprovalResolveParams](req)
	if err != nil {
		return nil, err
	}
	var status app.ApprovalStatus
	switch p.Decision {
	case "approve":
		status = app.ApprovalStatusApproved
	case "reject":
		status = app.ApprovalStatusRejected
	default:
		return nil, link.Errorf(contract.CodeInvalidRequest, "decision must be approve or reject")
	}
	if strings.TrimSpace(p.IdempotencyKey) == "" {
		return nil, link.Errorf(contract.CodeInvalidRequest, "idempotency_key is required")
	}
	key := req.Principal.DeviceID + "\x00approval.resolve\x00" + p.IdempotencyKey
	raw, err := s.link.receipts.Do(key, linkDigest(p), linkReceiptOptions{}, func() (any, error) {
		var input approvalDecisionInput
		if len(p.Inputs) > 0 {
			if err := json.Unmarshal(p.Inputs, &input.ApprovalInputSubmission); err != nil {
				return nil, &contract.Error{Code: contract.CodeInvalidRequest, NotSent: true, Message: "invalid approval inputs"}
			}
		}
		resolveCtx := ctx
		if req.Principal.Conditions.BrowserSurface {
			// A browser handoff decided on a desktop continues in that
			// desktop's built-in browser, under the approval's own task
			// binding: the paused run's binding stays fenced.
			if current, found, lookupErr := s.store.GetApproval(ctx, p.ApprovalID); lookupErr == nil && found && agent.BrowserHandoffApproval(current) {
				if adapter, adapterErr := s.linkReturnedBrowserAdapter(req.Principal, current.SessionID, current.ID); adapterErr == nil {
					resolveCtx = agent.WithDeviceBrowser(ctx, adapter)
				}
			}
		}
		outcome, err := s.resolveApprovalFor(resolveCtx, linkRequestPrincipal(req), p.ApprovalID, status, input, nil)
		if err != nil {
			var happy *happyPlanApprovalPending
			if asHappy(err, &happy) {
				happy.unlock()
				return nil, link.Errorf(contract.CodeUnsupportedCapability, "this approval is decided on the host")
			}
			slog.Warn("link approval resolve failed", "approval_id", p.ApprovalID, "error", err)
			return nil, linkConversationError(err)
		}
		decided := outcome.approval
		if a, ok := outcome.body["approval"].(app.Approval); ok {
			decided = a
		}
		if decided.SessionID != "" && decided.RunID != "" {
			// The run's end is published even when the device stopped waiting
			// for this reply: the subscription, not the reply, carries it.
			publishCtx := context.WithoutCancel(ctx)
			if result, found, err := s.runtime.LookupRunResult(publishCtx, decided.SessionID, decided.RunID); err == nil && found {
				status := s.linkRunStatusFromResult(publishCtx, decided.SessionID, decided.RunID, result, nil)
				s.link.runs.finish(decided.SessionID, status)
				// A run that a phone's approval let finish is pushed like any other; the
				// collapse id (the conversation) keeps a repeat from showing twice.
				s.linkPushRunFinished(decided.SessionID, status)
			}
		}
		return contract.ApprovalResolveResult{Approval: linkApproval(decided)}, nil
	})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}
