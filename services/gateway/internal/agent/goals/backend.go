package goals

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

// Action is a typed goal operation that skips intent routing: requests
// from the 目标 tab, daily checks and setup (design 5.3). The goal must
// belong to the message's owner.
type Action struct {
	GoalID    string `json:"goal_id"`
	Operation string `json:"operation"`
	Trigger   string `json:"trigger"`
	// QuestionID and Answer bind an answer operation to its question.
	QuestionID string `json:"question_id,omitempty"`
	Answer     string `json:"answer,omitempty"`
	// Review is the kind of a review operation: auto, manual or close.
	Review string `json:"review,omitempty"`
}

// Backend gives the goal workflow its document store, Info search and
// the conversation side of creating a goal from the main chat.
type Backend interface {
	store.GoalRepository
	SearchInfo(ctx context.Context, query string) (websearch.Result, error)
	// CreateGoalFromChat creates a goal in setup on the device of the main
	// chat conversation sessionID, with its own conversation, and starts
	// the setup questionnaire there.
	CreateGoalFromChat(ctx context.Context, ownerID, sessionID, category, request string) (goal.Doc, error)
	// QueueGoalReview queues one hidden review run of the goal (design
	// 5.6); trigger is auto, manual or close.
	QueueGoalReview(ctx context.Context, ownerID, goalID, trigger string) error
}

// Background is what a backend knows about a goal besides its document: a
// goal another system keeps comes with that system's archive and memory.
type Background struct {
	EarlierRounds any
	Memory        string
}

// BackgroundProvider is a backend with a Background. The model reads it as
// data next to the document.
type BackgroundProvider interface {
	GoalBackground() Background
}

// EvidenceObserver is a backend that keeps what a run fetched.
type EvidenceObserver interface {
	GoalEvidenceFetched([]GoalEvidence)
}

// IsInfoQuotaError reports an Info answer that the search quota is used up.
func IsInfoQuotaError(err error) bool {
	var api *infinimeshinfo.APIError
	if errors.As(err, &api) {
		code := strings.ToUpper(api.Code)
		return api.StatusCode == 402 || strings.Contains(code, "QUOTA") || strings.Contains(code, "CREDIT") || strings.Contains(code, "INSUFFICIENT") || strings.Contains(code, "BALANCE")
	}
	text := strings.ToLower(fmt.Sprint(err))
	return err != nil && (strings.Contains(text, "quota_exceeded") || strings.Contains(text, "insufficient credit") || strings.Contains(text, "quota exhausted"))
}

// PickText is chinese for a Chinese goal, else english.
func PickText(zh bool, chinese, english string) string {
	if zh {
		return chinese
	}
	return english
}

// UpdateGoal reads the goal, computes a change and writes it; a write
// that lost a race to another writer is recomputed (at most 4 times).
func UpdateGoal(ctx context.Context, repo store.GoalRepository, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) error {
	_, err := UpdateGoalDoc(ctx, repo, ownerID, goalID, compute)
	return err
}

// UpdateGoalDoc is UpdateGoal returning the written document.
func UpdateGoalDoc(ctx context.Context, repo store.GoalRepository, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) (goal.Doc, error) {
	for attempt := 0; ; attempt++ {
		doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 10)
		if err != nil {
			return goal.Doc{}, err
		}
		if !found {
			return goal.Doc{}, goal.ErrNotFound
		}
		change, err := compute(doc)
		if err != nil {
			return goal.Doc{}, err
		}
		written, err := repo.ApplyGoalChange(ctx, ownerID, change)
		if errors.Is(err, goal.ErrConflict) && attempt < 3 {
			continue
		}
		return written, err
	}
}
