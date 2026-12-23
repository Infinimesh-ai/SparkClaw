package jingsiruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// JingSi keeps which mailboxes are received and shows the mail; collecting,
// sending and deleting it stays here (InfiniCenter decision 0056, draft).

const (
	maxMailIDs = 100
	// maxMailStatusBytes bounds the status with its open warnings.
	maxMailStatusBytes = 1 << 20
)

var (
	ErrMailInvalid     = errors.New("mail request is invalid")
	ErrMailNotFound    = errors.New("mail record not found")
	ErrMailConflict    = errors.New("mail is in use")
	ErrMailPaused      = errors.New("the mailbox is not received")
	ErrMailUnqualified = errors.New("the provider cannot be received")
)

type MailRegistration struct {
	Version   int64               `json:"version"`
	Mailboxes []RegisteredMailbox `json:"mailboxes"`
}

type RegisteredMailbox struct {
	Provider  string `json:"provider"`
	Directory string `json:"directory"`
	Enabled   bool   `json:"enabled"`
}

type MailRegistrationResult struct {
	Applied bool `json:"applied"`
	// Version is the one that holds after the call.
	Version int64 `json:"version"`
}

// RegistrationState is what became of one entry: applied, applying or failed.
type RegistrationState struct {
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
	State    string `json:"state"`
	Code     string `json:"code,omitempty"`
}

type MailStatus struct {
	RegistrationVersion int64               `json:"registration_version"`
	Registrations       []RegistrationState `json:"registrations"`
	Mailboxes           any                 `json:"mailboxes"`
	// OpenWarnings are the ids of warnings nobody acknowledged, by mailbox.
	OpenWarnings map[string][]string `json:"open_warnings"`
	Capacity     any                 `json:"capacity,omitempty"`
}

type MailRemoval struct {
	DeletedMails int   `json:"deleted_mails"`
	FreedBytes   int64 `json:"freed_bytes"`
}

type MailCleanup struct {
	Purged     int   `json:"purged"`
	FreedBytes int64 `json:"freed_bytes"`
}

// MailControl is the mail service of the owner JingSi works for.
type MailControl interface {
	ApplyMailRegistration(ctx context.Context, value MailRegistration) (MailRegistrationResult, error)
	MailStatus(ctx context.Context) (MailStatus, error)
	SyncMail(ctx context.Context, mailboxID string) (any, error)
	MailWarnings(ctx context.Context, mailboxID, cursor string, limit int) (any, error)
	DeleteMails(ctx context.Context, operationID string, mailIDs []string) (MailRemoval, error)
	CleanupMails(ctx context.Context, operationID string, mailIDs []string) (MailCleanup, error)
}

type mailRequest struct {
	Protocol      string          `json:"protocol"`
	Kind          string          `json:"kind"`
	RequestID     string          `json:"request_id"`
	Authorization Authorization   `json:"authorization"`
	Payload       json.RawMessage `json:"payload"`
}

type mailPayload struct {
	Version     int64               `json:"version,omitempty"`
	Mailboxes   []RegisteredMailbox `json:"mailboxes,omitempty"`
	MailboxID   string              `json:"mailbox_id,omitempty"`
	Cursor      string              `json:"cursor,omitempty"`
	Limit       int                 `json:"limit,omitempty"`
	OperationID string              `json:"operation_id,omitempty"`
	MailIDs     []string            `json:"mail_ids,omitempty"`
}

func (v mailPayload) validateTargets() error {
	if len(v.MailIDs) == 0 || len(v.MailIDs) > maxMailIDs {
		return ErrMailInvalid
	}
	for _, id := range v.MailIDs {
		if validateToken("mail id", id, 256) != nil {
			return ErrMailInvalid
		}
	}
	return validateToken("operation id", v.OperationID, 256)
}

// BindMail enables the mail actions. Without it they do not exist.
func (p *Provider) BindMail(control MailControl) {
	if p != nil && control != nil {
		p.mail.Store(&control)
	}
}

func (p *Provider) serveMail(w http.ResponseWriter, request *http.Request) {
	bound := p.mail.Load()
	if bound == nil {
		writeProblem(w, http.StatusNotFound, "request_route", "not_found", false, 0)
		return
	}
	kind := map[string]string{
		"/v1/mail-registration:apply": "mail_registration.apply", "/v1/mail:status": "mail.status", "/v1/mail:sync": "mail.sync",
		"/v1/mail:warnings": "mail.warnings", "/v1/mail:delete": "mail.delete", "/v1/mail:cleanup": "mail.cleanup",
	}[request.URL.Path]
	var value mailRequest
	var payload mailPayload
	err := decodeRequest(request, &value)
	if err == nil {
		err = validateCommon(value.Protocol, value.Kind, kind+".request", value.RequestID, value.Authorization)
	}
	if err == nil {
		err = json.Unmarshal(value.Payload, &payload)
	}
	if err != nil || len(payload.Cursor) > 2048 || payload.Limit < 0 || payload.Limit > 100 ||
		payload.MailboxID != "" && validateToken("mailbox id", payload.MailboxID, 256) != nil {
		writeProblem(w, http.StatusBadRequest, safeRequestID(value.RequestID), "invalid_request", false, 0)
		return
	}
	if !value.Authorization.DeadlineAt.After(p.now().UTC()) {
		writeProblem(w, http.StatusForbidden, value.RequestID, "permission_denied", false, 0)
		return
	}
	control, ctx := *bound, request.Context()
	var result any
	switch kind {
	case "mail_registration.apply":
		result, err = control.ApplyMailRegistration(ctx, MailRegistration{Version: payload.Version, Mailboxes: payload.Mailboxes})
	case "mail.status":
		result, err = control.MailStatus(ctx)
	case "mail.sync":
		result, err = control.SyncMail(ctx, payload.MailboxID)
	case "mail.warnings":
		result, err = control.MailWarnings(ctx, payload.MailboxID, payload.Cursor, payload.Limit)
	case "mail.delete":
		if err = payload.validateTargets(); err == nil {
			result, err = control.DeleteMails(ctx, payload.OperationID, payload.MailIDs)
		} else {
			err = ErrMailInvalid
		}
	case "mail.cleanup":
		if err = payload.validateTargets(); err == nil {
			result, err = control.CleanupMails(ctx, payload.OperationID, payload.MailIDs)
		} else {
			err = ErrMailInvalid
		}
	}
	switch {
	case err == nil:
		writeBounded(w, http.StatusOK, map[string]any{
			"protocol": Protocol, "kind": kind + ".result", "request_id": value.RequestID, "payload": result,
		}, maxMailStatusBytes)
	case errors.Is(err, ErrMailInvalid):
		writeProblem(w, http.StatusBadRequest, value.RequestID, "invalid_request", false, 0)
	case errors.Is(err, ErrMailNotFound):
		writeProblem(w, http.StatusNotFound, value.RequestID, "not_found", false, 0)
	case errors.Is(err, ErrMailConflict):
		writeProblem(w, http.StatusConflict, value.RequestID, "mail_conflict", false, 0)
	case errors.Is(err, ErrMailPaused):
		writeProblem(w, http.StatusConflict, value.RequestID, "mail_receiving_paused", false, 0)
	case errors.Is(err, ErrMailUnqualified):
		writeProblem(w, http.StatusConflict, value.RequestID, "mail_incremental_unqualified", false, 0)
	default:
		// The error may name an address, so only the action is logged.
		p.logger.Error("jingsi runtime mail action failed", "action", kind, "request_id", value.RequestID)
		writeProblem(w, http.StatusServiceUnavailable, value.RequestID, "runtime_unavailable", true, 1000)
	}
}
