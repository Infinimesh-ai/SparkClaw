package gateway

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
)

// WithApprovals shares one approval service with the chat channels so that
// every entry point applies the same rules under the same per-approval lock.
func WithApprovals(service *approval.Service) Option {
	return func(s *Server) {
		if service != nil {
			s.approvals = service
		}
	}
}

func (s *Server) approvalService() *approval.Service {
	s.approvalsOnce.Do(func() {
		if s.approvals == nil {
			s.approvals = approval.NewService(s.store, serverApprovalRuntime{server: s})
		}
	})
	return s.approvals
}

// serverApprovalRuntime reads s.runtime on every call because tests and
// goal wiring replace the runtime after construction.
type serverApprovalRuntime struct{ server *Server }

func (r serverApprovalRuntime) ExecuteApprovedToolCall(ctx context.Context, approval app.Approval) (app.ToolCall, error) {
	return r.server.runtime.ExecuteApprovedToolCall(ctx, approval)
}

func (r serverApprovalRuntime) ResumeRunAfterApproval(ctx context.Context, sessionID, runID string) (agent.Result, bool, error) {
	if adapter, ok := ctx.Value(approvalBrowserKey{}).(browserautomation.Adapter); ok {
		bound := r.server.runtime.WithBrowser(adapter)
		return bound.ResumeRunAfterApproval(ctx, sessionID, runID)
	}
	return r.server.runtime.ResumeRunAfterApproval(ctx, sessionID, runID)
}

func (r serverApprovalRuntime) CompleteRunIfApprovalsResolved(ctx context.Context, runID string) error {
	if adapter, ok := ctx.Value(approvalBrowserKey{}).(browserautomation.Adapter); ok {
		bound := r.server.runtime.WithBrowser(adapter)
		return bound.CompleteRunIfApprovalsResolved(ctx, runID)
	}
	return r.server.runtime.CompleteRunIfApprovalsResolved(ctx, runID)
}

// approvalBrowserKey carries the device browser that continues a browser
// handoff decided on that device: the run resumes on the pages the device
// handed back, under a task binding of its own (the approval).
type approvalBrowserKey struct{}
