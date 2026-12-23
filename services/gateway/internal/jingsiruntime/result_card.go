package jingsiruntime

import (
	"context"
	"slices"
	"strings"
	"time"
)

// The result card is the summary of a finished execution that JingSi archives
// (InfiniCenter decision 0055, draft). It is written after the execution
// ended, so the owner does not wait for it: until then the result says
// result_card_pending. An execution without a card is a complete result.

const (
	CapabilityResultCard = "result_card"

	resultCardVersion    = 1
	resultCardTimeout    = 90 * time.Second
	maxCardTitleRunes    = 200
	maxCardSummaryRunes  = 2000
	maxCardItems         = 12
	maxCardItemRunes     = 300
	maxCardSubjectRunes  = 100
	maxCardSources       = 16
	maxCardSourceRefSize = 2048
)

// cardItemKinds are the memory kinds an item can become. IMMS keeps
// "conversation" for the turns themselves.
var (
	cardItemKinds   = []string{"fact", "event", "preference", "person", "project"}
	cardSourceKinds = []string{"web", "mail", "product", "file", "browser_script", "tool"}
)

type ResultCard struct {
	Version int              `json:"version"`
	Title   string           `json:"title"`
	Summary string           `json:"summary"`
	Items   []ResultCardItem `json:"items"`
	// Sources come from the recorded tool calls, never from the model.
	Sources      []ResultCardSource `json:"sources"`
	ArtifactRefs []string           `json:"artifact_refs"`
	GoalRef      string             `json:"goal_ref,omitempty"`
	// Archive reports whether the items are worth a lasting memory.
	Archive bool `json:"archive"`
}

type ResultCardItem struct {
	Kind       string     `json:"kind"`
	Statement  string     `json:"statement"`
	Subject    string     `json:"subject,omitempty"`
	OccurredAt *time.Time `json:"occurred_at,omitempty"`
	Sources    []int      `json:"sources"`
}

type ResultCardSource struct {
	Kind      string    `json:"kind"`
	Title     string    `json:"title,omitempty"`
	Ref       string    `json:"ref"`
	FetchedAt time.Time `json:"fetched_at"`
}

// CardWriter is implemented by an executor that can summarize an execution it
// finished. A nil card means there is nothing to say.
type CardWriter interface {
	WriteResultCard(ctx context.Context, input ExecutionInput, result ExecutionResult) (*ResultCard, error)
}

// BoundedCard keeps a card inside the wire bounds. An item that breaks them is
// left out; without a title or a summary there is no card.
func BoundedCard(card *ResultCard) *ResultCard {
	if card == nil {
		return nil
	}
	out := ResultCard{
		Version: resultCardVersion, Title: strings.TrimSpace(card.Title), Summary: strings.TrimSpace(card.Summary),
		Items: []ResultCardItem{}, Sources: []ResultCardSource{}, ArtifactRefs: []string{}, GoalRef: card.GoalRef,
	}
	if out.Title == "" || out.Summary == "" || !boundedText(out.Title, maxCardTitleRunes) || !boundedText(out.Summary, maxCardSummaryRunes) ||
		len(card.Sources) > maxCardSources || out.GoalRef != "" && validateToken("goal ref", out.GoalRef, 256) != nil {
		return nil
	}
	for _, source := range card.Sources {
		if !slices.Contains(cardSourceKinds, source.Kind) || source.Ref == "" || len(source.Ref) > maxCardSourceRefSize ||
			!boundedText(source.Ref, maxCardSourceRefSize) || !boundedText(source.Title, maxCardTitleRunes) || source.FetchedAt.IsZero() {
			return nil // The items point into this list by position.
		}
		source.FetchedAt = source.FetchedAt.UTC()
		out.Sources = append(out.Sources, source)
	}
	for _, item := range card.Items {
		item.Statement, item.Subject = strings.TrimSpace(item.Statement), strings.TrimSpace(item.Subject)
		if len(out.Items) == maxCardItems {
			break
		}
		if !slices.Contains(cardItemKinds, item.Kind) || item.Statement == "" || !boundedText(item.Statement, maxCardItemRunes) ||
			!boundedText(item.Subject, maxCardSubjectRunes) ||
			slices.ContainsFunc(out.Items, func(known ResultCardItem) bool { return known.Statement == item.Statement }) {
			continue
		}
		sources := []int{}
		for _, index := range item.Sources {
			if index >= 0 && index < len(out.Sources) && !slices.Contains(sources, index) {
				sources = append(sources, index)
			}
		}
		item.Sources = sources
		if item.OccurredAt != nil {
			at := item.OccurredAt.UTC()
			if item.OccurredAt = &at; at.Year() < 1970 || at.Year() > 9999 {
				item.OccurredAt = nil
			}
		}
		out.Items = append(out.Items, item)
	}
	for _, ref := range card.ArtifactRefs {
		if len(out.ArtifactRefs) < maxArtifactRefs && validateToken("artifact ref", ref, 256) == nil {
			out.ArtifactRefs = append(out.ArtifactRefs, ref)
		}
	}
	out.Archive = card.Archive && len(out.Items) > 0
	return &out
}

// startCardLocked marks a succeeded execution as waiting for its card and
// reports whether writeCard must run once the record is stored.
func (p *Provider) startCardLocked(value *record, state string) bool {
	if _, able := p.executor.(CardWriter); !able || state != "succeeded" || !value.has(CapabilityResultCard) || value.Result == nil {
		return false
	}
	value.Result.ResultCardPending = true
	return true
}

// writeCard writes the card of a finished execution in the background, one at
// a time: the owner's next task needs the model more. A card interrupted by a
// shutdown stays pending and is written after the next Start.
func (p *Provider) writeCard(executionID string) {
	p.lifecycleMu.RLock()
	lifecycle := p.lifecycle
	p.lifecycleMu.RUnlock()
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		select {
		case p.cardSem <- struct{}{}:
			defer func() { <-p.cardSem }()
		case <-lifecycle.Done():
			return
		}
		p.store.mu.Lock()
		value := p.store.byExecution[executionID]
		if value == nil || value.Result == nil || !value.Result.ResultCardPending {
			p.store.mu.Unlock()
			return
		}
		input := ExecutionInput{
			ExecutionID: executionID, Authorization: value.Authorization, Goal: value.Submit.Goal,
			Budget: value.Submit.Budget, Context: value.Submit.ContextPackage, GoalRun: value.Submit.GoalRun,
		}
		result := *value.Result
		p.store.mu.Unlock()

		ctx, cancel := context.WithTimeout(lifecycle, resultCardTimeout)
		card, err := p.executor.(CardWriter).WriteResultCard(ctx, input, result)
		cancel()
		if lifecycle.Err() != nil {
			return
		}
		if card = BoundedCard(card); err != nil {
			card = nil
		}
		p.store.mu.Lock()
		defer p.store.mu.Unlock()
		if value = p.store.byExecution[executionID]; value == nil || value.Result == nil {
			return
		}
		// Status readers hold no reference to the old value.
		result = *value.Result
		result.ResultCard, result.ResultCardPending = card, false
		value.Result = &result
		if err := p.store.persistLocked(value); err != nil {
			p.logPersistFailure("result_card", executionID, err)
		}
		// The error may quote the model, so only its presence is logged.
		p.logger.Info("jingsi runtime result card finished", "execution_id", executionID, "written", card != nil, "failed", err != nil)
	}()
}
