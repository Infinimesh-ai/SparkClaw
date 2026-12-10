package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestMemoryStorePassiveNotificationIdempotencyAndOwnerScope(t *testing.T) {
	st := NewMemoryStore()
	notification := testPassiveNotification("notification-1", "endpoint-1", "delivery-1", "fingerprint-1")

	created, inserted, err := st.CreatePassiveNotification(t.Context(), notification)
	if err != nil || !inserted || created.ID != notification.ID {
		t.Fatalf("create notification = %#v, %v, %v", created, inserted, err)
	}
	duplicate, inserted, err := st.CreatePassiveNotification(t.Context(), notification)
	if err != nil || inserted || duplicate.ID != notification.ID {
		t.Fatalf("duplicate notification = %#v, %v, %v", duplicate, inserted, err)
	}

	conflict := notification
	conflict.Fingerprint = "different"
	if _, _, err := st.CreatePassiveNotification(t.Context(), conflict); !errors.Is(err, ErrPassiveNotificationConflict) {
		t.Fatalf("different payload error = %v", err)
	}
	otherOwner := notification
	otherOwner.OwnerID = "other-owner"
	if _, _, err := st.CreatePassiveNotification(t.Context(), otherOwner); !errors.Is(err, ErrPassiveNotificationConflict) {
		t.Fatalf("different owner error = %v", err)
	}
	if _, ok := mustGetPassiveNotification(t, st, "other-owner", notification.ID); ok {
		t.Fatal("notification leaked across owners")
	}
	if got := mustCountUnreadPassiveNotifications(t, st, notification.OwnerID); got != 1 {
		t.Fatalf("unread count = %d", got)
	}
	read, err := st.MarkPassiveNotificationRead(t.Context(), notification.OwnerID, notification.ID, time.Time{})
	if err != nil || read.ReadAt == nil {
		t.Fatalf("mark read = %#v, %v", read, err)
	}
	if got := mustCountUnreadPassiveNotifications(t, st, notification.OwnerID); got != 0 {
		t.Fatalf("unread count after read = %d", got)
	}
}

func TestMemoryStorePassiveNotificationIdempotentReingestionAtScale(t *testing.T) {
	st := NewMemoryStore()
	const total = 1500
	base := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < total; i++ {
		notification := testPassiveNotification(
			fmt.Sprintf("notification-%04d", i), "endpoint-1",
			fmt.Sprintf("delivery-%04d", i), fmt.Sprintf("fingerprint-%04d", i),
		)
		notification.CreatedAt = base.Add(time.Duration(i) * time.Millisecond)
		if _, inserted, err := st.CreatePassiveNotification(t.Context(), notification); err != nil || !inserted {
			t.Fatalf("create %d = %v, %v", i, inserted, err)
		}
	}
	for i := 0; i < total; i++ {
		notification := testPassiveNotification(
			fmt.Sprintf("notification-%04d", i), "endpoint-1",
			fmt.Sprintf("delivery-%04d", i), fmt.Sprintf("fingerprint-%04d", i),
		)
		existing, inserted, err := st.CreatePassiveNotification(t.Context(), notification)
		if err != nil || inserted || existing.ID != notification.ID {
			t.Fatalf("replay %d = %#v, %v, %v", i, existing, inserted, err)
		}
	}
	tampered := testPassiveNotification("notification-0000", "endpoint-1", "delivery-0000", "fingerprint-tampered")
	if _, _, err := st.CreatePassiveNotification(t.Context(), tampered); !errors.Is(err, ErrPassiveNotificationConflict) {
		t.Fatalf("tampered replay error = %v", err)
	}
	if got := mustCountUnreadPassiveNotifications(t, st, app.DefaultOwnerID); got != total {
		t.Fatalf("unread count after replays = %d, want %d", got, total)
	}
}

func TestPrunePassiveNotificationsRetentionSweep(t *testing.T) {
	st := NewMemoryStore()
	now := time.Now().UTC()
	old := testPassiveNotification("notification-old", "endpoint-1", "delivery-old", "fingerprint-old")
	old.CreatedAt = now.AddDate(0, 0, -10)
	fresh := testPassiveNotification("notification-fresh", "endpoint-1", "delivery-fresh", "fingerprint-fresh")
	fresh.CreatedAt = now
	for _, notification := range []app.PassiveNotification{old, fresh} {
		if _, inserted, err := st.CreatePassiveNotification(t.Context(), notification); err != nil || !inserted {
			t.Fatalf("create %s = %v, %v", notification.ID, inserted, err)
		}
	}

	if removed := mustPrunePassiveNotifications(t, st, time.Time{}, 0); removed != 0 {
		t.Fatalf("disabled prune removed %d", removed)
	}
	if removed := mustPrunePassiveNotifications(t, st, now.AddDate(0, 0, -7), 0); removed != 1 {
		t.Fatalf("retention sweep removed %d", removed)
	}
	items := mustListPassiveNotifications(t, st, app.DefaultOwnerID, "", 10)
	if len(items) != 1 || items[0].ID != fresh.ID {
		t.Fatalf("surviving notifications = %#v", items)
	}
	// A pruned idempotency key must become replayable again.
	if _, inserted, err := st.CreatePassiveNotification(t.Context(), old); err != nil || !inserted {
		t.Fatalf("replay after retention prune = %v, %v", inserted, err)
	}
}

