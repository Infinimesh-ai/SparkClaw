package documentocr

import (
	"context"
	"errors"
)

// Call outcome classes. Adapters return errors whose chain holds one of these
// so callers classify a failed call without reading its text.
var (
	ErrBusy      = errors.New("document OCR service is busy")
	ErrTimeout   = errors.New("document OCR inference timed out")
	ErrCancelled = errors.New("document OCR inference was cancelled")
)

// Outcome is the class of one OCR call error.
type Outcome string

const (
	OutcomeBusy      Outcome = "busy"
	OutcomeTimeout   Outcome = "timeout"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeFailed    Outcome = "failed"
)

// Classify returns the class of a non-nil OCR call error. Context errors
// count as timeout or cancellation.
func Classify(err error) Outcome {
	switch {
	case errors.Is(err, ErrBusy):
		return OutcomeBusy
	case errors.Is(err, ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return OutcomeTimeout
	case errors.Is(err, ErrCancelled), errors.Is(err, context.Canceled):
		return OutcomeCancelled
	default:
		return OutcomeFailed
	}
}
