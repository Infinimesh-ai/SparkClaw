package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func cloneTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneClient(client app.Client) app.Client {
	client.LastSeenAt = cloneTimePointer(client.LastSeenAt)
	client.RevokedAt = cloneTimePointer(client.RevokedAt)
	client.DeletedAt = cloneTimePointer(client.DeletedAt)
	return client
}

func cloneClientLifecycleEvent(event app.Event) app.Event {
	normalized, err := normalizeEventPayload(event)
	if err != nil {
		return event
	}
	return normalized
}

func normalizeRegisterClient(client app.Client) (app.Client, error) {
	client.ID = strings.TrimSpace(client.ID)
	client.OwnerID = strings.TrimSpace(client.OwnerID)
	client.ActorID = strings.TrimSpace(client.ActorID)
	client.Name = strings.TrimSpace(client.Name)
	client.TokenHash = strings.TrimSpace(client.TokenHash)
	if client.ID == "" {
		client.ID = app.NewID("client")
	}
	if client.OwnerID == "" {
		client.OwnerID = app.DefaultOwnerID
	}
	if client.ActorID == "" {
		client.ActorID = client.OwnerID
	}
	if client.Name == "" || client.TokenHash == "" || client.LastSeenAt != nil || client.RevokedAt != nil || client.DeletedAt != nil {
		return app.Client{}, errors.New("active client name and token hash are required and lifecycle fields must be empty")
	}
	client.CreatedAt = time.Time{}
	return client, nil
}

func sameClientRegistration(left, right app.Client) bool {
	return left.ID == right.ID && left.OwnerID == right.OwnerID && left.ActorID == right.ActorID &&
		left.Name == right.Name && left.TokenHash == right.TokenHash
}

func postgresTime(value time.Time) time.Time {
	return value.UTC().Truncate(time.Microsecond)
}

func nextRepositoryTime(now time.Time, highWater ...time.Time) time.Time {
	candidate := postgresTime(now)
	for _, previous := range highWater {
		if candidate.After(previous) {
			continue
		}
		candidate = previous.UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	}
	return candidate
}

func validatePersistedClient(client app.Client) error {
	if client.ID == "" || client.CreatedAt.IsZero() {
		return errors.New("client identity and creation time are required")
	}
	if client.LastSeenAt != nil && client.LastSeenAt.IsZero() {
		return errors.New("client last-seen time is zero")
	}
	if client.RevokedAt != nil && client.RevokedAt.IsZero() {
		return errors.New("client revoke time is zero")
	}
	if client.DeletedAt != nil && (client.DeletedAt.IsZero() || client.RevokedAt == nil || client.DeletedAt.Before(*client.RevokedAt) || client.Name != "" || client.LastSeenAt != nil) {
		return errors.New("deleted client must be a redacted revocation tombstone")
	}
	return nil
}

func normalizeAndValidatePersistedClients(clients map[string]app.Client) error {
	clientHashes := map[string]string{}
	for id, client := range clients {
		if id == "" || client.ID != id {
			return fmt.Errorf("client key %q does not match embedded ID %q", id, client.ID)
		}
		if strings.TrimSpace(client.OwnerID) == "" {
			client.OwnerID = app.DefaultOwnerID
		}
		if strings.TrimSpace(client.ActorID) == "" {
			client.ActorID = client.OwnerID
		}
		if err := validatePersistedClient(client); err != nil {
			return fmt.Errorf("client %q: %w", id, err)
		}
		hash := strings.TrimSpace(client.TokenHash)
		if hash != "" {
			if prior, ok := clientHashes[hash]; ok {
				return fmt.Errorf("clients %q and %q share a token hash", prior, id)
			}
			clientHashes[hash] = id
		}
		clients[id] = cloneClient(client)
	}
	return nil
}

func ClientsEqual(left, right app.Client) bool {
	return left.ID == right.ID && left.OwnerID == right.OwnerID && left.ActorID == right.ActorID &&
		left.Name == right.Name && left.TokenHash == right.TokenHash && left.CreatedAt.Equal(right.CreatedAt) &&
		timePointersEqual(left.LastSeenAt, right.LastSeenAt) && timePointersEqual(left.RevokedAt, right.RevokedAt) && timePointersEqual(left.DeletedAt, right.DeletedAt)
}

func timePointersEqual(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

func timePointerValue(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}
