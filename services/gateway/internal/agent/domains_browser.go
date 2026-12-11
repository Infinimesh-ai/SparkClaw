// Composition of the agent core with agent/browser.
package agent

import (
	"strings"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func init() {
	intentTargetSources = append(intentTargetSources,
		intentTargetSource{Phase: intentTargetPhaseDestination, Targets: func(content string) []workflowprofile.GroundedTarget {
			destination, ok := browserworkflow.MatchRegisteredBrowserDestination(content)
			if !ok {
				return nil
			}
			url := browserworkflow.NormalizeBrowserURL(destination.Destination.URL)
			return []workflowprofile.GroundedTarget{{Kind: "url", Ref: url, Facts: map[string]string{
				"url": url, "browser_destination": destination.Destination.ID,
			}}}
		}},
		intentTargetSource{Phase: intentTargetPhaseCurrentTab, Targets: func(content string) []workflowprofile.GroundedTarget {
			if !browserworkflow.ExplicitCurrentBrowserTab(strings.ToLower(content)) {
				return nil
			}
			return []workflowprofile.GroundedTarget{{Kind: string(app.TargetKindBrowserCurrentTab), Ref: "selected"}}
		}},
	)
	structuredEvidenceProjections = append(structuredEvidenceProjections, structuredEvidenceProjection{
		Tool: toolspec.BrowserSnapshot, Project: browserworkflow.StructuredEvidenceProjection,
		OverBudget: "required browser transition evidence exceeds the stage evidence budget",
	})
	evidenceCoverageSources = append(evidenceCoverageSources, browserworkflow.AdjustProjectionCoverage)
	toolPersistenceRedactors = append(toolPersistenceRedactors, toolPersistenceRedactor{
		Applies: browserworkflow.PersistenceRedactionApplies, Redact: browserworkflow.RedactToolPersistence, RedactError: browserworkflow.RedactToolErrorText,
	})
}
