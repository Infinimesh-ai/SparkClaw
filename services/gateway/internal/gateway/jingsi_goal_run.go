package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	agentgoals "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

// jingSiGoalRound is the goal workflow's backend for one round of a goal
// JingSi keeps. The document lives in memory for the round; searches and
// product prices come from this process's own sources when the grant covers
// them, mail only from what the submit carried.
type jingSiGoalRound struct {
	*store.GoalDocument
	input      jingsiruntime.GoalRunInput
	memory     string
	before     goal.Doc
	sessionID  string
	sources    agent.GoalBackend
	mayNetwork bool

	mu       sync.Mutex
	searches map[string]websearch.Result
	products map[string]agentgoals.GoalProductResult
	evidence []jingsiruntime.GoalEvidence
	review   string
}

var (
	_ agent.GoalBackend              = (*jingSiGoalRound)(nil)
	_ agentgoals.GoalMailReader      = (*jingSiGoalRound)(nil)
	_ agentgoals.GoalProductSearcher = (*jingSiGoalRound)(nil)
	_ agentgoals.BackgroundProvider  = (*jingSiGoalRound)(nil)
	_ agentgoals.EvidenceObserver    = (*jingSiGoalRound)(nil)
)

const (
	goalEvidencePerSearch = 5
	goalExcerptRunes      = 1000
	goalMailBodyRunes     = 20000
)

func (e jingSiAgentExecutor) newGoalRound(ctx context.Context, input jingsiruntime.ExecutionInput, sessionID string) (*jingSiGoalRound, error) {
	doc, err := input.GoalRun.Doc()
	if err != nil {
		return nil, errors.New("goal document is unreadable")
	}
	g := &doc.Goal
	g.OwnerID, g.DeviceID, g.CreatedDeviceID, g.ReminderID, g.CurrentSessionID = app.DefaultOwnerID, "", "", "", sessionID
	g.Workspace = ownerWorkspaceRoot(ctx, e.repository, app.DefaultOwnerID, e.defaultRoot)
	g.Flags.Moved = false
	now := time.Now().UTC()
	doc.Sessions = nil
	if sessionID != "" {
		// The setup card is attached to the conversation it is shown in.
		doc.Sessions = []goal.SessionLink{{GoalID: g.ID, SessionID: sessionID, State: goal.SessionCurrent, CreatedAt: now, UpdatedAt: now}}
	}
	round := &jingSiGoalRound{
		GoalDocument: store.NewGoalDocument(doc), input: *input.GoalRun, sessionID: sessionID, sources: e.runtime.GoalBackend(),
		mayNetwork: slices.Contains(input.Authorization.ToolScope, toolspec.WebSearch) && len(input.Authorization.NetworkScope) > 0,
		searches:   map[string]websearch.Result{}, products: map[string]agentgoals.GoalProductResult{},
	}
	if input.Memory != nil {
		round.memory = input.Memory.Summary
	}
	round.before = round.Document()
	return round, nil
}

func (b *jingSiGoalRound) action() agent.GoalAction {
	return agent.GoalAction{
		GoalID: b.before.Goal.ID, Operation: b.input.Operation, Trigger: b.input.Trigger,
		QuestionID: b.input.QuestionID, Answer: b.input.Answer, Review: b.input.Review,
	}
}

func (b *jingSiGoalRound) SearchInfo(ctx context.Context, query string) (websearch.Result, error) {
	if b.sources == nil || !b.mayNetwork {
		return websearch.Result{}, errors.New("web search is not granted")
	}
	result, err := b.sources.SearchInfo(ctx, query)
	if err == nil {
		b.mu.Lock()
		b.searches[query] = result
		b.mu.Unlock()
	}
	return result, err
}

func (b *jingSiGoalRound) GoalShoppingReady() bool {
	shops, ok := b.sources.(agentgoals.GoalProductSearcher)
	return ok && b.mayNetwork && shops.GoalShoppingReady()
}

func (b *jingSiGoalRound) SearchGoalProduct(ctx context.Context, platform string, q goal.ProductQuery, limit int) (agentgoals.GoalProductResult, error) {
	if !b.GoalShoppingReady() {
		return agentgoals.GoalProductResult{}, errors.New("product search is not available")
	}
	result, err := b.sources.(agentgoals.GoalProductSearcher).SearchGoalProduct(ctx, platform, q, limit)
	if err == nil && result.SearchURL != "" {
		b.mu.Lock()
		b.products[result.SearchURL] = result
		b.mu.Unlock()
	}
	return result, err
}

