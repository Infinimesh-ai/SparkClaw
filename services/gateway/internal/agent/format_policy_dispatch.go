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

type (
	agentDocumentOperationPolicy      = workflowprofile.DocumentOperationPolicy
	agentDocumentFormatPolicy         = workflowprofile.DocumentFormatPolicy
	agentDocumentFormatPolicyRegistry = workflowprofile.DocumentFormatPolicyRegistry
)

var (
	agentDocumentPoliciesOnce sync.Once
	agentDocumentPolicies     agentDocumentFormatPolicyRegistry
)

func registeredAgentDocumentFormatPolicies() agentDocumentFormatPolicyRegistry {
	agentDocumentPoliciesOnce.Do(func() {
		agentDocumentPolicies = documentFormatPolicyRegistry()
	})
	return agentDocumentPolicies
}

func agentDocumentOperationForPlan(run app.AgentRun, definition app.ToolDefinition, plan toolPlan) (agentDocumentOperationPolicy, string, string, bool) {
	if plan.WorkflowID != app.WorkflowDocumentEdit || run.Workflow == nil {
		return agentDocumentOperationPolicy{}, "", "", false
	}
	routeFormat := workflowprofile.CanonicalDocumentKey(firstNonEmptyString(run.Workflow.Route.Slots.Format, run.Workflow.Route.Facts["document_format"]))
	for _, capability := range definition.Capabilities {
		format := workflowprofile.CanonicalDocumentKey(capability.Qualifiers[app.CapabilityQualifierFormat])
		operation := workflowprofile.CanonicalDocumentKey(capability.Qualifiers[app.CapabilityQualifierOperation])
		if capability.Name != plan.Capability || capability.Name != app.ToolCapabilityDocumentEdit || format == "" || operation == "" || format != routeFormat {
			continue
		}
		policy, ok := registeredAgentDocumentFormatPolicies().Operation(format, operation)
		return policy, format, operation, ok
	}
	return agentDocumentOperationPolicy{}, "", "", false
}

func scopeDocumentDirectoryEntries(route app.RouteDecision, entries []app.ToolDirectoryEntry) []app.ToolDirectoryEntry {
	policy, ok := registeredAgentDocumentFormatPolicies().PolicyForRoute(route)
	if !ok || policy.ScopeDirectory == nil {
		return entries
	}
	return policy.ScopeDirectory(route, entries)
}

func materializeDocumentOperationSchemas(definitions []app.ToolDefinition, view app.DirectoryView, entryIDs []app.ToolDirectoryEntryID) []app.ToolDefinition {
	if len(entryIDs) != 1 {
		return definitions
	}
	for _, entry := range view.Entries {
		if entry.ID != entryIDs[0] {
			continue
		}
		policy, ok := registeredAgentDocumentFormatPolicies().Format(entry.Capability.Qualifiers[app.CapabilityQualifierFormat])
		if !ok || policy.MaterializeSchemas == nil {
			return definitions
		}
		return policy.MaterializeSchemas(definitions, view, entryIDs)
	}
	return definitions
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
