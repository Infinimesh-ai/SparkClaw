package emailautomation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
)

// MCPObserverTransport implements the mail observer transport over the
// userscripts' GM.mcp reports (design §8). Reports are not durable: every
// registration, new document, gap, drop or degraded signal becomes
// resync_required, and correctness comes from the normal reconcile.
type MCPObserverTransport struct {
	runner *MCPRunner

	mu       sync.Mutex
	epoch    string
	sequence int64
	watches  map[string]*mcpWatch
	pending  []browsercontrol.MailObserverEvent
}

type mcpWatch struct {
	binding    browsercontrol.MailObserverBinding
	target     mailScriptTarget
	observerID string
	afterSeq   int64
	dropped    int64
	document   string
	sequence   int64
	state      string
}

const mcpObserverLease = 60 * time.Second

func NewMCPObserverTransport(runner *MCPRunner) *MCPObserverTransport {
	return &MCPObserverTransport{runner: runner, watches: map[string]*mcpWatch{}}
}

func (t *MCPObserverTransport) generation(ctx context.Context) (int64, error) {
	return t.runner.credentialGeneration(ctx, 0)
}

func (t *MCPObserverTransport) lease(generation int64) browsercontrol.MailObserverLease {
	lease := browsercontrol.MailObserverLease{SchemaVersion: 1, Epoch: t.epoch, CredentialGeneration: generation, LeaseMS: mcpObserverLease.Milliseconds(), Watches: []browsercontrol.MailObserverWatch{}}
	for _, watch := range t.watches {
		lease.Watches = append(lease.Watches, browsercontrol.MailObserverWatch{Provider: watch.binding.Provider, MailboxID: watch.binding.MailboxID,
			BindingGeneration: watch.binding.BindingGeneration, WatchEpoch: watch.document, State: watch.state, Sequence: t.sequence})
	}
	slices.SortFunc(lease.Watches, func(a, b browsercontrol.MailObserverWatch) int {
		if a.MailboxID < b.MailboxID {
			return -1
		}
		if a.MailboxID > b.MailboxID {
			return 1
		}
		return 0
	})
	return lease
}

func (t *MCPObserverTransport) emit(watch *mcpWatch, generation int64, kind, reason, state string, targets []browsercontrol.MailObserverTarget) {
	t.sequence++
	t.pending = append(t.pending, browsercontrol.MailObserverEvent{Epoch: t.epoch, Sequence: t.sequence, Provider: watch.binding.Provider, OwnerScope: watch.binding.OwnerScope,
		MailboxID: watch.binding.MailboxID, BindingGeneration: watch.binding.BindingGeneration, CredentialGeneration: generation, WatchEpoch: watch.document,
		Kind: kind, Reason: reason, State: state, ObservedAt: time.Now().UTC(), Targets: targets})
	if len(t.pending) > 64 {
		// The Store sees the sequence gap of a dropped event as a resync.
		t.pending = t.pending[len(t.pending)-64:]
	}
}

func watchKey(binding browsercontrol.MailObserverBinding) string {
	return binding.Provider + "\x00" + binding.MailboxID
}

