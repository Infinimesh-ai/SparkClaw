// Weather location grounding: the rule pass lives in agent/weather; this
// is the one model read when the rules find no single place.
package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	weatherworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/weather"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/appstream"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// weatherLocationsFromModel reads the places from the owner's text once. Only
// places copied from the text are kept, so the model cannot supply a city the
// owner did not name. A reply that cannot be read yields no places; an error
// is returned only when the model call itself failed.
func (r Runtime) weatherLocationsFromModel(ctx context.Context, sessionID, runID, content string) ([]string, error) {
	user, err := json.Marshal(map[string]string{"request": "WEATHER_LOCATION_EXTRACT", "owner_text": content})
	if err != nil {
		return nil, err
	}
	options := modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{
		Name: "weather_location_extract_v1", Schema: weatherworkflow.LocationModelSchema,
	}}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	started := time.Now().UTC()
	chat, callErr := r.models.ChatWithProfileOptions(callCtx, modelcapacity.OperationIntentLocationExtract, "fast", weatherworkflow.LocationModelInstructions, string(user), options)
	if r.store != nil {
		if _, saveErr := r.store.SaveModelCall(ctx, modelCallFromChat(sessionID, runID, "weather_location_extract", chat, callErr, started, time.Now().UTC())); saveErr != nil {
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
	return weatherworkflow.GroundedModelLocations(content, output.Locations), nil
}

// groundWeatherLocationTargets asks the model for the place when the rules
// found none. It returns the targets to route with, or a terminal route when
// the model is unavailable.
func (r Runtime) groundWeatherLocationTargets(ctx context.Context, grounding intentGroundingProjection, content string, base app.RouteDecision) ([]groundedTarget, *app.RouteDecision, error) {
	locations, err := r.weatherLocationsFromModel(ctx, grounding.SessionID, grounding.RunID, content)
	if err != nil {
		if modelrouter.IsUnavailable(err) {
			// A model outage is reported as such, not as a missing city.
			base.Status, base.Slots, base.Facts = app.RouteBlocked, app.RouteSlots{}, nil
			base.Reason = routingFailureReason(err)
			return nil, &base, nil
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, nil // Ask the owner for the place.
	}
	targets := make([]groundedTarget, 0, len(locations))
	for _, location := range locations {
		targets = append(targets, groundedTarget{Kind: string(app.TargetKindLocation), Ref: location, Facts: map[string]string{"location_source": weatherworkflow.LocationSourceModel}})
	}
	return targets, nil, nil
}
