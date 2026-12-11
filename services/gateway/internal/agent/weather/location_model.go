// Weather location grounding: the rule pass lives in location.go; this is
// the one model read when the rules find no single place.
package weather

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/appstream"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// ModelHost is the part of the agent Runtime the location model read uses:
// the model router and the store that records the model call. The agent
// Runtime implements it.
type ModelHost interface {
	ChatWithProfileOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error)
	Store() workflowprofile.StageStore
}

// LocationsFromModel reads the places from the owner's text once. Only
// places copied from the text are kept, so the model cannot supply a city the
// owner did not name. A reply that cannot be read yields no places; an error
// is returned only when the model call itself failed.
func LocationsFromModel(ctx context.Context, host ModelHost, sessionID, runID, content string) ([]string, error) {
	user, err := json.Marshal(map[string]string{"request": "WEATHER_LOCATION_EXTRACT", "owner_text": content})
	if err != nil {
		return nil, err
	}
	options := modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{
		Name: "weather_location_extract_v1", Schema: LocationModelSchema,
	}}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	started := time.Now().UTC()
	chat, callErr := host.ChatWithProfileOptions(callCtx, modelcapacity.OperationIntentLocationExtract, "fast", LocationModelInstructions, string(user), options)
	if records := host.Store(); records != nil {
		if _, saveErr := records.SaveModelCall(ctx, workflowprofile.ModelCallFromChat(sessionID, runID, "weather_location_extract", chat, callErr, started, time.Now().UTC())); saveErr != nil {
			slog.Warn("weather location model call unavailable", "run_id", runID, "code", store.StoreErrorCodeOf(saveErr))
		}
	}
	if callErr != nil {
		return nil, callErr
	}
	var output struct {
		Locations []string `json:"locations"`
	}
	if len(chat.Content) > 4096 || appstream.DecodeStrict([]byte(chat.Content), &output) != nil {
		return nil, nil
	}
	return GroundedModelLocations(content, output.Locations), nil
}

// LocationTargetsFromModel grounds the places of LocationsFromModel as
// location targets.
func LocationTargetsFromModel(ctx context.Context, host ModelHost, sessionID, runID, content string) ([]workflowprofile.GroundedTarget, error) {
	locations, err := LocationsFromModel(ctx, host, sessionID, runID, content)
	if err != nil {
		return nil, err
	}
	targets := make([]workflowprofile.GroundedTarget, 0, len(locations))
	for _, location := range locations {
		targets = append(targets, workflowprofile.GroundedTarget{Kind: string(app.TargetKindLocation), Ref: location, Facts: map[string]string{"location_source": LocationSourceModel}})
	}
	return targets, nil
}
