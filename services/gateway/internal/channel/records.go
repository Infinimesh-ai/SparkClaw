package channel

import (
	"context"
	"errors"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
)

// Admission is an inbound message admitted on a chat: its receive record and
// the inbound record a previous delivery of the same message left, if any.
type Admission struct {
	Receive app.MessageReceiveRecord
	// Existing is the inbound record of an earlier delivery; Seen reports
	// whether there is one.
	Existing app.ExternalChatMessage
	Seen     bool
}

// Receives returns the receive lifecycle the dispatcher advances.
func (d Dispatcher) Receives() messagecontrol.ReceiveLifecycle {
	return messagecontrol.NewReceiveLifecycle(d.store)
}

// Admit opens (or reuses) the receive record of an inbound message on chat
// and looks up the inbound record of an earlier delivery. A receive record
// the channel already opened (receive.ID set) is used as is. Store failures
// are *StoreStepError; an endpoint failure is returned unchanged.
func (d Dispatcher) Admit(ctx context.Context, chat app.ExternalChatSession, externalID string, receive app.MessageReceiveRecord) (Admission, error) {
	if receive.ID == "" {
		// Inbound work was admitted by the running connector; resolving its
		// own source endpoint must not re-check the enable gate (a disable
		// mid-drain would otherwise strand the admitted message).
		endpoint, err := messagecontrol.NewEndpointRegistry(d.store).GetAdmittedSource(ctx, app.EndpointID(chat.ID))
		if err != nil {
			return Admission{}, err
		}
		receives := d.Receives()
		var fresh bool
		receive, fresh, err = receives.Begin(ctx, endpoint, externalID)
		if err != nil {
			return Admission{}, &StoreStepError{Store: ReceiveStore, Err: err}
		}
		if fresh || d.profile.AuthorizeRedeliveries {
			receive, err = receives.Advance(ctx, receive, "authorized", "", "")
			if err != nil {
				return Admission{}, &StoreStepError{Store: ReceiveStore, Err: err}
			}
		}
	}
	existing, ok, err := d.store.FindExternalChatMessageByExternalID(ctx, chat.ID, externalID)
	if err != nil {
		return Admission{}, &StoreStepError{Store: ExternalChatStore, Err: err}
	}
	return Admission{Receive: receive, Existing: existing, Seen: ok}, nil
}

// Record is one message record on a chat.
type Record struct {
	// ID is the record ID; empty lets the store assign one.
	ID           string
	ExternalID   string
	Content      string
	ContextToken string
	RunID        string
	Status       string
	CreatedAt    time.Time
}

// SaveInbound saves a user message received on chat.
func (d Dispatcher) SaveInbound(ctx context.Context, chat app.ExternalChatSession, bindingID string, record Record) (app.ExternalChatMessage, error) {
	return d.store.SaveExternalChatMessage(ctx, app.ExternalChatMessage{
		ID:                record.ID,
		ChatSessionID:     chat.ID,
		BindingID:         bindingID,
		Channel:           d.profile.Channel,
		Direction:         "inbound",
		Role:              "user",
		ExternalMessageID: record.ExternalID,
		Content:           record.Content,
		ContextToken:      record.ContextToken,
		LinkedRunID:       record.RunID,
		Status:            record.Status,
		CreatedAt:         record.CreatedAt,
	})
}

// RecordOutbound saves the outcome of one reply sent on chat. A send failure
// marks the record failed; otherwise record.Status (default "sent") is kept.
// It returns the send failure joined with any store failure.
func (d Dispatcher) RecordOutbound(ctx context.Context, chat app.ExternalChatSession, bindingID string, record Record, sendErr error) error {
	status, errorText := record.Status, ""
	if status == "" {
		status = "sent"
	}
	if sendErr != nil {
		status, errorText = "failed", d.profile.OutboundErrorText(sendErr)
	}
	_, persistErr := d.store.SaveExternalChatMessage(ctx, app.ExternalChatMessage{
		ID:                record.ID,
		ChatSessionID:     chat.ID,
		BindingID:         bindingID,
		Channel:           d.profile.Channel,
		Direction:         "outbound",
		Role:              "assistant",
		ExternalMessageID: record.ExternalID,
		Content:           record.Content,
		ContextToken:      record.ContextToken,
		LinkedRunID:       record.RunID,
		Status:            status,
		Error:             errorText,
	})
	return errors.Join(sendErr, persistErr)
}

// OutboundSent reports whether the outbound record externalID on chat was
// already sent, so a resend skips it.
func (d Dispatcher) OutboundSent(ctx context.Context, chat app.ExternalChatSession, externalID string) (bool, error) {
	existing, ok, err := d.store.FindExternalChatMessageByExternalID(ctx, chat.ID, externalID)
	if err != nil {
		return false, err
	}
	return ok && existing.Status == "sent", nil
}

// UnsentOutbound returns the first outbound record of runID on chat (among
// the latest 100 messages) that was not sent.
func (d Dispatcher) UnsentOutbound(ctx context.Context, chat app.ExternalChatSession, runID string) (app.ExternalChatMessage, bool, error) {
	messages, err := d.store.ListExternalChatMessages(ctx, chat.ID, 100)
	if err != nil {
		return app.ExternalChatMessage{}, false, err
	}
	for _, message := range messages {
		if message.Direction != "outbound" || message.LinkedRunID != runID || message.Status == "sent" {
			continue
		}
		return message, true, nil
	}
	return app.ExternalChatMessage{}, false, nil
}
