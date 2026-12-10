package gateway

import (
	"context"
	"testing"
	"time"
)

// The background goal-note model call must be bounded.
func TestGoalNoteContextHasDeadline(t *testing.T) {
	ctx, cancel := goalNoteContext(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > goalNoteTimeout || time.Until(deadline) <= 0 {
		t.Fatalf("deadline = %v ok=%v", deadline, ok)
	}
}
