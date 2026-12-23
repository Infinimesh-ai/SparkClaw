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
		return invocationHistory{Selected: agentContextSnapshot{AssistantName: run.MessageContext.AssistantName, OwnerName: run.MessageContext.OwnerName}}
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
			OwnerName:     run.MessageContext.OwnerName,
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
		if slices.ContainsFunc(r.requiredToolStages(candidate), func(stage []app.CapabilityRequirement) bool { return !capabilityGranted(granted, stage) }) {
			dropped = append(dropped, candidate.ID)
		} else {
			kept = append(kept, candidate)
		}
	}
	return kept, dropped
}

func (r Runtime) grantedCapabilities(run app.AgentRun) []app.CapabilityDescriptor {
	granted := []app.CapabilityDescriptor{}
	for _, definition := range r.tools.Definitions() {
		if jingsiRuntimeToolAuthorized(run, definition) && r.policy.MayExpose(definition).Allowed {
			granted = append(granted, definition.Capabilities...)
		}
	}
	return granted
}

const scheduleStageQualifier = "stage"

// capabilityGranted reports whether a granted tool meets one of the
// requirements. It compares the operation and the stage, which tell listing
// reminders from creating one; the other qualifiers, such as a file format,
// depend on the real target and are left to dispatch.
func capabilityGranted(granted []app.CapabilityDescriptor, requirements []app.CapabilityRequirement) bool {
	known := make([]app.CapabilityRequirement, 0, len(requirements))
	for _, requirement := range requirements {
		qualifiers := map[string]string{}
		for _, key := range []string{app.CapabilityQualifierOperation, scheduleStageQualifier} {
			if value, ok := requirement.Qualifiers[key]; ok {
				qualifiers[key] = value
			}
		}
		known = append(known, app.CapabilityRequirement{Name: requirement.Name, Qualifiers: qualifiers})
	}
	return slices.ContainsFunc(granted, func(capability app.CapabilityDescriptor) bool {
		return workflowprofile.MatchesAnyRequirement(capability, known)
	})
}

// requiredToolStages reads what a candidate's Workflow cannot do without from
// the plan of a placeholder route: its first tool stage and the stage that
// applies a change after finding its target. It is empty when no stage needs a
// tool, or when the plan depends on the real target; dispatch decides then.
func (r Runtime) requiredToolStages(candidate semanticrouting.Candidate) [][]app.CapabilityRequirement {
	if candidate.Capability == app.CapabilityBrowserEmail {
		// Its plan resolves only after the mailbox was admitted.
		needed := app.ToolCapabilityBrowserEmailRead
		if candidate.Route.Operation == app.RouteOperationSend {
			needed = app.ToolCapabilityBrowserEmailSend
		}
		return [][]app.CapabilityRequirement{{{Name: needed}}}
	}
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
		if len(planned.InitialScope.Requirements) == 0 {
			continue
		}
		stages := [][]app.CapabilityRequirement{planned.InitialScope.Requirements}
		for _, transition := range planned.Transitions {
			if transition.Replace != nil && slices.ContainsFunc(transition.Replace.Requirements, func(requirement app.CapabilityRequirement) bool {
				return requirement.Qualifiers[scheduleStageQualifier] == "mutate"
			}) {
				stages = append(stages, transition.Replace.Requirements)
			}
		}
		return stages
	}
	return nil
}

// fitRouteToGrant adapts a decided route of a provided task to its grant:
// weather is answered in words when the task may not write a card.
func (r Runtime) fitRouteToGrant(run app.AgentRun, route *app.RouteDecision) {
	if !providedTaskRun(run) || r.tools == nil {
		return
	}
	if route.Status == app.RouteMatched && route.Slots.TargetKind == string(app.TargetKindLocation) &&
		!capabilityGranted(r.grantedCapabilities(run), []app.CapabilityRequirement{{Name: app.ToolCapabilityWeatherRender}}) {
		route.Slots.Format = "text"
	}
}
