package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type StoreErrorCode string

const (
	StoreErrorNotFound       StoreErrorCode = "not_found"
	StoreErrorConflict       StoreErrorCode = "conflict"
	StoreErrorInvalid        StoreErrorCode = "invalid"
	StoreErrorCanceled       StoreErrorCode = "canceled"
	StoreErrorTimeout        StoreErrorCode = "timeout"
	StoreErrorUnavailable    StoreErrorCode = "unavailable"
	StoreErrorDurability     StoreErrorCode = "durability_failed"
	StoreErrorUnknownOutcome StoreErrorCode = "unknown_outcome"
	StoreErrorCorrupt        StoreErrorCode = "corrupt"
	StoreErrorInternal       StoreErrorCode = "internal"
)

// StoreOperation identifies one repository method. The constants and their
// operationSpecs live in the generated operation.go; edit
// operation_table.txt and regenerate instead of editing that file.
type StoreOperation string

//go:generate go run ../../cmd/storeopgen -table operation_table.txt -out operation.go

type StoreError struct {
	Code      StoreErrorCode
	Operation StoreOperation
	Err       error
}

func (e *StoreError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return fmt.Sprintf("store %s failed: %s", e.Operation, e.Code)
	}
	return fmt.Sprintf("store %s failed: %s: %v", e.Operation, e.Code, e.Err)
}

func (e *StoreError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func StoreErrorCodeOf(err error) StoreErrorCode {
	var storeError *StoreError
	if errors.As(err, &storeError) {
		return storeError.Code
	}
	return ""
}

// IsUnknownOutcome reports whether a write may or may not have committed; it
// is the Unknown classifier for idempotency.Reconcile.
func IsUnknownOutcome(err error) bool {
	return StoreErrorCodeOf(err) == StoreErrorUnknownOutcome
}

type OperationTimeouts struct {
	Read        time.Duration
	Write       time.Duration
	Transaction time.Duration
	supervisor  *Supervisor
}

var defaultOperationTimeouts = OperationTimeouts{
	Read:        10 * time.Second,
	Write:       30 * time.Second,
	Transaction: 60 * time.Second,
}

type operationMode string
type operationTimeoutClass string

const (
	operationRead  operationMode = "read"
	operationWrite operationMode = "write"

	timeoutRead        operationTimeoutClass = "read"
	timeoutWrite       operationTimeoutClass = "write"
	timeoutTransaction operationTimeoutClass = "transaction"
)

type operationSpec struct {
	ID         StoreOperation
	Repository string
	Method     string
	Mode       operationMode
	Timeout    operationTimeoutClass
}

func normalizeOperationTimeouts(timeouts OperationTimeouts) OperationTimeouts {
	if timeouts.Read <= 0 {
		timeouts.Read = defaultOperationTimeouts.Read
	}
	if timeouts.Write <= 0 {
		timeouts.Write = defaultOperationTimeouts.Write
	}
	if timeouts.Transaction <= 0 {
		timeouts.Transaction = defaultOperationTimeouts.Transaction
	}
	return timeouts
}

func operationContext(parent context.Context, operation StoreOperation, timeouts OperationTimeouts) (context.Context, context.CancelFunc) {
	spec := operationSpecs[operation]
	timeout := timeouts.Read
	if spec.Timeout == timeoutWrite {
		timeout = timeouts.Write
	} else if spec.Timeout == timeoutTransaction {
		timeout = timeouts.Transaction
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if deadline, exists := parent.Deadline(); exists && time.Until(deadline) <= timeout {
		ctx, cancel = context.WithCancel(parent)
	} else {
		ctx, cancel = context.WithTimeout(parent, timeout)
	}
	if timeouts.supervisor == nil {
		return ctx, cancel
	}
	if parentSpan, _ := parent.Value(operationSpanContextKey{}).(*operationSpan); parentSpan != nil &&
		parentSpan.supervisor == timeouts.supervisor && parentSpan.operation == operation {
		return ctx, cancel
	}
	span, admitted := timeouts.supervisor.begin(operation)
	if !admitted {
		return context.WithValue(ctx, operationDeniedContextKey{}, ErrRuntimeClosing), cancel
	}
	ctx = context.WithValue(ctx, operationSpanContextKey{}, span)
	return ctx, func() {
		span.finish(ctx)
		cancel()
	}
}

func contextStoreError(operation StoreOperation, ctx context.Context, cause error) error {
	code := StoreErrorInternal
	if errors.Is(cause, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		code = StoreErrorCanceled
	} else if errors.Is(cause, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		code = StoreErrorTimeout
	}
	markOperationOutcome(ctx, code)
	return &StoreError{Code: code, Operation: operation, Err: cause}
}

func operationContextError(operation StoreOperation, ctx context.Context) error {
	if cause, denied := ctx.Value(operationDeniedContextKey{}).(error); denied {
		return storeError(ctx, operation, StoreErrorUnavailable, cause)
	}
	if err := ctx.Err(); err != nil {
		return contextStoreError(operation, ctx, err)
	}
	return nil
}

func storeError(ctx context.Context, operation StoreOperation, code StoreErrorCode, cause error) error {
	markOperationOutcome(ctx, code)
	return &StoreError{Code: code, Operation: operation, Err: cause}
}
