package workflowprofile

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// Helpers the stage loop and the Runtime-driven stages of domain packages
// share.

func ModelCallFromChat(sessionID, runID, operation string, chat modelrouter.ChatResult, err error, started, completed time.Time) app.ModelCall {
	status := app.ModelCallStatusCompleted
	errorText := ""
	if err != nil {
		status = app.ModelCallStatusFailed
		errorText = err.Error()
	}
	if chat.Lane == "" {
		chat.Lane = "unknown"
	}
	if chat.Profile == "" {
		chat.Profile = "unknown"
	}
	if chat.Model == "" {
		chat.Model = "unknown"
	}
	return app.ModelCall{
		ID:             FirstNonEmptyString(chat.CaptureID, app.NewID("mcall")),
		SessionID:      sessionID,
		RunID:          runID,
		Lane:           chat.Lane,
		Profile:        chat.Profile,
		Model:          chat.Model,
		Operation:      operation,
		Mock:           chat.Mock,
		Status:         status,
		PromptTokens:   chat.PromptTokens,
		ResponseTokens: chat.ResponseTokens,
		TotalTokens:    chat.TotalTokens,
		LatencyMS:      completed.Sub(started).Milliseconds(),
		Error:          errorText,
		StartedAt:      started,
		CompletedAt:    &completed,
	}
}

func CurrentDateForTimezone(now time.Time, timezone string) string {
	if now.IsZero() {
		now = time.Now()
	}
	return now.In(ClientTimeLocation(timezone)).Format("2006-01-02")
}

func ClientTimeLocation(timezone string) *time.Location {
	if timezone = strings.TrimSpace(timezone); timezone != "" {
		if location, err := time.LoadLocation(timezone); err == nil {
			return location
		}
	}
	return time.Local
}

func ClientTimezone(run app.AgentRun) string {
	if run.MessageContext == nil {
		return ""
	}
	return strings.TrimSpace(run.MessageContext.ClientTimezone)
}

func CompactToolArgsFingerprint(args map[string]any) string {
	raw, err := json.Marshal(args)
	if err != nil {
		return fmt.Sprint(args)
	}
	return string(raw)
}
