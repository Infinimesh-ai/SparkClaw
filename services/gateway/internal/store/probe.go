package store

import (
	"context"
	"errors"
	"fmt"
)

func probeMemoryStore(store *MemoryStore) error {
	if store == nil {
		return errors.New("memory store is nil")
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.sessions == nil || store.ownerProfiles == nil || store.clients == nil ||
		store.emailRecords == nil || store.approvals == nil || store.auditEvents == nil || store.mcpBindings == nil {
		return errors.New("memory store maps are not initialized")
	}
	return nil
}

func probePostgresStore(ctx context.Context, store *PostgresStore) error {
	if store == nil || store.db == nil {
		return errors.New("postgres store is nil")
	}
	if err := store.db.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres store: %w", err)
	}
	migrations, err := loadPostgresMigrations()
	if err != nil {
		return err
	}
	applied, err := readPostgresAppliedMigrations(ctx, store.db, migrations)
	if err != nil {
		return err
	}
	if len(applied) != len(migrations) {
		return fmt.Errorf("postgres migration ledger has %d entries, want %d", len(applied), len(migrations))
	}
	return nil
}