// ReconcileMailObservers starts or confirms one page observer per binding.
// A new credential generation starts a new epoch.
func (t *MCPObserverTransport) ReconcileMailObservers(ctx context.Context, bindings []browsercontrol.MailObserverBinding) (browsercontrol.MailObserverLease, error) {
	generation, err := t.generation(ctx)
	if err != nil {
		return browsercontrol.MailObserverLease{}, err
	}
	t.mu.Lock()
	if t.epoch == "" {
		t.epoch = "mcp_" + randomHex(16)
	}
	wanted := map[string]browsercontrol.MailObserverBinding{}
	for _, binding := range bindings {
		wanted[watchKey(binding)] = binding
	}
	for key, watch := range t.watches {
		if binding, ok := wanted[key]; !ok || binding != watch.binding {
			delete(t.watches, key)
		}
	}
	missing := []browsercontrol.MailObserverBinding{}
	for key, binding := range wanted {
		if watch := t.watches[key]; watch == nil || watch.state != "watching" {
			missing = append(missing, binding)
		}
	}
	t.mu.Unlock()
	for _, binding := range missing {
		watch, err := t.start(ctx, binding)
		t.mu.Lock()
		if err != nil {
			placeholder := &mcpWatch{binding: binding, state: "degraded"}
			t.watches[watchKey(binding)] = placeholder
			t.mu.Unlock()
			continue
		}
		t.watches[watchKey(binding)] = watch
		t.emit(watch, generation, "resync_required", "registration", "watching", nil)
		t.mu.Unlock()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lease(generation), nil
}

func (t *MCPObserverTransport) start(ctx context.Context, binding browsercontrol.MailObserverBinding) (*mcpWatch, error) {
	provider, ok := DefaultRegistry().Get(binding.Provider)
	if !ok {
		return nil, errors.New("observer provider is not registered")
	}
	observerID := t.epoch + "." + hashHex(binding.MailboxID)[:16]
	params := map[string]any{"schema_version": 1, "operation": "observe", "invocation_id": randomCallID("observe"), "provider": binding.Provider,
		"account": app.EmailAccountDefault, "account_address": binding.AccountAddress, "observer_id": observerID}
	raw, target, err := t.runner.read(ctx, provider, provider.Observe, "observe", randomCallID("observe"), params)
	if err != nil {
		return nil, err
	}
	var output struct {
		SchemaVersion int    `json:"schema_version"`
		Status        string `json:"status"`
		Provider      string `json:"provider"`
		Document      string `json:"document"`
		Sequence      int64  `json:"sequence"`
	}
	if decodeStrictJSON(raw, &output) != nil || output.SchemaVersion != 1 || output.Status != "watching" || output.Provider != binding.Provider || output.Document == "" || len(output.Document) > 64 || target == nil {
		return nil, errors.New("observe handler returned an invalid result")
	}
	// Start after the reports already retained for this tab; older ones belong
	// to an earlier registration.
	page, err := t.runner.host.Reports(ctx, *target, 0)
	if err != nil {
		return nil, err
	}
	return &mcpWatch{binding: binding, target: *target, observerID: observerID, afterSeq: page.NextSeq, dropped: page.Dropped,
		document: output.Document, sequence: output.Sequence, state: "watching"}, nil
}

type mcpObservation struct {
	ObserverID string                              `json:"observer_id"`
	Document   string                              `json:"document"`
	Sequence   int64                               `json:"sequence"`
	Kind       string                              `json:"kind"`
	AccountOK  *bool                               `json:"account_ok"`
	Reason     string                              `json:"reason"`
	Targets    []browsercontrol.MailObserverTarget `json:"targets"`
}

var mcpObserverChangeReasons = []string{"qq_inbound_envelope", "gmail_topic_invalidation", "outlook_delivery_change"}

// PollMailObservers returns pending events, or reads reports until one
// arrives or about 25 s pass.
func (t *MCPObserverTransport) PollMailObservers(ctx context.Context, lease browsercontrol.MailObserverLease) (browsercontrol.MailObserverBatch, error) {
	deadline := time.Now().Add(25 * time.Second)
	for {
		t.mu.Lock()
		if lease.Epoch != t.epoch {
			t.mu.Unlock()
			return browsercontrol.MailObserverBatch{}, errors.New("observer lease epoch changed")
		}
		if len(t.pending) > 0 || time.Now().After(deadline) {
			batch := browsercontrol.MailObserverBatch{SchemaVersion: 1, Epoch: t.epoch, Events: append([]browsercontrol.MailObserverEvent{}, t.pending...)}
			t.mu.Unlock()
			return batch, nil
		}
		watches := make([]*mcpWatch, 0, len(t.watches))
		for _, watch := range t.watches {
			if watch.state == "watching" {
				watches = append(watches, watch)
			}
		}
		t.mu.Unlock()
		for _, watch := range watches {
			if err := t.drain(ctx, watch, lease.CredentialGeneration); err != nil {
				return browsercontrol.MailObserverBatch{}, err
			}
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return browsercontrol.MailObserverBatch{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func (t *MCPObserverTransport) drain(ctx context.Context, watch *mcpWatch, generation int64) error {
	page, err := t.runner.host.Reports(ctx, watch.target, watch.afterSeq)
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		// The tab, grant or connection is gone: degrade so the next
		// reconcile starts a new observer.
		watch.state = "degraded"
		t.emit(watch, generation, "resync_required", "observer_degraded", "degraded", nil)
		return nil
	}
	if page.Dropped > watch.dropped {
		watch.dropped = page.Dropped
		t.emit(watch, generation, "resync_required", "buffer_overflow", "watching", nil)
	}
	if page.NextSeq > watch.afterSeq {
		watch.afterSeq = page.NextSeq
	}
	for _, entry := range page.Entries {
		if entry.Kind != "report" || entry.CallID != "" || entry.ScriptID != watch.target.ScriptID || entry.Error != "" {
			continue
		}
		var value mcpObservation
		if json.Unmarshal(entry.Value, &value) != nil || value.ObserverID != watch.observerID || value.Document == "" || len(value.Document) > 64 || value.Sequence < 1 {
			continue
		}
		if value.Document != watch.document {
			watch.document, watch.sequence = value.Document, value.Sequence
			t.emit(watch, generation, "resync_required", "document_replaced", "watching", nil)
			continue
		}
		if value.Sequence <= watch.sequence {
			continue
		}
		if value.Sequence != watch.sequence+1 {
			t.emit(watch, generation, "resync_required", "sequence_gap", "watching", nil)
		}
		watch.sequence = value.Sequence
		if value.AccountOK != nil && !*value.AccountOK {
			watch.state = "degraded"
			t.emit(watch, generation, "watch_state", "account_unverified", "degraded", nil)
			return nil
		}
		switch value.Kind {
		case "degraded":
			t.emit(watch, generation, "resync_required", "observer_degraded", "watching", nil)
		case "mailbox_changed":
			if slices.Contains(mcpObserverChangeReasons, value.Reason) {
				targets := value.Targets
				if !validObserverTargets(targets) {
					targets = nil
				}
				t.emit(watch, generation, "mailbox_changed", value.Reason, "watching", targets)
			}
		}
	}
	return nil
}

func validObserverTargets(targets []browsercontrol.MailObserverTarget) bool {
	if len(targets) > 16 {
		return false
	}
	for _, target := range targets {
		if target.ProviderMessageID == "" && target.ProviderItemID == "" || len(target.ProviderMessageID) > 512 || len(target.ProviderItemID) > 512 {
			return false
		}
		if target.ProviderMessageID != "" && !mailLocatorPattern.MatchString(target.ProviderMessageID) || target.ProviderItemID != "" && !mailLocatorPattern.MatchString(target.ProviderItemID) {
			return false
		}
		if target.ReceivedAt != nil && target.ReceivedAt.IsZero() {
			return false
		}
	}
	return true
}

// AckMailObservers drops events up to sequence.
func (t *MCPObserverTransport) AckMailObservers(_ context.Context, lease browsercontrol.MailObserverLease, sequence int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if lease.Epoch != t.epoch {
		return errors.New("observer lease epoch changed")
	}
	kept := t.pending[:0]
	for _, event := range t.pending {
		if event.Sequence > sequence {
			kept = append(kept, event)
		}
	}
	t.pending = kept
	return nil
}
