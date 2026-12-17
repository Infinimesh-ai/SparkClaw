package goals

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

// AgentBackend is the goal workflow's backend (agent.GoalBackend): the goal
// store, Info search, and creating a goal from the main chat, which needs
// the goals Service bound once it exists.
type AgentBackend struct {
	store.GoalRepository
	search  func(context.Context, string) (websearch.Result, error)
	service atomic.Pointer[Service]
	// mail and shops are the goal sources beyond Info (agent/goals
	// sources_mail.go, sources_shopping.go); bound once they exist.
	mail  atomic.Pointer[MailStore]
	shops atomic.Pointer[ProductSearcher]
}

// NewAgentBackend returns the goal workflow backend over repo and an Info
// search function.
func NewAgentBackend(repo store.GoalRepository, search func(context.Context, string) (websearch.Result, error)) *AgentBackend {
	return &AgentBackend{GoalRepository: repo, search: search}
}

// Bind gives the backend the Service that runs goal conversations.
func (b *AgentBackend) Bind(s *Service) { b.service.Store(s) }

func (b *AgentBackend) SearchInfo(ctx context.Context, query string) (websearch.Result, error) {
	if b.search == nil {
		return websearch.Result{}, errors.New("Info search is not configured")
	}
	return b.search(ctx, query)
}

// QueueGoalReview queues one hidden review run of the goal.
func (b *AgentBackend) QueueGoalReview(ctx context.Context, ownerID, goalID, trigger string) error {
	s := b.service.Load()
	if s == nil {
		return errors.New("goals are not ready")
	}
	return s.queueReview(ctx, b, ownerID, goalID, trigger)
}

func (b *AgentBackend) CreateGoalFromChat(ctx context.Context, ownerID, sessionID, category, request string) (goal.Doc, error) {
	s := b.service.Load()
	if s == nil {
		return goal.Doc{}, errors.New("goals are not ready")
	}
	deviceID := ""
	if header, found, err := s.store.SessionHeader(ctx, sessionID); err == nil && found {
		deviceID = header.OriginDeviceID
	}
	workspace := s.Workspace(ctx, ownerID)
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: ownerID, Workspace: workspace, DeviceID: deviceID, Category: category, CategoryAuto: true, Request: request}, time.Now())
	if err != nil {
		return goal.Doc{}, err
	}
	doc, err := b.ApplyGoalChange(ctx, ownerID, goal.Change{Create: true, Goal: g})
	if err != nil {
		return goal.Doc{}, err
	}
	caller := Caller{OwnerID: ownerID, DeviceID: deviceID}
	if _, err := s.triggerRun(context.WithoutCancel(ctx), caller, b, doc, goal.OperationCreate, goal.TriggerSetup, request); err != nil {
		return doc, nil
	}
	if fresh, found, err := b.GetGoal(ctx, ownerID, doc.Goal.ID, 1); err == nil && found {
		doc = fresh
	}
	return doc, nil
}
