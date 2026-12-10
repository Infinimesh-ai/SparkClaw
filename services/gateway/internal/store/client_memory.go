package store

import (
	"context"
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (s *MemoryStore) GetClient(ctx context.Context, id string) (app.Client, bool, error) {
	ctx, cancel := operationContext(ctx, OperationClientGet, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationClientGet, ctx); err != nil {
		return app.Client{}, false, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return app.Client{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := operationContextError(OperationClientGet, ctx); err != nil {
		return app.Client{}, false, err
	}
	client, ok := s.clients[id]
	if !ok {
		return app.Client{}, false, nil
	}
	if err := validatePersistedClient(client); err != nil {
		return app.Client{}, false, storeError(ctx, OperationClientGet, StoreErrorCorrupt, err)
	}
	return cloneClient(client), true, nil
}

func (s *MemoryStore) RegisterClient(ctx context.Context, client app.Client) (app.Client, error) {
	ctx, cancel := operationContext(ctx, OperationClientRegister, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationClientRegister, ctx); err != nil {
		return app.Client{}, err
	}
	client, err := normalizeRegisterClient(client)
	if err != nil {
		return app.Client{}, storeError(ctx, OperationClientRegister, StoreErrorInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := operationContextError(OperationClientRegister, ctx); err != nil {
		return app.Client{}, err
	}
	if existing, exists := s.clients[client.ID]; exists {
		if err := validatePersistedClient(existing); err != nil {
			return app.Client{}, storeError(ctx, OperationClientRegister, StoreErrorCorrupt, err)
		}
		if existing.RevokedAt == nil && sameClientRegistration(existing, client) {
			return cloneClient(existing), nil
		}
		return app.Client{}, storeError(ctx, OperationClientRegister, StoreErrorConflict, errors.New("client identity already exists"))
	}
	for _, existing := range s.clients {
		if strings.TrimSpace(existing.TokenHash) != "" && existing.TokenHash == client.TokenHash {
			return app.Client{}, storeError(ctx, OperationClientRegister, StoreErrorConflict, errors.New("client token hash already exists"))
		}
	}
	createdAt := nextRepositoryTime(s.clientNow(), s.clientWriteHighWater[client.ID])
	client.CreatedAt = createdAt
	s.clientWriteHighWater[client.ID] = createdAt
	s.clients[client.ID] = cloneClient(client)
	s.appendAuditLockedAt(createdAt, "client.saved", "", "", "gateway", client.Name, map[string]any{"client_id": client.ID})
	s.appendEventLockedAt(createdAt, "client.saved", "", "", cloneClient(client))
	return cloneClient(client), nil
}

func (s *MemoryStore) RevokeClient(ctx context.Context, id string) (app.Client, error) {
	ctx, cancel := operationContext(ctx, OperationClientRevoke, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationClientRevoke, ctx); err != nil {
		return app.Client{}, err
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := operationContextError(OperationClientRevoke, ctx); err != nil {
		return app.Client{}, err
	}
	client, ok := s.clients[id]
	if !ok {
		return app.Client{}, storeError(ctx, OperationClientRevoke, StoreErrorNotFound, errors.New("client not found"))
	}
	if err := validatePersistedClient(client); err != nil {
		return app.Client{}, storeError(ctx, OperationClientRevoke, StoreErrorCorrupt, err)
	}
	if client.DeletedAt != nil {
		return cloneClient(client), nil
	}
	now := nextRepositoryTime(s.clientNow(), s.clientWriteHighWater[id], client.CreatedAt, timePointerValue(client.LastSeenAt), timePointerValue(client.RevokedAt))
	client.RevokedAt = &now
	s.clientWriteHighWater[id] = now
	s.clients[id] = cloneClient(client)
	s.appendAuditLockedAt(now, "client.revoked", "", "", "owner", client.Name, map[string]any{"client_id": client.ID})
	s.appendEventLockedAt(now, "client.revoked", "", "", cloneClient(client))
	return cloneClient(client), nil
}

func (s *MemoryStore) FindClientByTokenHash(ctx context.Context, tokenHash string) (app.Client, bool, error) {
	ctx, cancel := operationContext(ctx, OperationClientFindTokenHash, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationClientFindTokenHash, ctx); err != nil {
		return app.Client{}, false, err
	}
	tokenHash = strings.TrimSpace(tokenHash)
	if tokenHash == "" {
		return app.Client{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := operationContextError(OperationClientFindTokenHash, ctx); err != nil {
		return app.Client{}, false, err
	}
	for _, client := range s.clients {
		if client.TokenHash != tokenHash {
			continue
		}
		if err := validatePersistedClient(client); err != nil {
			return app.Client{}, false, storeError(ctx, OperationClientFindTokenHash, StoreErrorCorrupt, err)
		}
		if client.RevokedAt == nil {
			return cloneClient(client), true, nil
		}
	}
	return app.Client{}, false, nil
}

func (s *MemoryStore) TouchClient(ctx context.Context, id string) (app.Client, bool, error) {
	ctx, cancel := operationContext(ctx, OperationClientTouch, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationClientTouch, ctx); err != nil {
		return app.Client{}, false, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return app.Client{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := operationContextError(OperationClientTouch, ctx); err != nil {
		return app.Client{}, false, err
	}
	client, ok := s.clients[id]
	if !ok {
		return app.Client{}, false, nil
	}
	if err := validatePersistedClient(client); err != nil {
		return app.Client{}, false, storeError(ctx, OperationClientTouch, StoreErrorCorrupt, err)
	}
	if client.RevokedAt != nil {
		return app.Client{}, false, nil
	}
	now := nextRepositoryTime(s.clientNow(), s.clientWriteHighWater[id], client.CreatedAt, timePointerValue(client.LastSeenAt))
	client.LastSeenAt = &now
	s.clientWriteHighWater[id] = now
	s.clients[id] = cloneClient(client)
	return cloneClient(client), true, nil
}
