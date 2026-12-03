package app

// 目标 (Goals): a first-level route for the owner's long-running goals
// (JingSi docs/goals-design.md 5.3).
const (
	CapabilityGoalManage        CapabilityID = "goal.manage"
	WorkflowGoalManage          WorkflowID   = "goal.manage"
	IntentDomainGoal            IntentDomain = "goal"
	ToolCapabilityGoalDocRead                = "goal.doc.read"
	ToolCapabilityGoalDocWrite               = "goal.doc.write"
	ToolCapabilityGoalWebSearch              = "web.search"
)
