package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

// RoutingRules settles which medicine candidate owns a medicine question.
func (medicineDrugInfoProfile) RoutingRules() []workflowprofile.RoutingRule {
	return []workflowprofile.RoutingRule{
		{Section: workflowprofile.RoutingRuleBoundary, Text: "Medicine is one cross-domain exception: a question about a named medicine, medicine class, or common medical supply (facts, dosing, interactions including drugs the owner is taking, price, recalls, even when it refuses searching) belongs to medicine.drug_info; only symptom-based what-to-take questions or requests that explicitly mention the owner's box belong to medicine.box_query; a plain report of having taken a medicine is conversation.answer."},
	}
}
