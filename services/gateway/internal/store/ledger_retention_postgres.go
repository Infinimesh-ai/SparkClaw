package store

import (
	"context"
	"errors"
	"time"
)

// PruneLedgers removes, per table, up to limit rows past their retention
// window (see the windows in ledger_retention.go), oldest first. Each table is
// pruned by its own statement or transaction, so a failure leaves the tables
// already pruned as they are and the next sweep continues.
func (s *PostgresStore) PruneLedgers(ctx context.Context, now time.Time, limit int) (LedgerPruneResult, error) {
	ctx, cancel := operationContext(ctx, OperationLedgerPrune, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationLedgerPrune, ctx); err != nil {
		return LedgerPruneResult{}, err
	}
	limit = normalizeLedgerPruneLimit(limit)
	cutoffs := newLedgerPruneCutoffs(now)
	result := LedgerPruneResult{}
	var err error
	steps := []struct {
		count *int
		run   func() (int, error)
	}{
		{&result.MessageReceives, func() (int, error) {
			return pruneLedgerRows(ctx, s.deliveryRecordPostgres, `
				DELETE FROM message_receive_records WHERE id IN (
					SELECT id FROM message_receive_records WHERE updated_at < $1
					ORDER BY updated_at, id LIMIT $2)`, cutoffs.messageReceive, limit)
		}},
		{&result.MessageDeliveries, func() (int, error) {
			return pruneLedgerRows(ctx, s.deliveryRecordPostgres, `
				DELETE FROM message_delivery_records WHERE id IN (
					SELECT id FROM message_delivery_records WHERE updated_at < $1 AND status = ANY($3)
					ORDER BY updated_at, id LIMIT $2)`, cutoffs.messageDelivery, limit, messageDeliveryTerminalStatuses)
		}},
		{&result.ChannelInboxUpdates, func() (int, error) {
			return pruneLedgerRows(ctx, s.deliveryRecordPostgres, `
				DELETE FROM channel_inbox_updates WHERE id IN (
					SELECT id FROM channel_inbox_updates WHERE updated_at < $1 AND status = ANY($3)
					ORDER BY updated_at, id LIMIT $2)`, cutoffs.channelInbox, limit, channelInboxTerminalStatuses)
		}},
		{&result.MedicineReceipts, func() (int, error) {
			return s.pruneMedicineReceipts(ctx, cutoffs.medicineReceipt, limit)
		}},
		{&result.ISCPOnboardings, func() (int, error) {
			return pruneLedgerRows(ctx, pgxOwnerPostgresOps{pool: s.db}, `
				DELETE FROM iscp_onboardings WHERE id IN (
					SELECT id FROM iscp_onboardings WHERE created_at < $1
					ORDER BY created_at, id LIMIT $2)`, cutoffs.iscpOnboarding, limit)
		}},
		{&result.PairingCodes, func() (int, error) {
			return s.prunePairingCodes(ctx, cutoffs.pairingCode, limit)
		}},
		{&result.EvalRuns, func() (int, error) {
			return pruneLedgerRows(ctx, s.evaluationPostgres, `
				DELETE FROM eval_runs WHERE id IN (
					SELECT id FROM eval_runs WHERE COALESCE(completed_at, started_at) < $1
					ORDER BY COALESCE(completed_at, started_at), id LIMIT $2)`, cutoffs.evalRun, limit)
		}},
	}
	for _, step := range steps {
		count, stepErr := step.run()
		*step.count = count
		err = errors.Join(err, stepErr)
	}
	if err != nil {
		return result, classifyPostgresReadError(OperationLedgerPrune, ctx, err)
	}
	return result, nil
}

// pruneLedgerRows runs one bounded DELETE whose first two parameters are the
// cutoff and the row limit.
func pruneLedgerRows(ctx context.Context, backend ownerPostgresOps, query string, cutoff time.Time, limit int, extra ...any) (int, error) {
	tag, err := backend.Exec(ctx, query, append([]any{cutoff, limit}, extra...)...)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// pruneMedicineReceipts removes old receipts one owner at a time. It locks
// the owner's medicine_box_state row first, in the same order as a medicine
// write, so receipt_count stays equal to the owner's receipt rows.
func (s *PostgresStore) pruneMedicineReceipts(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	rows, err := s.medicinePostgres.Query(ctx, `
		SELECT owner_id FROM medicine_operation_receipts WHERE created_at < $1
		GROUP BY owner_id ORDER BY min(created_at), owner_id`, cutoff)
	if err != nil {
		return 0, err
	}
	owners := []string{}
	for rows.Next() {
		var owner string
		if err := rows.Scan(&owner); err != nil {
			rows.Close()
			return 0, err
		}
		owners = append(owners, owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, owner := range owners {
		if removed >= limit {
			break
		}
		count, err := s.pruneOwnerMedicineReceipts(ctx, owner, cutoff, limit-removed)
		removed += count
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (s *PostgresStore) pruneOwnerMedicineReceipts(ctx context.Context, owner string, cutoff time.Time, limit int) (int, error) {
	session, transaction, release, err := beginPostgresTransaction(ctx, OperationLedgerPrune, s.medicinePostgres)
	if err != nil {
		return 0, err
	}
	defer releasePostgresSession(session, release)
	var count int
	if err := transaction.QueryRow(ctx, `SELECT receipt_count FROM medicine_box_state WHERE owner_id=$1 FOR UPDATE`, owner).Scan(&count); err != nil {
		return 0, rollbackPostgresTransaction(ctx, session, transaction, release, err)
	}
	tag, err := transaction.Exec(ctx, `
		DELETE FROM medicine_operation_receipts WHERE owner_id=$1 AND operation_id IN (
			SELECT operation_id FROM medicine_operation_receipts WHERE owner_id=$1 AND created_at < $2
			ORDER BY created_at, operation_id LIMIT $3)`, owner, cutoff, limit)
	if err != nil {
		return 0, rollbackPostgresTransaction(ctx, session, transaction, release, err)
	}
	removed := int(tag.RowsAffected())
	if _, err := transaction.Exec(ctx, `UPDATE medicine_box_state SET receipt_count = receipt_count - $2 WHERE owner_id=$1`, owner, removed); err != nil {
		return 0, rollbackPostgresTransaction(ctx, session, transaction, release, err)
	}
	if err := transaction.Commit(ctx); err != nil {
		*release = false
		return 0, errors.Join(err, session.Terminate(ctx))
	}
	return removed, nil
}

// prunePairingCodes holds the client command gate so the removal of a code's
// write high-water mark cannot race a pairing command on the same code.
func (s *PostgresStore) prunePairingCodes(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	releaseCommand, err := s.acquireClientCommand(ctx, OperationLedgerPrune)
	if err != nil {
		return 0, err
	}
	defer releaseCommand()
	rows, err := s.clientPostgres.Query(ctx, `
		DELETE FROM pairing_codes WHERE id IN (
			SELECT id FROM pairing_codes WHERE expires_at < $1
			ORDER BY expires_at, id LIMIT $2)
		RETURNING id`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	removed := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		removed = append(removed, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	for _, id := range removed {
		delete(s.pairingWriteHighWater, id)
	}
	return len(removed), nil
}
