// Package channel holds the dispatch flow shared by the external chat
// channels (Telegram, WeChat): the chat-to-conversation link, inbound
// admission and dedupe, inbound and outbound message records, approval
// replies and the hand-off of workflow results. Each channel keeps only its
// platform protocol and plugs in through Profile and ApprovalReplies.
package channel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connectorruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Repository is the store surface the shared dispatch flow needs.
type Repository interface {
	store.SessionRepository
	store.ConnectorRepository
	store.RunRepository
	store.ApprovalRepository
	store.DeliveryRecordRepository
	store.ExternalChatRepository
	store.MCPRepository
}

// Profile describes one channel and the per-channel choices of the shared
// flow. Every field states a behavior that differs between channels.
type Profile struct {
	// Channel names the channel on agent sessions and message records.
	Channel string
	// Name prefixes errors meant for logs ("telegram", "weixin").
	Name string
	// ConversationTitle titles the agent sessions created for a chat.
	ConversationTitle string
	// RefreshChat resolves the owner before every lookup and updates an
	// existing chat's owner, workspace, context token, provider cursor and
	// authorization from the inbound message. Without it an existing chat is
	// returned unchanged and the owner is resolved only for a new chat.
	RefreshChat bool
	// AuthorizeRedeliveries advances a redelivered receive record (one that
	// Begin reports as not fresh) to "authorized" as well, because the
	// channel retries redelivered messages whose reply failed.
	AuthorizeRedeliveries bool
	// OutboundErrorText renders a send failure on the outbound record.
	OutboundErrorText func(error) string
}

// Dispatcher is the channel-neutral part of a channel dispatcher. It is a
// value so a channel's With* copies carry their own configuration.
type Dispatcher struct {
	store     Repository
	profile   Profile
	approvals *approval.Service
	results   connectorruntime.ResultDeliverer
}

// New builds the shared dispatcher. Dispatchers built outside the gateway
// (tests, tools) get their own approval service; the gateway shares one
// through WithApprovals.
func New(st Repository, runtime connectorruntime.AgentRuntime, profile Profile) Dispatcher {
	if profile.OutboundErrorText == nil {
		profile.OutboundErrorText = func(err error) string { return err.Error() }
	}
	d := Dispatcher{store: st, profile: profile}
	if runtime != nil {
		d.approvals = approval.NewService(st, runtime)
	}
	return d
}

// WithApprovals shares the gateway's approval service so the channel applies
// the same decision rules under the same per-approval lock as every entry.
func (d Dispatcher) WithApprovals(service *approval.Service) Dispatcher {
	d.approvals = service
	return d
}

func (d Dispatcher) WithResultDeliverer(deliverer connectorruntime.ResultDeliverer) Dispatcher {
	d.results = deliverer
	return d
}

// Approvals returns the approval service or an error when none is wired.
func (d Dispatcher) Approvals() (*approval.Service, error) {
	if d.approvals == nil {
		return nil, fmt.Errorf("%s approval service is unavailable", d.profile.Name)
	}
	return d.approvals, nil
}

// DeliverWorkflowResult hands a produced workflow result to the delivery layer.
func (d Dispatcher) DeliverWorkflowResult(ctx context.Context, result app.WorkflowResult) error {
	if d.results == nil {
		return fmt.Errorf("%s workflow result delivery is unavailable", d.profile.Name)
	}
	_, err := d.results.DeliverWorkflowResult(ctx, result)
	return err
}

// DeliverAgentResult converts an agent result for the source route and
// delivers it.
func (d Dispatcher) DeliverAgentResult(ctx context.Context, result agent.Result, ingress app.MessageIngressContext) error {
	if d.results == nil {
		return fmt.Errorf("%s workflow result delivery is unavailable", d.profile.Name)
	}
	workflowResult, err := connectorruntime.WorkflowResultFromAgentResult(result, ingress)
	if err != nil {
		return err
	}
	return d.DeliverWorkflowResult(ctx, workflowResult)
}

// Ingress describes a message received on chat: it came from a third-party
// device endpoint, acts for the chat's owner within the binding's scopes, and
// returns to its source.
func Ingress(binding app.NotificationBinding, chat app.ExternalChatSession, nativeMessageID, nativeThreadRef string) app.MessageIngressContext {
	ownerID := firstNonEmpty(chat.OwnerID, binding.OwnerID, app.DefaultOwnerID)
	endpointID := app.EndpointID(chat.ID)
	return app.MessageIngressContext{
		Source: app.MessageSourceContext{
			Kind: app.MessageSourceThirdPartyDevice, Adapter: strings.ToLower(strings.TrimSpace(binding.Channel)),
			EndpointID: endpointID, NativeMessageID: nativeMessageID, NativeThreadRef: nativeThreadRef,
		},
		OwnerID: ownerID, Authorization: app.MessageAuthorization{PrincipalID: ownerID, Scope: app.EffectiveMessagingBindingScopes(binding.Scopes)},
		ReturnRoute: app.ReturnRoute{Mode: app.ReturnToSource, SourceEndpointID: endpointID, SourceAdmitted: true},
	}
}

// StableID derives a deterministic record ID from parts, so a redelivered
// message maps onto the records of its first delivery.
func StableID(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + "_" + hex.EncodeToString(sum[:])[:32]
}

// StoreStepError marks a failure of one store inside a multi-step shared
// operation, so each channel can map it onto its own error.
type StoreStepError struct {
	Store StoreKind
	Err   error
}

type StoreKind string

const (
	ReceiveStore      StoreKind = "receive"
	ExternalChatStore StoreKind = "external_chat"
)

func (e *StoreStepError) Error() string { return string(e.Store) + " store: " + e.Err.Error() }
func (e *StoreStepError) Unwrap() error { return e.Err }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
