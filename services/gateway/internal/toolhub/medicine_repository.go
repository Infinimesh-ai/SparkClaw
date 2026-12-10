package toolhub

import (
	"context"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// The service remains backend-owned when an execution receives an ephemeral store.
func (h *ToolHub) WithMedicineRepository(repo medicine.Repository) *ToolHub {
	h.medicine = medicine.New(repo)
	return h
}

// recordedFastChat calls the Fast lane for a tool-owned model operation and
// records the call against the run.
func (h *ToolHub) recordedFastChat(ctx context.Context, session, run string, op modelcapacity.Operation, system, user string, opts modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	started := time.Now().UTC()
	chat, err := h.models.ChatWithProfileOptions(ctx, op, "fast", system, user, opts)
	completed := time.Now().UTC()
	record := app.ModelCall{ID: app.NewID("mcall"), SessionID: session, RunID: run, Operation: string(op), Lane: chat.Lane, Profile: chat.Profile, Model: chat.Model, Mock: chat.Mock, Status: app.ModelCallStatusCompleted, PromptTokens: chat.PromptTokens, ResponseTokens: chat.ResponseTokens, TotalTokens: chat.TotalTokens, LatencyMS: completed.Sub(started).Milliseconds(), StartedAt: started, CompletedAt: &completed}
	if chat.CaptureID != "" {
		record.ID = chat.CaptureID
	}
	if err != nil {
		record.Status = app.ModelCallStatusFailed
		record.Error = err.Error()
	}
	if _, saveErr := h.store.SaveModelCall(context.WithoutCancel(ctx), record); saveErr != nil {
		return chat, saveErr
	}
	return chat, err
}
