package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
)

// Ledger retention windows (docs/store.md, "Ledger retention"). The window of
// an idempotency ledger must exceed the longest period in which anything can
// still replay or reconcile against one of its rows; otherwise a pruned key
// would let a duplicate through. Each window below names that period.
const (
	// MessageReceiveRetention ages out message_receive_records by updated_at.
	// The ledger dedupes provider redelivery by (endpoint, native message ID).
	// Telegram keeps an unconfirmed update for at most 24 hours, and the
	// Telegram cursor is saved right after the inbox row, so a redelivery is
	// at most a day old; WeChat redelivers only messages after its stored
	// cursor while dispatch keeps failing, and external_chat_messages dedupes
	// those a second time. ReconcileMessageReceiveWrite reconciles in the same
	// call. 30 days is far beyond all of these.
	MessageReceiveRetention = 30 * 24 * time.Hour
	// ChannelInboxRetention ages out terminal channel_inbox_updates
	// (completed, canceled, failed) by updated_at. The row dedupes Telegram
	// update IDs, which Telegram redelivers for at most 24 hours. Pending,
	// processing and retry_wait rows are live work and are never pruned.
	ChannelInboxRetention = 7 * 24 * time.Hour
	// MessageDeliveryRetention ages out terminal message_delivery_records
	// (sent, partially_sent, failed) by updated_at. A caller may repeat an
	// idempotency key only while it retries one send, which ends within the
	// run that issued it. Rows whose outcome is unknown or still in flight
	// are kept: they are what reconciliation reads.
	MessageDeliveryRetention = 30 * 24 * time.Hour
	// MedicineReceiptRetention ages out medicine_operation_receipts by
	// created_at. The desktop keeps a pending medicine mutation across
	// restarts and reconciles it through medicine.operations.get on its next
	// sync; the tool path reconciles in the same call and its operation ID is
	// bound to one run. 90 days covers a desktop left off for a season, and
	// pruning also returns capacity under medicine.MaxReceipts.
	MedicineReceiptRetention = 90 * 24 * time.Hour
	// ISCPOnboardingRetention ages out iscp_onboardings by created_at. The
	// pairing service reconciles a pending onboarding in process and only
	// while its ticket is valid (at most 30 minutes).
	ISCPOnboardingRetention = 30 * 24 * time.Hour
	// PairingCodeRetention ages out pairing_codes by expires_at. A code lives
	// five minutes and the pairing coordinator reconciles it only until then.
	PairingCodeRetention = 7 * 24 * time.Hour
	// EvalRunRetention ages out eval_runs by completed_at (started_at for a
	// run that never completed). Evaluation runs are history only; nothing
	// reconciles against them.
	EvalRunRetention = 90 * 24 * time.Hour
)

// LedgerPruneResult counts the rows one PruneLedgers call removed per table.
type LedgerPruneResult struct {
	MessageReceives     int
	MessageDeliveries   int
	ChannelInboxUpdates int
	MedicineReceipts    int
	ISCPOnboardings     int
	PairingCodes        int
	EvalRuns            int
}

// Total is the number of rows removed across all tables.
func (r LedgerPruneResult) Total() int {
	return r.MessageReceives + r.MessageDeliveries + r.ChannelInboxUpdates + r.MedicineReceipts +
		r.ISCPOnboardings + r.PairingCodes + r.EvalRuns
}

// ledgerPruneCutoffs turns the retention windows into cutoffs at now.
type ledgerPruneCutoffs struct {
	messageReceive, channelInbox, messageDelivery, medicineReceipt, iscpOnboarding, pairingCode, evalRun time.Time
}

func newLedgerPruneCutoffs(now time.Time) ledgerPruneCutoffs {
	now = postgresTime(now.UTC())
	return ledgerPruneCutoffs{
		messageReceive:  now.Add(-MessageReceiveRetention),
		channelInbox:    now.Add(-ChannelInboxRetention),
		messageDelivery: now.Add(-MessageDeliveryRetention),
		medicineReceipt: now.Add(-MedicineReceiptRetention),
		iscpOnboarding:  now.Add(-ISCPOnboardingRetention),
		pairingCode:     now.Add(-PairingCodeRetention),
		evalRun:         now.Add(-EvalRunRetention),
	}
}

const defaultLedgerPruneLimit = 1000

func normalizeLedgerPruneLimit(limit int) int {
	if limit <= 0 {
		return defaultLedgerPruneLimit
	}
	return limit
}

// channelInboxTerminalStatuses are the Telegram inbox states no worker reads
// again; every other state is live work.
var channelInboxTerminalStatuses = []string{"completed", "canceled", "failed"}

// messageDeliveryTerminalStatuses are the delivery states whose outcome is
// known; draft, in-flight and outcome_unknown rows are kept.
var messageDeliveryTerminalStatuses = []string{
	string(app.DeliverySucceeded), string(app.DeliveryPartiallySent), string(app.DeliveryFailed),
}

