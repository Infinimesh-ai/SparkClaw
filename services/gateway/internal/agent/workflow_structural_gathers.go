package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// Structurally judged gathering nodes (design Section 5.2). A typed result
// already proves these nodes complete, so their Profile rules stay and no
// model judgment is added. Declaring them only lets their calls join the
// run ledger, so a repeated identical read the model chooses is rejected.
// The declaration changes no Profile rule and so no Profile revision: a
// persisted plan without it resumes with its old behavior.

func (browserWeatherProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"weather": {app.ToolCapabilityInfoQuestion}}
}

func (medicineBoxQueryProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"read_box": {app.ToolCapabilityMedicineRead}}
}

func (medicineBoxEditProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"read_box": {app.ToolCapabilityMedicineRead}}
}

func (medicineDrugInfoProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"drug_info": {app.ToolCapabilityMedicineInfo}}
}

func (scheduleManageProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"schedule_manage": {app.ToolCapabilityScheduleManage}}
}

func (documentEditProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"document_locate_evidence": {app.ToolCapabilityDocumentRead}}
}

func (browserPageReadProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"browser_page_read": {
		app.ToolCapabilityBrowserHealth, app.ToolCapabilityBrowserOpen, app.ToolCapabilityBrowserPageRead,
	}}
}

func (browserEmailProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"email_read": {app.ToolCapabilityBrowserEmailRead}}
}

// LocalMind status polls are Volatile and never deduplicated; they are
// still recorded in the ledger.
func (localMindReadProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"query_current_task": {app.ToolCapabilityLocalMindTaskStatus}}
}

func (localMindQueryProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"query_localmind_task": {app.ToolCapabilityLocalMindTaskStatus}}
}

func (goalProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"goal_workflow": {app.ToolCapabilityGoalDocRead, app.ToolCapabilityGoalWebSearch}}
}
