package channel

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Owner is the owner profile a chat's conversations belong to.
type Owner struct {
	ID            string
	WorkspaceRoot string
}

// ChatSpec identifies an external chat and carries the values a new chat
// record is created with.
type ChatSpec struct {
	Binding          app.NotificationBinding
	ExternalUserID   string
	ExternalChatID   string
	ExternalThreadID string
	DisplayName      string
	ProviderCursor   string
	ContextToken     string
	// Owner resolves the owner profile; see Profile.RefreshChat for when.
	Owner func(context.Context) (Owner, error)
}

// EnsureChat returns the chat record for spec, creating it with a fresh agent
// conversation when the chat is new.
func (d Dispatcher) EnsureChat(ctx context.Context, spec ChatSpec) (app.ExternalChatSession, error) {
	var owner Owner
	var err error
	if d.profile.RefreshChat {
		if owner, err = spec.Owner(ctx); err != nil {
			return app.ExternalChatSession{}, err
		}
	}
	existing, ok, err := d.store.FindExternalChatSession(ctx, spec.Binding.ID, spec.ExternalChatID, spec.ExternalThreadID)
	if err != nil {
		return app.ExternalChatSession{}, err
	}
	if ok {
		if !d.profile.RefreshChat {
			return existing, nil
		}
		if refreshed, changed := refreshChat(existing, owner, spec); changed {
			return d.store.SaveExternalChatSession(ctx, refreshed)
		}
		return existing, nil
	}
	if !d.profile.RefreshChat {
		if owner, err = spec.Owner(ctx); err != nil {
			return app.ExternalChatSession{}, err
		}
	}
	session, err := d.store.CreateSessionWithScope(ctx, d.profile.ConversationTitle, owner.ID, owner.WorkspaceRoot, d.profile.Channel, true)
	if err != nil {
		return app.ExternalChatSession{}, err
	}
	return d.store.SaveExternalChatSession(ctx, app.ExternalChatSession{
		OwnerID:           owner.ID,
		AuthorizedOwnerID: spec.Binding.OwnerID,
		AuthorizedActorID: spec.Binding.ActorID,
		WorkspaceRoot:     owner.WorkspaceRoot,
		BindingID:         spec.Binding.ID,
		Channel:           d.profile.Channel,
		Provider:          spec.Binding.Provider,
		ExternalUserID:    spec.ExternalUserID,
		ExternalChatID:    spec.ExternalChatID,
		ExternalThreadID:  spec.ExternalThreadID,
		DisplayName:       spec.DisplayName,
		LinkedSessionID:   session.ID,
		Status:            "active",
		ProviderCursor:    spec.ProviderCursor,
		LastContextToken:  spec.ContextToken,
	})
}

func refreshChat(chat app.ExternalChatSession, owner Owner, spec ChatSpec) (app.ExternalChatSession, bool) {
	changed := false
	if chat.OwnerID != owner.ID && owner.ID != "" {
		chat.OwnerID = owner.ID
		changed = true
	}
	if chat.WorkspaceRoot != owner.WorkspaceRoot && owner.WorkspaceRoot != "" {
		chat.WorkspaceRoot = owner.WorkspaceRoot
		changed = true
	}
	if spec.ContextToken != "" && chat.LastContextToken != spec.ContextToken {
		chat.LastContextToken = spec.ContextToken
		changed = true
	}
	if spec.ProviderCursor != "" && chat.ProviderCursor != spec.ProviderCursor {
		chat.ProviderCursor = spec.ProviderCursor
		changed = true
	}
	if chat.AuthorizedOwnerID != spec.Binding.OwnerID || chat.AuthorizedActorID != spec.Binding.ActorID {
		chat.AuthorizedOwnerID = spec.Binding.OwnerID
		chat.AuthorizedActorID = spec.Binding.ActorID
		changed = true
	}
	return chat, changed
}

// ResetConversation links chat to a fresh agent conversation under the
// binding's current authorization. A non-empty contextToken also becomes the
// chat's last context token. A failure to save the chat is a *StoreStepError.
func (d Dispatcher) ResetConversation(ctx context.Context, chat app.ExternalChatSession, binding app.NotificationBinding, contextToken string) (app.ExternalChatSession, error) {
	session, err := d.store.CreateSessionWithScope(ctx, d.profile.ConversationTitle, chat.OwnerID, chat.WorkspaceRoot, d.profile.Channel, true)
	if err != nil {
		return app.ExternalChatSession{}, err
	}
	chat.LinkedSessionID = session.ID
	chat.Status = "active"
	chat.AuthorizedOwnerID = binding.OwnerID
	chat.AuthorizedActorID = binding.ActorID
	if contextToken != "" {
		chat.LastContextToken = contextToken
	}
	saved, err := d.store.SaveExternalChatSession(ctx, chat)
	if err != nil {
		return app.ExternalChatSession{}, &StoreStepError{Store: ExternalChatStore, Err: err}
	}
	return saved, nil
}
