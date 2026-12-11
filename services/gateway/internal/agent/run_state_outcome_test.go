package agent

import (
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Run state comes from the typed outcome, not from the answer text (E2).
func TestFinalizeWorkflowRunStateReadsTypedOutcome(t *testing.T) {
	now := time.Now().UTC()
	succeeded := func() *app.AgentRun {
		return &app.AgentRun{Workflow: &app.WorkflowState{Status: app.WorkflowStatusSucceeded}}
	}
	for _, test := range []struct {
		name      string
		run       *app.AgentRun
		execution workflowprofile.StageResult
		want      string
	}{
		{"model answer opening with 无法完成", succeeded(), workflowprofile.StageResult{FinalAnswer: "无法完成付款的原因有两个：余额不足和卡片过期。", Completed: true}, "completed"},
		{"model answer mentioning pending approval", succeeded(), workflowprofile.StageResult{FinalAnswer: "The invoice is pending approval by finance.", Completed: true}, "completed"},
		{"model answer opening with I could not continue", succeeded(), workflowprofile.StageResult{FinalAnswer: "I could not continue reading after page 3 in the original, but the summary is complete.", Completed: true}, "completed"},
		{"runtime blocked answer", &app.AgentRun{Workflow: &app.WorkflowState{Status: app.WorkflowStatusRunning}}, func() workflowprofile.StageResult {
			var result workflowprofile.StageResult
			result.SetBlockedAnswer(ownerIncomplete(true, blockedReasonFallback))
			return result
		}(), "blocked"},
		{"halted budget answer", &app.AgentRun{Workflow: &app.WorkflowState{Status: app.WorkflowStatusRunning}}, func() workflowprofile.StageResult {
			result := workflowprofile.StageResult{Halted: true}
			result.SetBlockedAnswer(workflowStepBudgetLimitMessage("summarize", "step budget", nil, nil))
			return result
		}(), "blocked"},
		{"failure clears blocked flag", &app.AgentRun{Workflow: &app.WorkflowState{Status: app.WorkflowStatusRunning}}, func() workflowprofile.StageResult {
			var result workflowprofile.StageResult
			result.SetBlockedAnswer("任务没有完成：test")
			result.Fail(workflowprofile.FailureStateInvalid, nil)
			return withPublicFailureProjection(result)
		}(), "failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			finalizeWorkflowRunState(test.run, test.execution, now)
			if test.run.State != test.want {
				t.Fatalf("state = %q, want %q", test.run.State, test.want)
			}
		})
	}
}
