package store

import (
	"context"
	"regexp"
	"slices"
	"time"
)

// EmailSendOperation is one send attempt in the Gateway-owned send ledger
// (docs/app-cli-retirement-automation-script-migration.md §7). Gateway is the
// only owner of its state; the browser extension is a transport.
type EmailSendOperation struct {
	OperationID       string    `json:"operation_id"`
	Provider          string    `json:"provider"`
	State             string    `json:"state"`
	Reason            string    `json:"reason,omitempty"`
	Resolution        string    `json:"resolution,omitempty"`
	ProviderMessageID string    `json:"provider_message_id,omitempty"`
	ProviderThreadID  string    `json:"provider_thread_id,omitempty"`
	RecipientDigest   string    `json:"recipient_digest,omitempty"`
	ScriptRevision    string    `json:"script_revision,omitempty"`
	Version           int64     `json:"version"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

const (
	EmailSendReserved   = "reserved"
	EmailSendDispatched = "dispatched"
	EmailSendSent       = "sent"
	EmailSendNotSent    = "not_sent"
	EmailSendUnknown    = "unknown"
)

// EmailSendOperationCommand reserves a new operation, or moves an existing
// one from one of From to Operation.State. A transition never creates a row,
// and reserve never replaces one.
type EmailSendOperationCommand struct {
	OwnerID   string
	Action    string
	From      []string
	Operation EmailSendOperation
}

type EmailSendOperationResult struct {
	Operation EmailSendOperation
	Applied   bool
}

var _ EmailSendLedgerRepository = (*MemoryStore)(nil)
var _ EmailSendLedgerRepository = (*FileStore)(nil)
var _ EmailSendLedgerRepository = (*PostgresStore)(nil)

var emailSendOperationID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func validEmailSendState(state string) bool {
	return slices.Contains([]string{EmailSendReserved, EmailSendDispatched, EmailSendSent, EmailSendNotSent, EmailSendUnknown}, state)
}

// Allowed transitions; terminal states only accept an owner resolution of
// unknown, recorded through Resolution.
var emailSendTransitions = map[string][]string{
	EmailSendReserved:   {EmailSendDispatched, EmailSendNotSent, EmailSendUnknown},
	EmailSendDispatched: {EmailSendSent, EmailSendNotSent, EmailSendUnknown},
	EmailSendUnknown:    {EmailSendSent, EmailSendNotSent, EmailSendUnknown},
}

func changeEmailSendOperation(e *emailEngine, c EmailSendOperationCommand) (EmailSendOperationResult, error) {
	next := c.Operation
	if !emailSendOperationID.MatchString(next.OperationID) || !validEmailSendState(next.State) || len(next.Reason) > 128 || len(next.Resolution) > 64 ||
		len(next.ProviderMessageID) > 1024 || len(next.ProviderThreadID) > 1024 || len(next.RecipientDigest) > 80 || len(next.ScriptRevision) > 128 {
		return EmailSendOperationResult{}, errEmailInvalid
	}
	current, exists := emailGet[EmailSendOperation](e, "send_operation", next.OperationID)
	if e.err != nil {
		return EmailSendOperationResult{}, e.err
	}
	switch c.Action {
	case "reserve":
		if exists {
			return EmailSendOperationResult{Operation: current}, nil
		}
		if next.State != EmailSendReserved || next.Provider == "" {
			return EmailSendOperationResult{}, errEmailInvalid
		}
		next.Version, next.CreatedAt, next.UpdatedAt = 1, e.now, e.now
	case "transition":
		if !exists {
			return EmailSendOperationResult{}, errEmailNotFound
		}
		if !slices.Contains(c.From, current.State) || !slices.Contains(emailSendTransitions[current.State], next.State) {
			return EmailSendOperationResult{Operation: current}, nil
		}
		merged := current
		merged.State, merged.Reason, merged.UpdatedAt, merged.Version = next.State, next.Reason, e.now, current.Version+1
		if next.Resolution != "" {
			merged.Resolution = next.Resolution
		}
		if next.ProviderMessageID != "" {
			merged.ProviderMessageID = next.ProviderMessageID
		}
		if next.ProviderThreadID != "" {
			merged.ProviderThreadID = next.ProviderThreadID
		}
		if next.RecipientDigest != "" {
			merged.RecipientDigest = next.RecipientDigest
		}
		next = merged
	default:
		return EmailSendOperationResult{}, errEmailInvalid
	}
	emailPut(e, "send_operation", next.OperationID, "", next.Provider, next.State, "", emailOrder(next.CreatedAt, next.OperationID), next)
	return EmailSendOperationResult{Operation: next, Applied: true}, e.err
}

func listEmailSendOperations(e *emailEngine, states []string) ([]EmailSendOperation, error) {
	out := []EmailSendOperation{}
	after := ""
	for page := 0; page < 1000; page++ {
		rows := emailList[EmailSendOperation](e, emailRowsQuery{Kind: "send_operation", States: states, After: after, Limit: 100, Asc: true})
		if e.err != nil {
			return nil, e.err
		}
		out = append(out, rows...)
		if len(rows) < 100 {
			break
		}
		after = emailOrder(rows[len(rows)-1].CreatedAt, rows[len(rows)-1].OperationID)
	}
	return out, e.err
}

type emailSendOperationLookup struct {
	Operation EmailSendOperation
	Found     bool
}

func getEmailSendOperation(e *emailEngine, id string) (emailSendOperationLookup, error) {
	if !emailSendOperationID.MatchString(id) {
		return emailSendOperationLookup{}, errEmailInvalid
	}
	row, found := emailGet[EmailSendOperation](e, "send_operation", id)
	return emailSendOperationLookup{Operation: row, Found: found}, e.err
}

func (s *MemoryStore) GetEmailSendOperation(ctx context.Context, owner, id string) (EmailSendOperation, bool, error) {
	out, err := emailMemoryRun(s, ctx, OperationGetEmailSendOperation, owner, "", nil, false, func(e *emailEngine) (emailSendOperationLookup, error) { return getEmailSendOperation(e, id) })
	return out.Operation, out.Found, err
}
func (s *PostgresStore) GetEmailSendOperation(ctx context.Context, owner, id string) (EmailSendOperation, bool, error) {
	out, err := emailPostgresRun(s, ctx, OperationGetEmailSendOperation, owner, "", nil, false, func(e *emailEngine) (emailSendOperationLookup, error) { return getEmailSendOperation(e, id) })
	return out.Operation, out.Found, err
}
func (s *FileStore) GetEmailSendOperation(ctx context.Context, owner, id string) (EmailSendOperation, bool, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGetEmailSendOperation, fileAdmissionCapacity)
	if err != nil {
		return EmailSendOperation{}, false, err
	}
	defer release()
	out, err := emailFileRun(s, ctx, OperationGetEmailSendOperation, owner, "", nil, false, func(e *emailEngine) (emailSendOperationLookup, error) { return getEmailSendOperation(e, id) })
	return out.Operation, out.Found, err
}

func (s *MemoryStore) ChangeEmailSendOperation(ctx context.Context, c EmailSendOperationCommand) (EmailSendOperationResult, error) {
	return emailMemoryRun(s, ctx, OperationChangeEmailSendOperation, c.OwnerID, "", nil, true, func(e *emailEngine) (EmailSendOperationResult, error) { return changeEmailSendOperation(e, c) })
}
func (s *MemoryStore) ListEmailSendOperations(ctx context.Context, owner string, states []string) ([]EmailSendOperation, error) {
	return emailMemoryRun(s, ctx, OperationListEmailSendOperations, owner, "", nil, false, func(e *emailEngine) ([]EmailSendOperation, error) { return listEmailSendOperations(e, states) })
}
func (s *PostgresStore) ChangeEmailSendOperation(ctx context.Context, c EmailSendOperationCommand) (EmailSendOperationResult, error) {
	return emailPostgresRun(s, ctx, OperationChangeEmailSendOperation, c.OwnerID, "", nil, true, func(e *emailEngine) (EmailSendOperationResult, error) { return changeEmailSendOperation(e, c) })
}
func (s *PostgresStore) ListEmailSendOperations(ctx context.Context, owner string, states []string) ([]EmailSendOperation, error) {
	return emailPostgresRun(s, ctx, OperationListEmailSendOperations, owner, "", nil, false, func(e *emailEngine) ([]EmailSendOperation, error) { return listEmailSendOperations(e, states) })
}
func (s *FileStore) ChangeEmailSendOperation(ctx context.Context, c EmailSendOperationCommand) (EmailSendOperationResult, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationChangeEmailSendOperation, fileAdmissionCapacity)
	if err != nil {
		return EmailSendOperationResult{}, err
	}
	defer release()
	return emailFileRun(s, ctx, OperationChangeEmailSendOperation, c.OwnerID, "", nil, true, func(e *emailEngine) (EmailSendOperationResult, error) { return changeEmailSendOperation(e, c) })
}
func (s *FileStore) ListEmailSendOperations(ctx context.Context, owner string, states []string) ([]EmailSendOperation, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationListEmailSendOperations, fileAdmissionCapacity)
	if err != nil {
		return nil, err
	}
	defer release()
	return emailFileRun(s, ctx, OperationListEmailSendOperations, owner, "", nil, false, func(e *emailEngine) ([]EmailSendOperation, error) { return listEmailSendOperations(e, states) })
}