func TestPrunePassiveNotificationsCapEvictsReadOldestFirst(t *testing.T) {
	st := NewMemoryStore()
	now := time.Now().UTC()
	ids := []string{"read-old", "read-new", "unread-old", "unread-mid", "unread-new"}
	offsets := map[string]time.Duration{
		"read-old": -50 * time.Minute, "read-new": -10 * time.Minute,
		"unread-old": -40 * time.Minute, "unread-mid": -30 * time.Minute, "unread-new": -time.Minute,
	}
	for _, id := range ids {
		notification := testPassiveNotification(id, "endpoint-1", "delivery-"+id, "fingerprint-"+id)
		notification.CreatedAt = now.Add(offsets[id])
		if _, inserted, err := st.CreatePassiveNotification(t.Context(), notification); err != nil || !inserted {
			t.Fatalf("create %s = %v, %v", id, inserted, err)
		}
	}
	for _, id := range []string{"read-old", "read-new"} {
		if _, err := st.MarkPassiveNotificationRead(t.Context(), app.DefaultOwnerID, id, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}

	if removed := mustPrunePassiveNotifications(t, st, time.Time{}, 2); removed != 3 {
		t.Fatalf("cap eviction removed %d", removed)
	}
	items := mustListPassiveNotifications(t, st, app.DefaultOwnerID, "", 10)
	if len(items) != 2 || items[0].ID != "unread-new" || items[1].ID != "unread-mid" {
		// Both read records go first (oldest first), then the oldest unread.
		t.Fatalf("survivors after cap eviction = %#v", items)
	}
	// Owners at or under the cap are untouched.
	if removed := mustPrunePassiveNotifications(t, st, time.Time{}, 2); removed != 0 {
		t.Fatalf("stable prune removed %d", removed)
	}
}

func TestPassiveNotificationRevisionSignalsInboxChanges(t *testing.T) {
	st := NewMemoryStore()
	owner := app.DefaultOwnerID
	if got := mustPassiveNotificationRevision(t, st, owner); got != 0 {
		t.Fatalf("initial revision = %d", got)
	}
	notification := testPassiveNotification("notification-1", "endpoint-1", "delivery-1", "fingerprint-1")
	if _, _, err := st.CreatePassiveNotification(t.Context(), notification); err != nil {
		t.Fatal(err)
	}
	afterCreate := mustPassiveNotificationRevision(t, st, owner)
	if afterCreate == 0 {
		t.Fatal("create did not bump the revision")
	}
	if _, _, err := st.CreatePassiveNotification(t.Context(), notification); err != nil {
		t.Fatal(err)
	}
	if got := mustPassiveNotificationRevision(t, st, owner); got != afterCreate {
		t.Fatalf("idempotent replay changed revision %d -> %d", afterCreate, got)
	}
	if _, err := st.MarkPassiveNotificationRead(t.Context(), owner, notification.ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	afterRead := mustPassiveNotificationRevision(t, st, owner)
	if afterRead == afterCreate {
		t.Fatal("mark-read did not bump the revision")
	}
	if _, err := st.MarkPassiveNotificationRead(t.Context(), owner, notification.ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := mustPassiveNotificationRevision(t, st, owner); got != afterRead {
		t.Fatalf("repeated mark-read changed revision %d -> %d", afterRead, got)
	}
	if _, err := st.MarkAllPassiveNotificationsRead(t.Context(), owner, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := mustPassiveNotificationRevision(t, st, owner); got != afterRead {
		t.Fatalf("no-op mark-all changed revision %d -> %d", afterRead, got)
	}
	if removed := mustPrunePassiveNotifications(t, st, time.Now().UTC().Add(time.Minute), 0); removed != 1 {
		t.Fatalf("prune removed %d", removed)
	}
	if got := mustPassiveNotificationRevision(t, st, owner); got == afterRead {
		t.Fatal("prune did not bump the revision")
	}
	if got := mustPassiveNotificationRevision(t, st, "other-owner"); got != 0 {
		t.Fatalf("foreign owner revision = %d", got)
	}
}

func testPassiveNotification(id, endpointID, idempotencyKey, fingerprint string) app.PassiveNotification {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return app.PassiveNotification{
		ID: id, OwnerID: app.DefaultOwnerID, EndpointID: endpointID,
		IdempotencyKey: idempotencyKey, Fingerprint: fingerprint,
		NotificationID: "localmind-" + id, Source: "localmind",
		Kind:     app.PassiveNotificationKindDocumentMention,
		DeepLink: "https://localmind.example/workspace/doc", OccurredAt: now, CreatedAt: now,
	}
}
