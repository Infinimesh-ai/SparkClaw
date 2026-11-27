package emailautomation

import (
	"context"
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// SendLedger is the Gateway-owned send ledger of design §7. Rules:
//  1. A dispatched operation is never dispatched again by automatic code.
//  2. A call refused before acceptance returns to not_sent; an ambiguous one
//     becomes unknown.
//  3. On start, reserved becomes not_sent and dispatched becomes unknown.
//  4. unknown is settled only by read-only reconcile finding the message, or
//     by the owner.
type SendLedger struct {
	repository store.EmailSendLedgerRepository
}

func NewSendLedger(repository store.EmailSendLedgerRepository) *SendLedger {
	if repository == nil {
		return nil
	}
	return &SendLedger{repository: repository}
}

var ErrSendLedgerUnavailable = errors.New("email send ledger is unavailable")

type mailOwnerKey struct{}

// withMailOwner carries the owner of a send to the runner, whose ScriptRunner
// signature predates owner-scoped send state.
func withMailOwner(ctx context.Context, owner string) context.Context {
	return context.WithValue(ctx, mailOwnerKey{}, owner)
}

func mailOwner(ctx context.Context) string {
	owner, _ := ctx.Value(mailOwnerKey{}).(string)
	return strings.TrimSpace(owner)
}

func (l *SendLedger) Reserve(ctx context.Context, owner string, operation store.EmailSendOperation) (store.EmailSendOperation, bool, error) {
	if l == nil {
		return store.EmailSendOperation{}, false, ErrSendLedgerUnavailable
	}
	operation.State = store.EmailSendReserved
	result, err := l.repository.ChangeEmailSendOperation(ctx, store.EmailSendOperationCommand{OwnerID: owner, Action: "reserve", Operation: operation})
	return result.Operation, result.Applied, err
}

func (l *SendLedger) Transition(ctx context.Context, owner string, from []string, next store.EmailSendOperation) (store.EmailSendOperation, bool, error) {
	if l == nil {
		return store.EmailSendOperation{}, false, ErrSendLedgerUnavailable
	}
	result, err := l.repository.ChangeEmailSendOperation(ctx, store.EmailSendOperationCommand{OwnerID: owner, Action: "transition", From: from, Operation: next})
	return result.Operation, result.Applied, err
}

func (l *SendLedger) Get(ctx context.Context, owner, operationID string) (store.EmailSendOperation, bool, error) {
	if l == nil {
		return store.EmailSendOperation{}, false, ErrSendLedgerUnavailable
	}
	return l.repository.GetEmailSendOperation(ctx, owner, operationID)
}

// Adopt records an operation issued before the ledger existed (App-CLI op3)
// as unknown. It never dispatches.
func (l *SendLedger) Adopt(ctx context.Context, owner, operationID, provider string) (store.EmailSendOperation, bool, error) {
	reserved, created, err := l.Reserve(ctx, owner, store.EmailSendOperation{OperationID: operationID, Provider: provider})
	if err != nil || !created {
		return reserved, false, err
	}
	next := reserved
	next.State, next.Reason = store.EmailSendUnknown, "adopted_from_app_cli"
	return l.Transition(ctx, owner, []string{store.EmailSendReserved}, next)
}

// Recover applies rule 3 for one owner at Gateway start, before any send.
func (l *SendLedger) Recover(ctx context.Context, owner string) (int, error) {
	if l == nil {
		return 0, nil
	}
	rows, err := l.repository.ListEmailSendOperations(ctx, owner, []string{store.EmailSendReserved, store.EmailSendDispatched})
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, row := range rows {
		next := row
		next.State, next.Reason = store.EmailSendUnknown, "gateway_restarted_after_dispatch"
		if row.State == store.EmailSendReserved {
			next.State, next.Reason = store.EmailSendNotSent, "gateway_restarted_before_dispatch"
		}
		if _, applied, err := l.Transition(ctx, owner, []string{row.State}, next); err != nil {
			return changed, err
		} else if applied {
			changed++
		}
	}
	return changed, nil
}

// Resolve records the owner's conclusion for an unknown operation. It never
// dispatches; a new attempt is a new operation.
func (l *SendLedger) Resolve(ctx context.Context, owner, operationID, resolution string) (store.EmailSendOperation, error) {
	current, found, err := l.Get(ctx, owner, operationID)
	if err != nil {
		return store.EmailSendOperation{}, err
	}
	if !found || current.State != store.EmailSendUnknown {
		return current, errSendNotUnknown
	}
	next := current
	next.Resolution = resolution
	switch resolution {
	case "confirmed_sent":
		next.State = store.EmailSendSent
	case "confirmed_not_sent":
		next.State = store.EmailSendNotSent
	case "accept_unknown":
		next.State = store.EmailSendUnknown
	default:
		return current, errSendNotUnknown
	}
	out, applied, err := l.Transition(ctx, owner, []string{store.EmailSendUnknown}, next)
	if err == nil && !applied {
		err = errSendNotUnknown
	}
	return out, err
}

var errSendNotUnknown = errors.New("email send operation is not awaiting a resolution")
