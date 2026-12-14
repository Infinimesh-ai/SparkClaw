package gateway

import (
	"context"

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
	return r.server.runtime.ResumeRunAfterApproval(ctx, sessionID, runID)
}

func (r serverApprovalRuntime) CompleteRunIfApprovalsResolved(ctx context.Context, runID string) error {
	return r.server.runtime.CompleteRunIfApprovalsResolved(ctx, runID)
}
