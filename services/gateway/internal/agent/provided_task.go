package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// A provided task is one JingSi Runtime execution. SparkClaw runs that single
// task: it loads no history from its own store, uses only the conversation
// background submitted with the task, and records no cross-task episode.

func providedTaskRun(run app.AgentRun) bool {
	return run.MessageContext != nil && run.MessageContext.Source.Adapter == jingsiscope.AdapterID
}

// providedInvocationHistory presents the submitted background where a
// conversation's history would be, so routing and execution resolve
// references against it. It issues no store query.
func (r Runtime) providedInvocationHistory(run app.AgentRun) invocationHistory {
	provided := run.MessageContext.ProvidedConversation
	if len(provided) == 0 {
		return invocationHistory{Selected: agentContextSnapshot{AssistantName: run.MessageContext.AssistantName}}
	}
	messages := make([]app.Message, 0, len(provided))
	for _, message := range provided {
		messages = append(messages, app.Message{
			SessionID: run.SessionID, Role: message.Role, Content: message.Content, CreatedAt: message.At,
		})
	}
	return invocationHistory{
		// Candidates are newest first, as the repository returns them.
		MessageCandidates: reverseMessages(messages),
		Selected: agentContextSnapshot{
			Messages:      recentContextMessages(messages, run.ID, defaultContextMessageLimit),
			MessageRunes:  r.contextMessageRunes(),
			Provided:      true,
			AssistantName: run.MessageContext.AssistantName,
		},
	}
}

// ToolActivity is the coarse progress of one tool call.
type ToolActivity string

const (
	ToolActivityStarted   ToolActivity = "started"
	ToolActivityCompleted ToolActivity = "completed"
	ToolActivityFailed    ToolActivity = "failed"
)

type toolActivityKey struct{}

// WithToolActivity observes the tool calls of the run executed under ctx. The
// observer receives the tool name only, never arguments or results.
func WithToolActivity(ctx context.Context, observe func(tool string, activity ToolActivity)) context.Context {
	return context.WithValue(ctx, toolActivityKey{}, observe)
}

func reportToolActivity(ctx context.Context, tool string, activity ToolActivity) {
	if observe, ok := ctx.Value(toolActivityKey{}).(func(string, ToolActivity)); ok && observe != nil {
		observe(tool, activity)
	}
}

type resumeStreamKey struct{}

// WithResumeStream streams the final answer of a run that ctx resumes after
// an approval. Without it a resumed run does not stream.
func WithResumeStream(ctx context.Context, emit StreamHandler) context.Context {
	return context.WithValue(ctx, resumeStreamKey{}, emit)
}

func resumeStream(ctx context.Context) StreamHandler {
	emit, _ := ctx.Value(resumeStreamKey{}).(StreamHandler)
	return emit
}

// ExternalSendApproval reports an approval that releases a result to an
// endpoint outside the current conversation.
func ExternalSendApproval(approval app.Approval) bool {
	return workflowprofile.CleanOptionalString(approval.Arguments["message_control_action"]) == externalSendApprovalAction
}

var errProvidedTaskEnded = errors.New("the task ended before this action was decided")

// DiscardProvidedTask withdraws the pending approvals of a provided task that
// its caller already saw end, and cancels the run that waited for them.
func (r Runtime) DiscardProvidedTask(ctx context.Context, runID string) error {
	run, found, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("load discarded run: %w", err)
	}
	if !found || !providedTaskRun(run) {
		return nil
	}
	if err := r.stopPendingApprovals(ctx, runID, errProvidedTaskEnded); err != nil {
		return err
	}
	if !runStateWaitsForOwner(run.State) {
		return nil
	}
	_, err = r.finishRun(ctx, run, runFinish{
		Label: "discarded", State: "cancelled", Summary: run.Summary, Now: time.Now().UTC(), Trail: runTrailNone,
	})
	return err
}

const reasonCapabilityNotGranted = "capability_not_granted"

// withoutUngrantedCandidates drops the routes a provided task could not start
// with its grant and returns their ids. Exposure would block such a run at its
// first stage; leaving the route out lets the model choose one that can serve
// the request. It widens nothing: exposure still checks every tool.
func (r Runtime) withoutUngrantedCandidates(run app.AgentRun, candidates []semanticrouting.Candidate) ([]semanticrouting.Candidate, []string) {
	if !providedTaskRun(run) || r.tools == nil {
		return candidates, nil
	}
	granted := r.grantedCapabilities(run)
	kept, dropped := make([]semanticrouting.Candidate, 0, len(candidates)), []string{}
	for _, candidate := range candidates {
		needed := r.firstToolRequirements(candidate)
		if len(needed) == 0 || slices.ContainsFunc(needed, func(requirement app.CapabilityRequirement) bool { return granted[requirement.Name] }) {
			kept = append(kept, candidate)
		} else {
			dropped = append(dropped, candidate.ID)
		}
	}
	return kept, dropped
}

func (r Runtime) grantedCapabilities(run app.AgentRun) map[string]bool {
	granted := map[string]bool{}
	for _, definition := range r.tools.Definitions() {
		if !jingsiRuntimeToolAuthorized(run, definition) || !r.policy.MayExpose(definition).Allowed {
			continue
		}
		for _, capability := range definition.Capabilities {
			granted[capability.Name] = true
		}
	}
	return granted
}

// firstToolRequirements reads what the first tool stage of a candidate's
// Workflow needs from the plan of a placeholder route. It is empty when no
// stage needs a tool, or when the plan depends on the real target; dispatch
// decides then.
func (r Runtime) firstToolRequirements(candidate semanticrouting.Candidate) []app.CapabilityRequirement {
	node, ok := r.capabilities.Node(candidate.Capability)
	if !ok || node.Route == nil {
		return nil
	}
	const placeholder = "https://example.com/"
	route := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: r.capabilities.Revision(),
		CapabilityPath: candidate.CapabilityPath, Facts: map[string]string{},
		Slots: app.RouteSlots{Operation: candidate.Route.Operation, FactScope: candidate.Route.FactScope, Query: placeholder},
	}
	if node.Route.RequireTarget && len(node.Route.TargetKinds) > 0 {
		route.Slots.TargetKind, route.Slots.TargetRef = node.Route.TargetKinds[0], placeholder
	}
	if node.Route.RequireLocation {
		route.Slots.Location = placeholder
	}
	for _, fact := range node.Route.RequiredFacts {
		route.Facts[fact] = placeholder
	}
	resolved, err := r.profiles.Resolve(r.capabilities, route, "candidate")
	if err != nil {
		return nil
	}
	if optional, ok := resolved.Profile.(workflowUnavailableStageProfile); ok && optional.AllowUnavailableTools() {
		return nil
	}
	for _, planned := range resolved.Plan.Nodes {
		if len(planned.InitialScope.Requirements) > 0 {
			return planned.InitialScope.Requirements
		}
	}
	return nil
}

// fitRouteToGrant adapts a decided route of a provided task to its grant.
// Weather is answered in words when the task may not write a card, and a
// request that no granted route serves says so.
func (r Runtime) fitRouteToGrant(run app.AgentRun, route *app.RouteDecision, narrowed bool) {
	if !providedTaskRun(run) || r.tools == nil {
		return
	}
	if narrowed && route.Status == app.RouteUnmatched {
		route.Reason = reasonCapabilityNotGranted
	}
	if route.Status == app.RouteMatched && route.Slots.TargetKind == string(app.TargetKindLocation) && !r.grantedCapabilities(run)[app.ToolCapabilityWeatherRender] {
		route.Slots.Format = "text"
	}
}