func (b *jingSiGoalRound) GoalMailReady() bool { return len(b.input.Mail) > 0 }

func (b *jingSiGoalRound) SearchGoalMail(_ context.Context, _, keyword string, limit int) ([]agentgoals.GoalMail, error) {
	out := []agentgoals.GoalMail{}
	seen := map[string]bool{}
	for _, item := range b.input.Mail {
		for _, mail := range item.Mails {
			if len(out) == limit || seen[mail.RecordID] || !strings.Contains(strings.ToLower(mail.Subject+"\n"+mail.From), strings.ToLower(keyword)) {
				continue
			}
			seen[mail.RecordID] = true
			out = append(out, jingSiGoalMail(mail, false))
		}
	}
	return out, nil
}

func (b *jingSiGoalRound) ReadGoalMail(_ context.Context, _, id string) (agentgoals.GoalMail, error) {
	for _, item := range b.input.Mail {
		for _, mail := range item.Mails {
			if mail.RecordID == id && mail.Body != "" {
				return jingSiGoalMail(mail, true), nil
			}
		}
	}
	return agentgoals.GoalMail{}, errors.New("mail body was not provided")
}

func jingSiGoalMail(mail jingsiruntime.GoalMail, body bool) agentgoals.GoalMail {
	out := agentgoals.GoalMail{ID: mail.RecordID, From: mail.From, Subject: mail.Subject, ArrivedAt: mail.ArrivedAt.UTC().Format(time.RFC3339), Summary: mail.Summary}
	if body {
		out.Body = firstRunesOf(mail.Body, goalMailBodyRunes)
	}
	return out
}

func (b *jingSiGoalRound) CreateGoalFromChat(context.Context, string, string, string, string) (goal.Doc, error) {
	return goal.Doc{}, errors.New("JingSi creates goals")
}

// QueueGoalReview passes the wish for a review on; JingSi schedules it.
func (b *jingSiGoalRound) QueueGoalReview(_ context.Context, _, _, trigger string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.review != goal.ReviewClose {
		b.review = trigger
	}
	return nil
}

func (b *jingSiGoalRound) GoalBackground() agentgoals.Background {
	out := agentgoals.Background{Memory: b.memory}
	if len(b.input.History) > 0 {
		out.EarlierRounds = b.input.History
	}
	return out
}

// GoalEvidenceFetched keeps excerpts of what the round read, by watch item.
func (b *jingSiGoalRound) GoalEvidenceFetched(fetched []agentgoals.GoalEvidence) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now().UTC()
	add := func(items []string, source, title, ref, fetchedAt, excerpt string) {
		at, err := time.Parse(time.RFC3339, fetchedAt)
		if err != nil {
			at = now
		}
		if ref != "" {
			b.evidence = append(b.evidence, jingsiruntime.GoalEvidence{
				ItemIDs: append([]string{}, items...), Source: source, Title: firstRunesOf(title, cardTitleRunes), Ref: ref,
				FetchedAt: at.UTC(), Excerpt: firstRunesOf(excerpt, goalExcerptRunes),
			})
		}
	}
	for _, item := range fetched {
		if result, ok := b.searches[item.Query]; ok {
			listed := 0
			for _, source := range result.Sources {
				if ref := cardReference("web", source.URL); ref != "" && listed < goalEvidencePerSearch {
					listed++
					add(item.ItemIDs, "web", source.Title, ref, cmp.Or(source.RetrievedAt, result.RetrievedAt), strings.Join(source.Snippets, "\n"))
				}
			}
			continue
		}
		for _, provenance := range item.Provenance {
			result, ok := b.products[provenance.URL]
			if !ok {
				continue
			}
			listings := []string{}
			for _, product := range result.Items[:min(len(result.Items), goalEvidencePerSearch)] {
				listings = append(listings, strings.TrimSpace(strings.Join([]string{product.Title, product.PriceText, product.PriceLabel, product.Shop}, " ")))
			}
			add(item.ItemIDs, "product", result.Platform+": "+result.Query, cardReference("product", result.SearchURL), result.ObservedAt, strings.Join(listings, "\n"))
		}
	}
	read := map[string]bool{}
	for _, item := range fetched {
		for _, id := range item.ItemIDs {
			read[id] = true
		}
	}
	for _, item := range b.input.Mail {
		if watch, ok := b.before.WatchItem(item.ItemID); !ok || !read[item.ItemID] || watch.ChannelOf() != goal.ChannelMail {
			continue
		}
		for _, mail := range item.Mails {
			add([]string{item.ItemID}, "mail", mail.Subject, mail.RecordID, "", cmp.Or(mail.Summary, mail.Body))
		}
	}
}

