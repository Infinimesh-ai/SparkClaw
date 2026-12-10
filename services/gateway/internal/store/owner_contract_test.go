package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestOwnerRepositoryMemoryContract(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(testing.TB) testBackend
	}{
		{name: "memory", new: func(testing.TB) testBackend { return NewMemoryStore() }},
	} {
		t.Run(backend.name, func(t *testing.T) {
			repository := backend.new(t)
			createdAt := time.Date(2026, 8, 20, 1, 2, 3, 456789123, time.FixedZone("test", 8*60*60))
			preferences := map[string]string{"tone": "brief"}
			auditsBefore := len(mustListAudit(t, repository, ""))
			eventsBefore := len(mustEventsAfter(t, repository, "", ""))
			saved, err := repository.SaveOwnerProfile(context.Background(), app.OwnerProfile{
				ID: "  owner-contract  ", Source: "  source  ", ExternalRef: "  external  ",
				WorkspaceRoot: "  /workspace  ", DefaultChannel: "  weixin  ",
				DefaultBindingID: "  binding  ", DisplayName: "   ", Email: "  owner@example.test  ",
				Preferences: preferences, CreatedAt: createdAt,
			})
			if err != nil {
				t.Fatal(err)
			}
			if saved.ID != "owner-contract" || saved.Source != "source" || saved.ExternalRef != "external" ||
				saved.WorkspaceRoot != "/workspace" || saved.DefaultChannel != "weixin" ||
				saved.DefaultBindingID != "binding" || saved.DisplayName != "Owner" || saved.Email != "owner@example.test" {
				t.Fatalf("normalized profile = %#v", saved)
			}
			wantCreatedAt := createdAt.UTC().Truncate(time.Microsecond)
			if !saved.CreatedAt.Equal(wantCreatedAt) || saved.CreatedAt.Location() != time.UTC ||
				saved.UpdatedAt.Nanosecond()%1000 != 0 || saved.Preferences == nil {
				t.Fatalf("assigned metadata = %#v", saved)
			}
			if len(mustListAudit(t, repository, "")) != auditsBefore+1 || len(mustEventsAfter(t, repository, "", "")) != eventsBefore+1 {
				t.Fatal("owner profile, audit, and event did not commit together")
			}

			preferences["tone"] = "input-mutated"
			saved.Preferences["tone"] = "output-mutated"
			got, found, err := repository.GetOwnerProfileByID(context.Background(), saved.ID)
			if err != nil || !found || got.Preferences["tone"] != "brief" {
				t.Fatalf("input/output clone = %#v found=%v err=%v", got, found, err)
			}
			got.Preferences["tone"] = "read-mutated"
			again, found, err := repository.GetOwnerProfileByID(context.Background(), saved.ID)
			if err != nil || !found || again.Preferences["tone"] != "brief" {
				t.Fatalf("read clone = %#v found=%v err=%v", again, found, err)
			}

			if missing, found, err := repository.GetOwnerProfileByID(context.Background(), "missing"); err != nil || found || !reflect.ValueOf(missing).IsZero() {
				t.Fatalf("normal absence = %#v found=%v err=%v", missing, found, err)
			}
			defaultProfile, err := repository.GetOwnerProfile(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			byBlankID, found, err := repository.GetOwnerProfileByID(context.Background(), "   ")
			if err != nil || !found || !OwnerProfilesEqual(defaultProfile, byBlankID) {
				t.Fatalf("blank ID = %#v found=%v err=%v", byBlankID, found, err)
			}
			if _, found, err := repository.FindOwnerProfileByExternalRef(context.Background(), "", "external"); err != nil || found {
				t.Fatalf("blank source lookup found=%v err=%v", found, err)
			}
			if _, found, err := repository.FindOwnerProfileByExternalRef(context.Background(), "source", ""); err != nil || found {
				t.Fatalf("blank external ref lookup found=%v err=%v", found, err)
			}
		})
	}
}

