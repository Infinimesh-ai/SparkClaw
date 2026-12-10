package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine/recognition"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// The desktop medicine box sends one front-of-package photo, already reduced
// by the client, or one sentence the owner typed, and receives the medicine it
// describes sorted into one of the box's fixed functional categories
// (medicine/recognition). Nothing is stored by these parsing handlers: the
// owner reviews fields in the original box UI before saving to the
// authoritative inventory endpoints.

func (s *Server) registerMedicineRoutes() {
	s.mux.HandleFunc("POST /api/medicine/sync", s.syncMedicine)
	s.mux.HandleFunc("POST /api/medicine/items", s.createMedicine)
	s.mux.HandleFunc("PUT /api/medicine/items/{item}", s.updateMedicine)
	s.mux.HandleFunc("DELETE /api/medicine/items/{item}", s.deleteMedicine)
	s.mux.HandleFunc("POST /api/medicine/items/batch", s.batchMedicine)
	s.mux.HandleFunc("POST /api/medicine/import", s.importMedicine)
	s.mux.HandleFunc("GET /api/medicine/operations/{operation}", s.getMedicineOperation)
	s.mux.HandleFunc("POST /api/medicine/recognize", s.recognizeMedicine)
	s.mux.HandleFunc("POST /api/medicine/parse", s.parseMedicine)
}

// medicineReader reads medicines with the Server's models and records each
// model call; shared by the HTTP handlers and the link domain methods.
func (s *Server) medicineReader() *recognition.Reader {
	return recognition.New(s.models, s.recordMedicineModelCall)
}

func (s *Server) recordMedicineModelCall(ctx context.Context, operation modelcapacity.Operation, chat modelrouter.ChatResult, err error, started, completed time.Time) {
	if s.store == nil {
		return
	}
	if _, saveErr := s.store.SaveModelCall(ctx, modelCallFromChat("", "", string(operation), chat, err, started, completed)); saveErr != nil {
		message := "medicine text model call persistence unavailable"
		if operation == modelcapacity.OperationMedicineRecognize {
			message = "medicine recognition model call persistence unavailable"
		}
		slog.Warn(message, "code", store.StoreErrorCodeOf(saveErr))
	}
}

func (s *Server) recognizeMedicine(w http.ResponseWriter, r *http.Request) {
	var input recognition.PhotoInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, recognition.MaxRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, recognition.ErrPhotoInvalid)
		return
	}
	result, err := s.medicineReader().Recognize(r.Context(), input)
	if errors.Is(err, recognition.ErrModelUnavailable) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "medicine recognition is unavailable", "code": "medicine_recognition_unavailable", "retryable": true})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) parseMedicine(w http.ResponseWriter, r *http.Request) {
	var input recognition.TextInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, recognition.MaxParseBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, recognition.ErrTextInvalid)
		return
	}
	result, err := s.medicineReader().Parse(r.Context(), input)
	if errors.Is(err, recognition.ErrModelUnavailable) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "medicine text reading is unavailable", "code": "medicine_parse_unavailable", "retryable": true})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