// output is what the round changed in the document it was given.
func (b *jingSiGoalRound) output() (*jingsiruntime.GoalRunOutput, error) {
	after := b.Document()
	out, err := jingsiruntime.DiffGoal(b.before, after)
	if err != nil {
		return nil, err
	}
	for _, item := range out.Items {
		// The App opens the file through the link surface.
		var path string
		if item.Kind == "object" && json.Unmarshal(item.To["path"], &path) == nil && path != "" {
			item.To["object_id"], _ = json.Marshal(linkWorkspaceObjectID("", path))
		}
	}
	if link, ok := after.Session(b.sessionID); ok && len(link.Cards) > 0 {
		out.Card = link.Cards[len(link.Cards)-1].Card
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out.Review, out.Evidence = b.review, b.evidence
	return out, nil
}

// takeGoalNotes is the round that keeps the points of a conversation about to
// leave. It has no answer, so it opens no session and no run.
func (e jingSiAgentExecutor) takeGoalNotes(ctx context.Context, input jingsiruntime.ExecutionInput, background jingsiruntime.ContextPackage) (jingsiruntime.ExecutionOutput, error) {
	round, err := e.newGoalRound(ctx, input, "")
	if err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	if err := e.runtime.WithGoals(round).RunProvidedGoalNote(ctx, app.DefaultOwnerID, round.before.Goal.ID, providedConversation(background.RecentMessages)); err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	changes, err := round.output()
	if err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	return jingsiruntime.ExecutionOutput{State: "succeeded", GoalRun: changes}, nil
}

// goalCardSources are the sources of a goal round's result card.
func goalCardSources(evidence []jingsiruntime.GoalEvidence) []jingsiruntime.ResultCardSource {
	out := []jingsiruntime.ResultCardSource{}
	seen := map[string]bool{}
	for _, item := range evidence {
		if key := item.Source + "\x00" + item.Ref; len(out) < cardSources && !seen[key] {
			seen[key] = true
			out = append(out, jingsiruntime.ResultCardSource{Kind: item.Source, Title: item.Title, Ref: item.Ref, FetchedAt: item.FetchedAt})
		}
	}
	return out
}

// jingSiGoalHandoff gives the default owner's goals to JingSi.
type jingSiGoalHandoff struct{ server *Server }

func (h jingSiGoalHandoff) HandoffGoals(ctx context.Context) ([]jingsiruntime.GoalHandoffItem, error) {
	docs, err := h.server.store.ListGoals(ctx, app.DefaultOwnerID)
	if err != nil {
		return nil, err
	}
	out := []jingsiruntime.GoalHandoffItem{}
	for _, doc := range docs {
		out = append(out, jingsiruntime.GoalHandoffItem{ID: doc.Goal.ID, State: doc.Goal.State, Moved: doc.Goal.Flags.Moved})
	}
	return out, nil
}

func (h jingSiGoalHandoff) MoveGoal(ctx context.Context, id string, moved bool) (goal.Doc, error) {
	doc, err := h.server.goalService().Move(ctx, app.DefaultOwnerID, id, moved)
	if err != nil {
		return goal.Doc{}, err
	}
	// Paths of this machine and conversations stay here.
	doc.Goal.Workspace, doc.Sessions = "", []goal.SessionLink{}
	for index := range doc.Objects {
		doc.Objects[index].ObjectID = linkWorkspaceObjectID("", doc.Objects[index].Path)
	}
	return doc, nil
}

func (h jingSiGoalHandoff) PurgeMovedGoal(ctx context.Context, id string) error {
	return h.server.goalService().PurgeMoved(ctx, app.DefaultOwnerID, id)
}
