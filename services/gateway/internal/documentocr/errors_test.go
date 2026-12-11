package documentocr

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestClassifyReadsTheErrorChainNotItsText(t *testing.T) {
	cases := []struct {
		err  error
		want Outcome
	}{
		{ErrBusy, OutcomeBusy},
		{fmt.Errorf("wrapped: %w", ErrTimeout), OutcomeTimeout},
		{context.DeadlineExceeded, OutcomeTimeout},
		{ErrCancelled, OutcomeCancelled},
		{context.Canceled, OutcomeCancelled},
		{errors.New("document OCR service is busy"), OutcomeFailed},
		{errors.New("document OCR service returned HTTP 503"), OutcomeFailed},
	}
	for _, tc := range cases {
		if got := Classify(tc.err); got != tc.want {
			t.Errorf("Classify(%v) = %s, want %s", tc.err, got, tc.want)
		}
	}
}