// oldestKeys returns up to limit keys whose time is before cutoff, oldest
// first, so a bounded sweep always removes the oldest rows.
func oldestKeys[T any](rows map[string]T, limit int, expired func(T) (time.Time, bool)) []string {
	type aged struct {
		key string
		at  time.Time
	}
	candidates := []aged{}
	for key, row := range rows {
		if at, ok := expired(row); ok {
			candidates = append(candidates, aged{key: key, at: at})
		}
	}
	slices.SortFunc(candidates, func(a, b aged) int {
		if order := a.at.Compare(b.at); order != 0 {
			return order
		}
		return strings.Compare(a.key, b.key)
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	keys := make([]string, len(candidates))
	for index, candidate := range candidates {
		keys[index] = candidate.key
	}
	return keys
}

func (s *MemoryStore) PruneLedgers(ctx context.Context, now time.Time, limit int) (LedgerPruneResult, error) {
	ctx, cancel := operationContext(ctx, OperationLedgerPrune, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationLedgerPrune, ctx); err != nil {
		return LedgerPruneResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := operationContextError(OperationLedgerPrune, ctx); err != nil {
		return LedgerPruneResult{}, err
	}
	limit = normalizeLedgerPruneLimit(limit)
	cutoffs := newLedgerPruneCutoffs(now)
	result := LedgerPruneResult{}

	for _, key := range oldestKeys(s.messageReceives, limit, func(record app.MessageReceiveRecord) (time.Time, bool) {
		return record.UpdatedAt, record.UpdatedAt.Before(cutoffs.messageReceive)
	}) {
		delete(s.messageReceives, key)
		result.MessageReceives++
	}
	for _, key := range oldestKeys(s.messageDeliveries, limit, func(record app.MessageDeliveryRecord) (time.Time, bool) {
		return record.UpdatedAt, slices.Contains(messageDeliveryTerminalStatuses, string(record.Status)) && record.UpdatedAt.Before(cutoffs.messageDelivery)
	}) {
		delete(s.messageDeliveries, key)
		result.MessageDeliveries++
	}
	for _, key := range oldestKeys(s.channelInboxUpdates, limit, func(update app.ChannelInboxUpdate) (time.Time, bool) {
		return update.UpdatedAt, slices.Contains(channelInboxTerminalStatuses, update.Status) && update.UpdatedAt.Before(cutoffs.channelInbox)
	}) {
		delete(s.channelInboxUpdates, key)
		result.ChannelInboxUpdates++
	}
	result.MedicineReceipts = s.pruneMedicineReceiptsLocked(cutoffs.medicineReceipt, limit)
	for _, key := range oldestKeys(s.iscpOnboardings, limit, func(onboarding app.ISCPOnboarding) (time.Time, bool) {
		return onboarding.CreatedAt, onboarding.CreatedAt.Before(cutoffs.iscpOnboarding)
	}) {
		delete(s.iscpOnboardings, key)
		result.ISCPOnboardings++
	}
	for _, key := range oldestKeys(s.pairingCodes, limit, func(code app.PairingCode) (time.Time, bool) {
		return code.ExpiresAt, code.ExpiresAt.Before(cutoffs.pairingCode)
	}) {
		delete(s.pairingCodes, key)
		delete(s.pairingWriteHighWater, key)
		result.PairingCodes++
	}
	for _, key := range oldestKeys(s.evalRuns, limit, func(run app.EvalRun) (time.Time, bool) {
		at := evalRunRetentionTime(run)
		return at, at.Before(cutoffs.evalRun)
	}) {
		delete(s.evalRuns, key)
		result.EvalRuns++
	}
	return result, nil
}

// evalRunRetentionTime is when an evaluation run became history: its
// completion, or its start for a run that never completed.
func evalRunRetentionTime(run app.EvalRun) time.Time {
	if run.CompletedAt != nil {
		return *run.CompletedAt
	}
	return run.StartedAt
}

// recordMedicineReceiptLocked notes when a new medicine receipt was written,
// the memory counterpart of medicine_operation_receipts.created_at.
func (s *MemoryStore) recordMedicineReceiptLocked(owner, operationID string, before, after medicine.State, now time.Time) {
	if after.ReceiptCount == before.ReceiptCount {
		return
	}
	if s.medicineReceiptAt[owner] == nil {
		s.medicineReceiptAt[owner] = map[string]time.Time{}
	}
	s.medicineReceiptAt[owner][operationID] = now
}

func (s *MemoryStore) pruneMedicineReceiptsLocked(cutoff time.Time, limit int) int {
	type ownerReceipt struct{ owner, operationID string }
	byKey := map[string]ownerReceipt{}
	ages := map[string]time.Time{}
	for owner, receipts := range s.medicineReceiptAt {
		for operationID, at := range receipts {
			key := owner + "\x00" + operationID
			byKey[key] = ownerReceipt{owner: owner, operationID: operationID}
			ages[key] = at
		}
	}
	removed := 0
	for _, key := range oldestKeys(ages, limit, func(at time.Time) (time.Time, bool) { return at, at.Before(cutoff) }) {
		receipt := byKey[key]
		state, ok := s.medicineBoxes[receipt.owner]
		delete(s.medicineReceiptAt[receipt.owner], receipt.operationID)
		if len(s.medicineReceiptAt[receipt.owner]) == 0 {
			delete(s.medicineReceiptAt, receipt.owner)
		}
		if !ok {
			continue
		}
		_, isBatch := state.Receipts[receipt.operationID]
		_, isImport := state.Imports[receipt.operationID]
		if !isBatch && !isImport {
			continue
		}
		next := medicine.CloneState(state)
		delete(next.Receipts, receipt.operationID)
		delete(next.Imports, receipt.operationID)
		next.ReceiptCount--
		s.medicineBoxes[receipt.owner] = next
		removed++
	}
	return removed
}
