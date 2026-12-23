package jingsiruntime

import (
	"context"
	"errors"
	"net/http"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// maxGoalHandoffBytes bounds one whole goal with all its records.
const maxGoalHandoffBytes = 64 << 20

// GoalHandoff gives the goals SparkClaw kept so far to the caller, once.
type GoalHandoff interface {
	HandoffGoals(ctx context.Context) ([]GoalHandoffItem, error)
	MoveGoal(ctx context.Context, id string, moved bool) (goal.Doc, error)
	PurgeMovedGoal(ctx context.Context, id string) error
}

type GoalHandoffItem struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Moved bool   `json:"moved"`
}

type goalHandoffRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct {
		GoalID string `json:"goal_id,omitempty"`
		Moved  *bool  `json:"moved,omitempty"`
	} `json:"payload"`
}

// BindGoals enables the goals:* actions. Without it they do not exist.
func (p *Provider) BindGoals(goals GoalHandoff) {
	if p != nil && goals != nil {
		p.goals.Store(&goals)
	}
}

func (p *Provider) handoffGoals(w http.ResponseWriter, request *http.Request) {
	bound := p.goals.Load()
	if bound == nil {
		writeProblem(w, http.StatusNotFound, "request_route", "not_found", false, 0)
		return
	}
	kind := map[string]string{"/v1/goals:list": "goals.list", "/v1/goals:move": "goals.move", "/v1/goals:purge": "goals.purge"}[request.URL.Path]
	var value goalHandoffRequest
	if err := decodeRequest(request, &value); err != nil || validateCommon(value.Protocol, value.Kind, kind+".request", value.RequestID, value.Authorization) != nil ||
		kind != "goals.list" && validateToken("goal id", value.Payload.GoalID, 256) != nil || (kind == "goals.move") != (value.Payload.Moved != nil) {
		writeProblem(w, http.StatusBadRequest, safeRequestID(value.RequestID), "invalid_request", false, 0)
		return
	}
	if !value.Authorization.DeadlineAt.After(p.now().UTC()) {
		writeProblem(w, http.StatusForbidden, value.RequestID, "permission_denied", false, 0)
		return
	}
	payload := map[string]any{}
	var err error
	switch kind {
	case "goals.list":
		var items []GoalHandoffItem
		items, err = (*bound).HandoffGoals(request.Context())
		payload["goals"] = append([]GoalHandoffItem{}, items...)
	case "goals.move":
		var doc goal.Doc
		doc, err = (*bound).MoveGoal(request.Context(), value.Payload.GoalID, *value.Payload.Moved)
		payload["document"] = doc
	case "goals.purge":
		err = (*bound).PurgeMovedGoal(request.Context(), value.Payload.GoalID)
	}
	switch {
	case err == nil:
		writeBounded(w, http.StatusOK, map[string]any{
			"protocol": Protocol, "kind": kind + ".result", "request_id": value.RequestID, "payload": payload,
		}, maxGoalHandoffBytes)
	case errors.Is(err, goal.ErrNotFound):
		writeProblem(w, http.StatusNotFound, value.RequestID, "not_found", false, 0)
	case errors.Is(err, goal.ErrRunning):
		writeProblem(w, http.StatusConflict, value.RequestID, "goal_running", true, 5000)
	case errors.Is(err, goal.ErrStateConflict):
		writeProblem(w, http.StatusConflict, value.RequestID, "goal_state_conflict", false, 0)
	default:
		p.logger.Error("jingsi runtime goal handoff failed", "action", kind, "goal_id", value.Payload.GoalID)
		writeProblem(w, http.StatusServiceUnavailable, value.RequestID, "runtime_unavailable", true, 1000)
	}
}
