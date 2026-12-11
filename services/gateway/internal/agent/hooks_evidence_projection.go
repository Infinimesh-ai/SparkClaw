package agent

import (
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// structuredEvidenceProjection projects the output of one tool as the
// structured evidence of the run's active stage. Project reports whether it
// handles the stage; a handled projection that does not fit maxBytes is
// empty and fails with OverBudget.
type structuredEvidenceProjection struct {
	Tool       string
	Project    func(state *app.WorkflowState, output any, maxBytes int) (projection string, handled bool)
	OverBudget string
}

// structuredEvidenceProjections are registered by the composition files
// (domains*.go); the first that handles the stage wins.
var structuredEvidenceProjections []structuredEvidenceProjection

// domainStructuredEvidence runs the projections of tool.
func domainStructuredEvidence(run app.AgentRun, tool string, output any, maxBytes int) (string, bool, error) {
	for _, projection := range structuredEvidenceProjections {
		if projection.Tool != tool {
			continue
		}
		if projected, handled := projection.Project(run.Workflow, output, maxBytes); handled {
			if strings.TrimSpace(projected) == "" {
				return "", true, errors.New(projection.OverBudget)
			}
			return projected, true, nil
		}
	}
	return "", false, nil
}

// evidenceCoverageSources adjust the coverage of a stage's evidence
// projection from the run's Workflow state. The composition files
// (domains*.go) register them; they run in registration order.
var evidenceCoverageSources []func(state *app.WorkflowState, nodeID app.WorkflowNodeID, coverage *workflowprofile.EvidenceProjectionCoverage)

func workflowProjectionCoverageForStage(run app.AgentRun, stage workflowprofile.StageContext, coverage workflowprofile.EvidenceProjectionCoverage) workflowprofile.EvidenceProjectionCoverage {
	if run.Workflow == nil {
		return coverage
	}
	for _, adjust := range evidenceCoverageSources {
		adjust(run.Workflow, stage.WorkflowNodeID, &coverage)
	}
	return coverage
}
