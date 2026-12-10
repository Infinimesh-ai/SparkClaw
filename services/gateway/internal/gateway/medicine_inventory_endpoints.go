package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

const maxMedicineInventoryBody = 63488

// medicineBox is the medicine box's service, shared by the HTTP handlers
// and the link domain methods.
func (s *Server) medicineBox() *medicine.Service { return medicine.New(s.store) }

func readMedicineJSON(w http.ResponseWriter, r *http.Request, value any) error {
	if len(r.URL.Query()) != 0 {
		return medicine.ErrInvalid
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMedicineInventoryBody))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		return medicine.ErrInvalid
	}
	return nil
}
func (s *Server) syncMedicine(w http.ResponseWriter, r *http.Request) {
	var input medicine.SyncRequest
	if readMedicineJSON(w, r, &input) != nil {
		writeMedicineInventoryError(w, medicine.ErrInvalid)
		return
	}
	out, err := s.medicineBox().SyncRequested(r.Context(), principalForRequest(r).OwnerID, input)
	if err != nil {
		writeMedicineInventoryError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, out)
}
func (s *Server) getMedicineOperation(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Query()) != 0 {
		writeMedicineInventoryError(w, medicine.ErrInvalid)
		return
	}
	out, err := s.medicineBox().OperationReceipt(r.Context(), principalForRequest(r).OwnerID, r.PathValue("operation"))
	if err != nil {
		writeMedicineInventoryError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, out)
}
func (s *Server) createMedicine(w http.ResponseWriter, r *http.Request) {
	s.writeMedicineItem(w, r, medicine.OperationCreate)
}
func (s *Server) updateMedicine(w http.ResponseWriter, r *http.Request) {
	s.writeMedicineItem(w, r, medicine.OperationUpdate)
}
func (s *Server) deleteMedicine(w http.ResponseWriter, r *http.Request) {
	s.writeMedicineItem(w, r, medicine.OperationDelete)
}
func (s *Server) writeMedicineItem(w http.ResponseWriter, r *http.Request, operation string) {
	var input medicine.ItemRequest
	if readMedicineJSON(w, r, &input) != nil {
		writeMedicineInventoryError(w, medicine.ErrInvalid)
		return
	}
	input.ItemID = r.PathValue("item")
	out, err := s.medicineBox().WriteItem(r.Context(), principalForRequest(r).OwnerID, operation, input)
	if err != nil {
		writeMedicineInventoryError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) batchMedicine(w http.ResponseWriter, r *http.Request) {
	var input medicine.BatchRequest
	if readMedicineJSON(w, r, &input) != nil {
		writeMedicineInventoryError(w, medicine.ErrInvalid)
		return
	}
	out, err := s.medicineBox().ApplyBatch(r.Context(), principalForRequest(r).OwnerID, input)
	if err != nil {
		writeMedicineInventoryError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) importMedicine(w http.ResponseWriter, r *http.Request) {
	var input medicine.ImportItemsRequest
	if readMedicineJSON(w, r, &input) != nil {
		writeMedicineInventoryError(w, medicine.ErrInvalid)
		return
	}
	out, err := s.medicineBox().ImportItems(r.Context(), principalForRequest(r).OwnerID, input)
	if err != nil {
		writeMedicineInventoryError(w, err)
		return
	}
	writeJSON(w, 200, out)
}

// medicineInventoryFailure classifies a medicine box failure: HTTP status,
// the domain's reason code, and the link error code.
func medicineInventoryFailure(err error) (int, string, string) {
	switch {
	case errors.Is(err, medicine.ErrInvalid):
		return 400, "medicine_invalid", contract.CodeInvalidRequest
	case errors.Is(err, medicine.ErrConflict):
		return 409, "medicine_conflict", contract.CodeConflict
	case errors.Is(err, medicine.ErrNotFound):
		return 404, "medicine_not_found", contract.CodeNotFound
	case errors.Is(err, medicine.ErrCapacity):
		return 507, "medicine_capacity", contract.CodeQuotaExceeded
	case errors.Is(err, medicine.ErrReset):
		return 409, "medicine_sync_reset_required", contract.CodeConflict
	case store.StoreErrorCodeOf(err) == store.StoreErrorUnknownOutcome:
		return http.StatusServiceUnavailable, "medicine_unknown_outcome", contract.CodeOutcomeUnknown
	}
	return http.StatusServiceUnavailable, "medicine_unavailable", contract.CodeBackendUnavailable
}
func writeMedicineInventoryError(w http.ResponseWriter, err error) {
	status, code, _ := medicineInventoryFailure(err)
	writeJSON(w, status, map[string]any{"code": code, "error": code, "retryable": false})
}
