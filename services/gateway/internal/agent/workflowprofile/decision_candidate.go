package workflowprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// DecisionCandidate is the model-facing projection of one eligible
// directory entry in an operation decision.
type DecisionCandidate struct {
	CandidateID             string `json:"candidate_id"`
	TargetKind              string `json:"target_kind"`
	ChangeKind              string `json:"change_kind"`
	Placement               string `json:"placement"`
	OwnerContentRequirement string `json:"owner_content_requirement"`
	PreservationBehavior    string `json:"preservation_behavior"`
	Summary                 string `json:"summary"`
	WhenToUse               string `json:"when_to_use"`
	WhenNotToUse            string `json:"when_not_to_use,omitempty"`
}

// NormalizedDecisionCandidate derives the decision candidate of a directory
// entry from its operation qualifier.
func NormalizedDecisionCandidate(entry app.ToolDirectoryEntry) DecisionCandidate {
	operation := strings.ToLower(strings.TrimSpace(entry.Capability.Qualifiers[app.CapabilityQualifierOperation]))
	parts := strings.Split(operation, "_")
	changeKind := "transform"
	targetKind := "document"
	if len(parts) > 0 && parts[0] != "" {
		changeKind = parts[0]
	}
	if len(parts) > 1 && parts[len(parts)-1] != "" {
		targetKind = parts[len(parts)-1]
	}
	placement := "existing_target"
	switch changeKind {
	case "insert":
		placement = "relative_to_anchor"
	case "append":
		placement = "end_boundary"
	case "add":
		placement = "new_structural_unit"
	case "delete", "duplicate", "rotate", "split":
		placement = "evidence_bound_target"
	}
	ownerContent := "required"
	if changeKind == "delete" || changeKind == "duplicate" || changeKind == "rotate" || changeKind == "split" {
		ownerContent = "not_required"
	}
	preservation := "preserve_unmentioned_content"
	if changeKind == "delete" {
		preservation = "remove_only_selected_target"
	} else if changeKind == "insert" || changeKind == "append" || changeKind == "add" || changeKind == "duplicate" {
		preservation = "preserve_existing_content"
	}
	return DecisionCandidate{
		CandidateID: DecisionCandidateID(entry.ID), TargetKind: targetKind,
		ChangeKind: changeKind, Placement: placement, OwnerContentRequirement: ownerContent,
		PreservationBehavior: preservation, Summary: entry.Summary,
		WhenToUse: entry.WhenToUse, WhenNotToUse: entry.WhenNotToUse,
	}
}

func DecisionCandidateID(entryID app.ToolDirectoryEntryID) string {
	digest := sha256.Sum256([]byte(entryID))
	return "candidate_" + hex.EncodeToString(digest[:6])
}
