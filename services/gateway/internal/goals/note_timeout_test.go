package goals

import (
	"context"
	"testing"
	"time"
)

// The background goal-note model call must be bounded.
func TestNoteContextHasDeadline(t *testing.T) {
	ctx, cancel := noteContext(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > noteTimeout || time.Until(deadline) <= 0 {
		t.Fatalf("deadline = %v ok=%v", deadline, ok)
	}
}
