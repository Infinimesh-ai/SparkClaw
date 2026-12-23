package jingsiruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type cardExecutor struct {
	stepExecutor
	write func(context.Context, ExecutionInput, ExecutionResult) (*ResultCard, error)
}

func (e *cardExecutor) WriteResultCard(ctx context.Context, input ExecutionInput, result ExecutionResult) (*ResultCard, error) {
	return e.write(ctx, input, result)
}

func answers(text string) func(context.Context, ExecutionInput) (ExecutionOutput, error) {
	return func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "succeeded", Summary: text}, nil
	}
}

func testCard() *ResultCard {
	return &ResultCard{Title: "Parking", Summary: "Noted the parking spot.", Archive: true, Items: []ResultCardItem{
		{Kind: "fact", Statement: "The car is parked at B2-853.", Subject: "car", Sources: []int{0, 0, 7}},
	}, Sources: []ResultCardSource{{Kind: "tool", Ref: "notes.read", FetchedAt: time.Now()}}}
}

// card polls until the card is no longer pending.
func (f *runtimeFixture) card() (map[string]any, map[string]any) {
	f.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		result := f.wait("succeeded")["result"].(map[string]any)
		if result["result_card_pending"] == nil {
			card, _ := result["result_card"].(map[string]any)
			return card, result
		}
	}
	f.Fatal("the result card stayed pending")
	return nil, nil
}

func TestResultCardFollowsTheResult(t *testing.T) {
	release := make(chan struct{})
	executor := &cardExecutor{stepExecutor: stepExecutor{execute: answers("done")}, write: func(context.Context, ExecutionInput, ExecutionResult) (*ResultCard, error) {
		<-release
		return testCard(), nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest(CapabilityResultCard))
	// The owner's answer does not wait for the card.
	if result := f.wait("succeeded")["result"].(map[string]any); result["summary"] != "done" || result["result_card_pending"] != true || result["result_card"] != nil {
		t.Fatalf("result before the card = %v", result)
	}
	close(release)
	card, result := f.card()
	if card["title"] != "Parking" || card["archive"] != true || card["version"] != float64(1) || result["summary"] != "done" {
		t.Fatalf("result with a card = %v", result)
	}
	item := card["items"].([]any)[0].(map[string]any)
	if sources := item["sources"].([]any); len(sources) != 1 || sources[0] != float64(0) {
		t.Fatalf("item sources = %v", sources)
	}
}

func TestResultCardIsOnlyForThoseWhoAskAndSucceed(t *testing.T) {
	writes := 0
	executor := &cardExecutor{stepExecutor: stepExecutor{execute: answers("done")}, write: func(context.Context, ExecutionInput, ExecutionResult) (*ResultCard, error) {
		writes++
		return testCard(), nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest(CapabilityDelta))
	if card, _ := f.card(); card != nil || writes != 0 {
		t.Fatalf("card without the capability = %v, writes %d", card, writes)
	}
	executor.execute = func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "failed"}, nil
	}
	f = startFixture(t, t.TempDir(), executor)
	f.submit(extendedRequest(CapabilityResultCard))
	if result := f.wait("failed")["result"].(map[string]any); result["result_card_pending"] != nil || writes != 0 {
		t.Fatalf("failed result = %v, writes %d", result, writes)
	}
	// An executor that writes none leaves a complete result.
	f = startFixture(t, t.TempDir(), &stepExecutor{execute: answers("done")})
	f.submit(extendedRequest(CapabilityResultCard))
	if card, _ := f.card(); card != nil {
		t.Fatalf("card = %v", card)
	}
}

func TestFailedResultCardLeavesTheResult(t *testing.T) {
	f := startFixture(t, t.TempDir(), &cardExecutor{stepExecutor: stepExecutor{execute: answers("done")}, write: func(context.Context, ExecutionInput, ExecutionResult) (*ResultCard, error) {
		return testCard(), errors.New("model unavailable")
	}})
	f.submit(extendedRequest(CapabilityResultCard))
	if card, result := f.card(); card != nil || result["summary"] != "done" {
		t.Fatalf("result = %v", result)
	}
}

func TestPendingResultCardIsWrittenAfterARestart(t *testing.T) {
	dir := t.TempDir()
	executor := &cardExecutor{stepExecutor: stepExecutor{execute: answers("done")}, write: func(context.Context, ExecutionInput, ExecutionResult) (*ResultCard, error) {
		return testCard(), nil
	}}
	first, err := New(Config{StateDir: dir, BearerToken: "runtime-secret-token", MaxConcurrent: 1}, executor)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	request := extendedRequest(CapabilityResultCard)
	value := &record{
		Version: 1, Kind: recordBound, CallerID: "jingsi-service-v1", RequestKey: "key", Authorization: request.Authorization, AuthorizationHash: "a",
		SemanticHash: "s", Submit: &request.Payload, ExecutionID: "execution_1", State: "succeeded", AcceptedAt: &now, UpdatedAt: now, CompletedAt: &now,
		Capabilities: []string{CapabilityResultCard}, Result: &ExecutionResult{Outcome: "succeeded", CompletedAt: now, Summary: "done", ResultCardPending: true},
	}
	if err = first.store.persistLocked(value); err != nil {
		t.Fatal(err)
	}
	second, err := New(Config{StateDir: dir, BearerToken: "runtime-secret-token", MaxConcurrent: 1}, executor)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	second.Start(ctx)
	if err = second.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if result := second.store.byExecution["execution_1"].Result; result.ResultCardPending || result.ResultCard == nil {
		t.Fatalf("result after the restart = %+v", result)
	}
}

func TestBoundedCard(t *testing.T) {
	card := testCard()
	card.Items = append(card.Items,
		ResultCardItem{Kind: "conversation", Statement: "a kind of its own"},
		ResultCardItem{Kind: "fact", Statement: strings.Repeat("长", maxCardItemRunes+1)},
		ResultCardItem{Kind: "fact", Statement: "The car is parked at B2-853."},
		ResultCardItem{Kind: "preference", Statement: "Likes tea."})
	if out := BoundedCard(card); len(out.Items) != 2 || out.Items[1].Kind != "preference" || !out.Archive {
		t.Fatalf("items = %+v", out.Items)
	}
	card = testCard()
	card.Items = nil
	if out := BoundedCard(card); out.Archive {
		t.Fatal("a card without items asks to be archived")
	}
	for name, change := range map[string]func(*ResultCard){
		"no title": func(card *ResultCard) { card.Title = " " }, "no summary": func(card *ResultCard) { card.Summary = "" },
		"long summary": func(card *ResultCard) { card.Summary = strings.Repeat("长", maxCardSummaryRunes+1) },
		"bad source":   func(card *ResultCard) { card.Sources[0].Kind = "rumour" },
	} {
		card = testCard()
		if change(card); BoundedCard(card) != nil {
			t.Errorf("%s: the card was kept", name)
		}
	}
}
