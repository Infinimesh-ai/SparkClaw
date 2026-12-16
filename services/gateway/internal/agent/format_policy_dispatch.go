// Core dispatch over the document format policies; the documents domain
// supplies the policies through the composition file domains_documents.go.
package agent

import (
	"context"
	"errors"
	"sync"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

var (
	agentDocumentPoliciesOnce sync.Once
	agentDocumentPolicies     workflowprofile.DocumentFormatPolicyRegistry
)

func registeredAgentDocumentFormatPolicies() workflowprofile.DocumentFormatPolicyRegistry {
	agentDocumentPoliciesOnce.Do(func() {
		agentDocumentPolicies = documentFormatPolicyRegistry()
	})
	return agentDocumentPolicies
}

func agentDocumentOperationForPlan(run app.AgentRun, definition app.ToolDefinition, plan toolPlan) (workflowprofile.DocumentOperationPolicy, string, string, bool) {
	if plan.WorkflowID != app.WorkflowDocumentEdit || run.Workflow == nil {
		return workflowprofile.DocumentOperationPolicy{}, "", "", false
	}
	routeFormat := workflowprofile.CanonicalDocumentKey(workflowprofile.FirstNonEmptyString(run.Workflow.Route.Slots.Format, run.Workflow.Route.Facts["document_format"]))
	// A tool that implements several operations of the format, such as
	// pdf.transform, names the one it runs in its operation argument.
	requested := workflowprofile.CanonicalDocumentKey(workflowprofile.StringValue(plan.Args[app.CapabilityQualifierOperation]))
	var matched []app.CapabilityDescriptor
	for _, capability := range definition.Capabilities {
		format := workflowprofile.CanonicalDocumentKey(capability.Qualifiers[app.CapabilityQualifierFormat])
		operation := workflowprofile.CanonicalDocumentKey(capability.Qualifiers[app.CapabilityQualifierOperation])
		if capability.Name != plan.Capability || capability.Name != app.ToolCapabilityDocumentEdit || format == "" || operation == "" || format != routeFormat {
			continue
		}
		matched = append(matched, capability)
	}
	for _, capability := range matched {
		operation := workflowprofile.CanonicalDocumentKey(capability.Qualifiers[app.CapabilityQualifierOperation])
		if len(matched) > 1 && operation != requested {
			continue
		}
		format := workflowprofile.CanonicalDocumentKey(capability.Qualifiers[app.CapabilityQualifierFormat])
		policy, ok := registeredAgentDocumentFormatPolicies().Operation(format, operation)
		return policy, format, operation, ok
	}
	return workflowprofile.DocumentOperationPolicy{}, "", "", false
}

// scopeDocumentEditDirectoryEntries applies the route's format scope, such as
// the frozen PPTX edit scope, to the document editors of a directory view.
// Every other entry is kept.
func scopeDocumentEditDirectoryEntries(route app.RouteDecision, entries []app.ToolDirectoryEntry) []app.ToolDirectoryEntry {
	policy, ok := registeredAgentDocumentFormatPolicies().PolicyForRoute(route)
	if !ok || policy.ScopeDirectory == nil {
		return entries
	}
	editors := []app.ToolDirectoryEntry{}
	for _, entry := range entries {
		if entry.Capability.Name == app.ToolCapabilityDocumentEdit {
			editors = append(editors, entry)
		}
	}
	if len(editors) == 0 {
		return entries
	}
	allowed := map[app.ToolDirectoryEntryID]bool{}
	for _, entry := range policy.ScopeDirectory(route, editors) {
		allowed[entry.ID] = true
	}
	scoped := make([]app.ToolDirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Capability.Name != app.ToolCapabilityDocumentEdit || allowed[entry.ID] {
			scoped = append(scoped, entry)
		}
	}
	return scoped
}

// materializeDocumentOperationSchemas applies a format's schema projection
// to the materialized tools: for one selected entry, or for every editor of
// one format that a document.edit node exposes at once.
func materializeDocumentOperationSchemas(definitions []app.ToolDefinition, view app.DirectoryView, entryIDs []app.ToolDirectoryEntryID) []app.ToolDefinition {
	if len(entryIDs) == 0 {
		return definitions
	}
	format := ""
	for _, entryID := range entryIDs {
		entry, ok := directoryViewEntry(view, entryID)
		if !ok {
			return definitions
		}
		entryFormat := entry.Capability.Qualifiers[app.CapabilityQualifierFormat]
		if len(entryIDs) > 1 && (entry.Capability.Name != app.ToolCapabilityDocumentEdit || format != "" && entryFormat != format) {
			return definitions
		}
		format = entryFormat
	}
	policy, ok := registeredAgentDocumentFormatPolicies().Format(format)
	if !ok || policy.MaterializeSchemas == nil {
		return definitions
	}
	return policy.MaterializeSchemas(definitions, view, entryIDs)
}

func projectDocumentReadCoverage(call app.ToolCall, output map[string]any) workflowprofile.DocumentReadCoverage {
	policy, ok := registeredAgentDocumentFormatPolicies().PolicyForResult(call, output)
	if !ok || policy.ProjectReadCoverage == nil {
		return workflowprofile.DocumentReadCoverage{}
	}
	return policy.ProjectReadCoverage(call, output)
}

func (r Runtime) revalidateApprovedDocumentOperation(ctx context.Context, call app.ToolCall, definition app.ToolDefinition) error {
	run, ok, err := r.store.GetRun(ctx, call.RunID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("approved DOCX mutation run is unavailable")
	}
	plan := toolPlan{
		Name: call.Tool, Args: call.Arguments, WorkflowID: call.WorkflowID, WorkflowNodeID: call.WorkflowNodeID,
		ScopeRevision: call.ScopeRevision, Capability: call.Capability,
	}
	policy, _, _, registered := agentDocumentOperationForPlan(run, definition, plan)
	if !registered || policy.RevalidateApproved == nil {
		return nil
	}
	return policy.RevalidateApproved(ctx, r, call)
}