func TestOwnerRepositoryOrderingAndExternalRefTieBreak(t *testing.T) {
	createdAt := time.Date(2026, 8, 20, 0, 0, 0, 123, time.UTC)
	newer := createdAt.Add(2 * time.Hour)
	tied := createdAt.Add(time.Hour)
	defaultProfile := app.OwnerProfile{
		ID: app.DefaultOwnerID, Source: "web", DisplayName: "Owner", Preferences: map[string]string{},
		CreatedAt: createdAt, UpdatedAt: newer,
	}
	profiles := map[string]app.OwnerProfile{
		app.DefaultOwnerID: defaultProfile,
		"owner-b":          {ID: "owner-b", Source: "weixin", ExternalRef: "same", DisplayName: "B", Preferences: map[string]string{}, CreatedAt: createdAt, UpdatedAt: tied},
		"owner-a":          {ID: "owner-a", Source: "weixin", ExternalRef: "same", DisplayName: "A", Preferences: map[string]string{}, CreatedAt: createdAt, UpdatedAt: tied},
	}

	memory := NewMemoryStore()
	memory.mu.Lock()
	memory.ownerProfile = cloneOwnerProfile(defaultProfile)
	memory.ownerProfiles = cloneOwnerProfileMap(profiles)
	for id, profile := range profiles {
		memory.ownerWriteHighWater[id] = profile.UpdatedAt
	}
	memory.mu.Unlock()

	for _, backend := range []struct {
		name       string
		repository OwnerRepository
	}{{name: "memory", repository: memory}} {
		t.Run(backend.name, func(t *testing.T) {
			listed, err := backend.repository.ListOwnerProfiles(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(listed) != 3 || listed[0].ID != app.DefaultOwnerID || listed[1].ID != "owner-a" || listed[2].ID != "owner-b" {
				t.Fatalf("ordered owners = %#v", listed)
			}
			found, ok, err := backend.repository.FindOwnerProfileByExternalRef(context.Background(), " weixin ", " same ")
			if err != nil || !ok || found.ID != "owner-a" {
				t.Fatalf("tie-break lookup = %#v found=%v err=%v", found, ok, err)
			}
			listed[0].Preferences["mutated"] = "yes"
			fresh, err := backend.repository.ListOwnerProfiles(context.Background())
			if err != nil || len(fresh[0].Preferences) != 0 {
				t.Fatalf("list clone = %#v err=%v", fresh, err)
			}
		})
	}
}

func TestOwnerRepositoryCancellationAndTimeout(t *testing.T) {
	for _, backend := range []struct {
		name       string
		repository OwnerRepository
	}{{name: "memory", repository: NewMemoryStore()}} {
		t.Run(backend.name, func(t *testing.T) {
			canceled, cancel := context.WithCancel(context.Background())
			cancel()
			calls := []func(context.Context) error{
				func(ctx context.Context) error { _, err := backend.repository.GetOwnerProfile(ctx); return err },
				func(ctx context.Context) error {
					_, err := backend.repository.UpdateOwnerProfile(ctx, app.OwnerProfile{})
					return err
				},
				func(ctx context.Context) error {
					_, _, err := backend.repository.GetOwnerProfileByID(ctx, "owner")
					return err
				},
				func(ctx context.Context) error {
					_, err := backend.repository.SaveOwnerProfile(ctx, app.OwnerProfile{ID: "owner-canceled"})
					return err
				},
				func(ctx context.Context) error { _, err := backend.repository.ListOwnerProfiles(ctx); return err },
				func(ctx context.Context) error {
					_, _, err := backend.repository.FindOwnerProfileByExternalRef(ctx, "source", "ref")
					return err
				},
			}
			for index, call := range calls {
				if err := call(canceled); StoreErrorCodeOf(err) != StoreErrorCanceled {
					t.Fatalf("call %d canceled error = %v code=%q", index, err, StoreErrorCodeOf(err))
				}
			}

			timedOut, timeoutCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer timeoutCancel()
			if _, err := backend.repository.SaveOwnerProfile(timedOut, app.OwnerProfile{ID: "owner-timeout"}); StoreErrorCodeOf(err) != StoreErrorTimeout {
				t.Fatalf("timeout error = %v code=%q", err, StoreErrorCodeOf(err))
			}
		})
	}

}

func TestOwnerTimestampHighWaterAndLegacyCreatedAtPreservation(t *testing.T) {
	store := NewMemoryStore()
	fixed := time.Date(2026, 8, 20, 1, 0, 0, 123456789, time.UTC)
	store.ownerNow = func() time.Time { return fixed }
	first := mustSaveOwnerProfile(t, store, app.OwnerProfile{ID: "owner-clock", DisplayName: "First"})
	store.ownerNow = func() time.Time { return fixed.Add(-time.Hour) }
	second := mustSaveOwnerProfile(t, store, app.OwnerProfile{ID: first.ID, DisplayName: "Second"})
	if !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("backward clock reused timestamp: first=%s second=%s", first.UpdatedAt, second.UpdatedAt)
	}

	legacyCreatedAt := time.Date(2025, 1, 2, 3, 4, 5, 987654321, time.UTC)
	store.mu.Lock()
	legacy := app.OwnerProfile{
		ID: "owner-legacy-time", DisplayName: "Legacy", Preferences: map[string]string{},
		CreatedAt: legacyCreatedAt, UpdatedAt: legacyCreatedAt,
	}
	store.ownerProfiles[legacy.ID] = legacy
	store.ownerWriteHighWater[legacy.ID] = legacy.UpdatedAt
	store.mu.Unlock()
	updated := mustSaveOwnerProfile(t, store, app.OwnerProfile{ID: legacy.ID, DisplayName: "Updated"})
	if updated.CreatedAt != legacyCreatedAt {
		t.Fatalf("legacy CreatedAt changed: got %s want %s", updated.CreatedAt, legacyCreatedAt)
	}
	if !OwnerProfilesEqual(app.OwnerProfile{Preferences: nil}, app.OwnerProfile{Preferences: map[string]string{}}) {
		t.Fatal("nil and empty preferences should compare as the same persisted map")
	}
}

func TestReconcileOwnerProfileWriteRequiresExactCandidate(t *testing.T) {
	repository := NewMemoryStore()
	persisted := mustSaveOwnerProfile(t, repository, app.OwnerProfile{ID: "owner-reconcile", DisplayName: "Persisted"})
	unknown := storeError(context.Background(), OperationOwnerProfileSave, StoreErrorUnknownOutcome, errors.New("commit uncertain"))
	if got, err := ReconcileOwnerProfileWrite(context.Background(), repository, persisted, unknown); err != nil || !OwnerProfilesEqual(got, persisted) {
		t.Fatalf("exact reconciliation = %#v err=%v", got, err)
	}
	mismatch := cloneOwnerProfile(persisted)
	mismatch.DisplayName = "Different"
	if got, err := ReconcileOwnerProfileWrite(context.Background(), repository, mismatch, unknown); !reflect.ValueOf(got).IsZero() || !errors.Is(err, unknown) {
		t.Fatalf("mismatch reconciliation = %#v err=%v", got, err)
	}
	if got, err := ReconcileOwnerProfileWrite(context.Background(), repository, app.OwnerProfile{}, unknown); !reflect.ValueOf(got).IsZero() || !errors.Is(err, unknown) {
		t.Fatalf("zero candidate reconciliation = %#v err=%v", got, err)
	}
}
