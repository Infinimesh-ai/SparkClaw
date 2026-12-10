package gateway

import (
	"context"
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Session rename and delete rules shared by the host WebChat (HTTP) and the
// link layer. Entries resolve the session with their own visibility rules
// and map these errors onto their protocol.
var (
	errSessionBusy       = errors.New("a message is running in this conversation")
	errSessionManagedMCP = errors.New("MCP conversations are managed by the MCP binding")
	errSessionTitleEmpty = errors.New("title is required")
)

// sessionRunning reports whether a message is executing in the session on
// either entry.
func (s *Server) sessionRunning(sessionID string) bool {
	if s.link != nil && s.link.runs.running(sessionID) {
		return true
	}
	if value, ok := s.sessionMessageAdmissions.Load(strings.TrimSpace(sessionID)); ok {
		if admission, ok := value.(interface{ Load() bool }); ok && admission.Load() {
			return true
		}
	}
	return false
}

// renameSession applies the rename rules to an already visible session.
func (s *Server) renameSession(ctx context.Context, session app.Session, title string) (app.Session, error) {
	if session.Source == "mcp" {
		return app.Session{}, errSessionManagedMCP
	}
	if strings.TrimSpace(title) == "" {
		return app.Session{}, errSessionTitleEmpty
	}
	return s.store.UpdateSessionTitle(ctx, session.ID, title)
}

// sessionDeletion is the result of deleteVisibleSession. Noting means a
// goal conversation is first being summarized into its goal's notes and is
// deleted afterwards (goals design 5.5).
type sessionDeletion struct {
	Session app.Session
	Noting  bool
}

// deleteVisibleSession applies the delete rules to an already visible
// session: it refuses running and MCP conversations, lets a goal
// conversation finish into its goal first, and removes uploaded
// attachments with the conversation (link design 3.10).
func (s *Server) deleteVisibleSession(ctx context.Context, ownerID string, session app.Session) (sessionDeletion, error) {
	if session.Source == "mcp" {
		return sessionDeletion{}, errSessionManagedMCP
	}
	if s.sessionRunning(session.ID) {
		return sessionDeletion{}, errSessionBusy
	}
	if handled, err := s.goalSessionLeaving(ctx, ownerID, session.ID, true); handled {
		if err != nil {
			return sessionDeletion{}, err
		}
		return sessionDeletion{Session: session, Noting: true}, nil
	}
	objects := s.linkSessionUploads(ctx, session.ID)
	deleted, err := s.store.DeleteSession(ctx, session.ID)
	if err != nil {
		return sessionDeletion{}, err
	}
	for _, path := range objects {
		_ = removeFileQuiet(path)
	}
	if s.link != nil && s.link.push != nil {
		s.link.push.forgetSession(session.ID)
	}
	return sessionDeletion{Session: deleted}, nil
}
