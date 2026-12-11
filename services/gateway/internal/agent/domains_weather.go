// Composition of the agent core with agent/weather.
package agent

import (
	"context"

	weatherworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/weather"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func init() {
	groundedSummarySources = append(groundedSummarySources,
		groundedSummarySource{Phase: groundedSummaryToolFailure, Strategy: strategyWeatherFailure, Summarize: func(_, _ string, calls []app.ToolCall) (string, bool) {
			return weatherworkflow.FailureSummary(calls)
		}},
		groundedSummarySource{Phase: groundedSummaryResultCard, Strategy: strategyWeatherCard, Summarize: func(_, _ string, calls []app.ToolCall) (string, bool) {
			return weatherworkflow.CardSummary(calls)
		}},
	)
	intentTargetSources = append(intentTargetSources,
		intentTargetSource{Phase: intentTargetPhaseLocation, Targets: func(content string) []workflowprofile.GroundedTarget {
			location := weatherworkflow.LocationFromRequest(content)
			if location == "" {
				return nil
			}
			return []workflowprofile.GroundedTarget{{Kind: string(app.TargetKindLocation), Ref: location, Facts: map[string]string{"location_source": weatherworkflow.LocationSourceRule}}}
		}},
	)
	modelTargetResolvers = append(modelTargetResolvers, modelTargetResolver{
		Kind: string(app.TargetKindLocation),
		Resolve: func(ctx context.Context, runtime workflowprofile.StageRuntime, sessionID, runID, content string) ([]workflowprofile.GroundedTarget, error) {
			return weatherworkflow.LocationTargetsFromModel(ctx, runtime, sessionID, runID, content)
		},
	})
}
