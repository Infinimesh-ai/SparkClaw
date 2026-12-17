package agent

import (
	"fmt"
	"slices"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// A clarification is an owner form on the run that could not choose: the
// owner picks one of at most two choices on the card, and the same run goes
// on with the original request and that choice.
const (
	clarificationQuestion  = "clarification"
	clarificationFormEntry = "clarification"
	clarificationFormField = "choice"
	// clarificationLifetime bounds how long a card may still be answered.
	clarificationLifetime = 24 * time.Hour
)

// clarificationChoice is one offered choice: a routing candidate or one of
// the grounded conversation files.
type clarificationChoice struct {
	Kind        string
	CandidateID string
	FileID      string
	Label       string
}
type clarificationProposal struct {
	Text    string
	Choices []clarificationChoice
	// SourceMessageID is the owner message the question is about.
	SourceMessageID string
}
type clarificationProposalKey struct{}

func (r Runtime) terminalRouting(status app.RouteStatus, reason string) IntentRoutingOutput {
	return IntentRoutingOutput{Route: app.RouteDecision{SchemaVersion: app.RouteDecisionSchemaVersion, Status: status, CatalogRevision: r.capabilities.Revision(), Reason: reason}}
}
func newClarificationProposal(text string, choices []clarificationChoice) *clarificationProposal {
	if len(choices) == 0 {
		return nil
	}
	return &clarificationProposal{Text: text, Choices: choices}
}

// clarificationFileID names a conversation file on the card: its artifact
// handle, or the document record ID for a file known only from the session's
// document records (an upload admitted over the link layer).
func clarificationFileID(d workflowprofile.DocumentContextReference) string {
	if d.HandleID != "" {
		return d.HandleID
	}
	if d.DocumentID != "" {
		return "document:" + d.DocumentID
	}
	return ""
}
func selectClarificationDocument(documents workflowprofile.DocumentContextResolution, choice clarificationChoice) (workflowprofile.DocumentContextResolution, bool) {
	if documents.Unavailable {
		return documents, false
	}
	for _, d := range documents.References {
		if id := clarificationFileID(d); id != "" && id == choice.FileID {
			return workflowprofile.DocumentContextResolution{References: []workflowprofile.DocumentContextReference{d}}, true
		}
	}
	return documents, false
}
func fileClarification(ownerText string, documents workflowprofile.DocumentContextResolution) *clarificationProposal {
	if documents.Unavailable || len(documents.References) < 2 || len(documents.References) > 2 {
		return nil
	}
	text := "Which file should I use?"
	if textlang.IsChinese(ownerText) {
		text = "你希望处理哪一个文件？"
	}
	choices := make([]clarificationChoice, 0, 2)
	for _, d := range documents.References {
		id := clarificationFileID(d)
		if id == "" || d.SHA256 == "" {
			return nil
		}
		label := d.Name
		// Same-name files remain distinguishable without exposing local paths.
		if documents.References[0].Name == documents.References[1].Name {
			label = fmt.Sprintf("%s (%s)", label, id[max(0, len(id)-8):])
		}
		choices = append(choices, clarificationChoice{Kind: "file", FileID: id, Label: label})
	}
	return newClarificationProposal(text, choices)
}
func (r Runtime) candidateExecutable(candidate semanticrouting.Candidate, grounding intentGroundingProjection, source app.MessageSourceKind) bool {
	node, ok := r.capabilities.Node(candidate.Capability)
	if !ok || node.Route == nil || !candidate.SupportsSource(source) || !node.Route.SupportsSource(candidate.Route.Operation, source) {
		return false
	}
	if grounding.HasUnavailableDocuments && node.Route.RequireTarget && slices.Contains(node.Route.TargetKinds, "workspace_path") {
		return false
	}
	if node.Route.RequireTarget {
		targets := compatibleClarificationTargets(grounding, node.Route.TargetKinds)
		if len(targets) != 1 {
			return len(targets) == 0 && node.Route.AllowsWorkflowTargetResolution()
		}
		t := targets[0]
		if t.Kind == "workspace_path" {
			if !r.jingSiDocumentPreflightAuthorized(grounding.Run, t.Ref) {
				return false
			}
			if (candidate.Route.Operation == app.RouteOperationEdit || candidate.Route.Operation == app.RouteOperationTransform) && t.Document.Format != "" && !registeredAgentDocumentFormatPolicies().AllowsRouteOperation(t.Document.Format, candidate.Route.Operation) {
				return false
			}
		}
	}
	return true
}
func compatibleClarificationTargets(g intentGroundingProjection, kinds []string) []groundedTarget {
	out := make([]groundedTarget, 0)
	for _, t := range g.Targets {
		if slices.Contains(kinds, t.Kind) {
			out = append(out, t)
		}
	}
	return out
}

func (r Runtime) routingClarification(ownerText string, source app.MessageSourceKind, decision semanticrouting.Decision, g intentGroundingProjection, documents workflowprofile.DocumentContextResolution, route app.RouteDecision) *clarificationProposal {
	if source != app.MessageSourceWeb || g.ExternalMCP || route.Status == app.RouteBlocked {
		return nil
	}
	if routeReasonCode(route.Reason) == "required_grounded_target_ambiguous" {
		return fileClarification(ownerText, documents)
	}
	// Only clarify offers choices. no_route means no candidate can serve the
	// request, so it is answered directly without options.
	if decision.Verdict != semanticrouting.VerdictAmbiguous {
		return nil
	}
	text := "What would you like me to do?"
	if textlang.IsChinese(ownerText) {
		text = "你希望我怎样处理？"
	}
	choices := make([]clarificationChoice, 0, 2)
	// Filter only the two candidates the model named. Never backfill another.
	for _, c := range decision.Candidates[:min(2, len(decision.Candidates))] {
		if !r.candidateExecutable(c, g, source) {
			continue
		}
		label := c.ClarifyLabel.EN
		if textlang.IsChinese(ownerText) {
			label = c.ClarifyLabel.ZH
		}
		choices = append(choices, clarificationChoice{Kind: "route", CandidateID: c.ID, Label: label})
	}
	return newClarificationProposal(text, choices)
}

// applySelectedRoute routes the request to the candidate the owner chose,
// provided it can still serve the request.
func (r Runtime) applySelectedRoute(s *clarificationSelection, d semanticrouting.Decision, g intentGroundingProjection, source app.MessageSourceKind) (semanticrouting.Decision, bool) {
	candidate, ok := r.semanticRouter.graph.Candidate(s.choice.CandidateID)
	if !ok || d.Verdict == semanticrouting.VerdictBlocked || !r.candidateExecutable(candidate, g, source) {
		return d, false
	}
	d.Verdict = semanticrouting.VerdictClear
	d.ReasonCode = "owner_selected_candidate"
	d.Candidates = []semanticrouting.Candidate{candidate}
	return d, true
}
func isScheduleCreateCandidate(c semanticrouting.Candidate) bool {
	return c.Capability == app.CapabilityScheduleManage && c.Route.Operation == app.RouteOperationCreate
}
