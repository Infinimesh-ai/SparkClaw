package agent

import (
	"context"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (r Runtime) ownerIDForSession(ctx context.Context, sessionID string) (string, error) {
	if r.store != nil {
		session, ok, err := r.store.GetSession(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if ok {
			return workflowprofile.FirstNonEmptyString(strings.TrimSpace(session.OwnerID), app.DefaultOwnerID), nil
		}
	}
	return app.DefaultOwnerID, nil
}

func (r Runtime) workspaceRootForSession(ctx context.Context, sessionID string) (string, error) {
	if r.store != nil {
		session, ok, err := r.store.GetSession(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if ok && strings.TrimSpace(session.WorkspaceRoot) != "" {
			return session.WorkspaceRoot, nil
		}
	}
	if r.tools != nil {
		return r.tools.Config().Workspaces.DefaultRoot, nil
	}
	return "", nil
}
