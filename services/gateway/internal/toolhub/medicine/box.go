package medicine

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/idempotency"
	medicinesvc "github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

func (h hub) medicineRead(ctx context.Context, _ map[string]any, sessionID, _ string) (core.Result, error) {
	if h.MedicineService() == nil {
		return core.Result{}, errors.New("medicine repository unavailable")
	}
	owner, err := h.OwnerIDForSession(ctx, sessionID)
	if err != nil {
		return core.Result{}, err
	}
	box, err := h.MedicineService().Read(ctx, owner)
	if err != nil {
		return core.Result{}, err
	}
	return core.Result{Output: map[string]any{"items": box.Items, "total": len(box.Items), "sequence": box.Sequence}}, nil
}
func (h hub) medicineWrite(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	if h.MedicineService() == nil {
		return core.Result{}, errors.New("medicine repository unavailable")
	}
	owner, err := h.OwnerIDForSession(ctx, sessionID)
	if err != nil {
		return core.Result{}, err
	}
	var batch medicinesvc.Batch
	raw, err := json.Marshal(args["batch"])
	if err != nil {
		return core.Result{}, err
	}
	if err = json.Unmarshal(raw, &batch); err != nil {
		return core.Result{}, err
	}
	// Operation identity is frozen by the Runtime and cannot be chosen by the model.
	if batch.OperationID != "medicine_"+runID {
		return core.Result{}, errors.New("medicine batch is not bound to its workflow")
	}
	applied, err := h.MedicineService().Apply(ctx, owner, batch)
	// Read the original receipt once; never retry a batch after an uncertain commit.
	receipt, err := idempotency.Reconcile(ctx, idempotency.Reconciliation[medicinesvc.Receipt]{
		Unknown: store.IsUnknownOutcome,
		Read: func(ctx context.Context) (medicinesvc.Receipt, bool, error) {
			operation, found, err := h.MedicineService().Operation(ctx, owner, batch.OperationID)
			if err != nil || !found || operation.OperationID != batch.OperationID || operation.Batch == nil {
				return medicinesvc.Receipt{}, false, err
			}
			return *operation.Batch, true, nil
		},
		Matches: func(stored medicinesvc.Receipt) bool {
			return stored.OperationID == batch.OperationID && stored.Digest == medicinesvc.BatchDigest(owner, batch)
		},
	}, applied, err)
	if err != nil {
		return core.Result{}, err
	}
	return core.Result{Output: receipt}, nil
}
