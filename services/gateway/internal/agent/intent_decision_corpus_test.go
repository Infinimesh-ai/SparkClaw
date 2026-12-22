package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

var intentRoutingContextPath = filepath.Join("..", "..", "..", "..", "eval", "golden", "intent-routing-context.json")

// intentRoutingContextCase adds what the web-only corpora cannot express: the
// request source, an external MCP caller, and earlier conversation turns that
// the current request refers to.
type intentRoutingContextCase struct {
	ID                 string                `json:"id"`
	Language           string                `json:"language"`
	Source             app.MessageSourceKind `json:"source"`
	ExternalMCP        bool                  `json:"external_mcp,omitempty"`
	History            []app.Message         `json:"history,omitempty"`
	Prompt             string                `json:"prompt"`
	ExpectedCandidate  string                `json:"expected_candidate,omitempty"`
	ExpectNoClearRoute bool                  `json:"expect_no_clear_route,omitempty"`
}

type intentRoutingContextCorpus struct {
	SchemaVersion string                     `json:"schema_version"`
	Scope         string                     `json:"scope"`
	Cases         []intentRoutingContextCase `json:"cases"`
}

func loadIntentRoutingContextCorpus(t testing.TB) intentRoutingContextCorpus {
	t.Helper()
	raw, err := os.ReadFile(intentRoutingContextPath)
	if err != nil {
		t.Fatal(err)
	}
	var corpus intentRoutingContextCorpus
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&corpus); err != nil {
		t.Fatal(err)
	}
	return corpus
}

// intentDecisionEligible applies the same source and LocalMind filters as
// routeIntentWithHistory.
func intentDecisionEligible(graph *semanticrouting.Graph, source app.MessageSourceKind, externalMCP bool, content string) []semanticrouting.Candidate {
	eligible := graph.EligibleCandidates(source)
	if externalMCP || !workflowprofile.ContainsEnglishSemanticTerm(content, "localmind") {
		eligible = withoutLocalMindCandidates(eligible)
	}
	return eligible
}

func TestIntentRoutingContextCorpusIsWellFormed(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	corpus := loadIntentRoutingContextCorpus(t)
	seen := map[string]bool{}
	sources := map[app.MessageSourceKind]int{}
	multiTurn, external := 0, 0
	for _, sample := range corpus.Cases {
		if sample.ID == "" || seen[sample.ID] || strings.TrimSpace(sample.Prompt) == "" || (sample.Language != "zh" && sample.Language != "en") {
			t.Fatalf("case %q is incomplete or repeated", sample.ID)
		}
		seen[sample.ID] = true
		if (sample.ExpectedCandidate == "") == !sample.ExpectNoClearRoute {
			t.Fatalf("case %q must name either an expected candidate or no clear route", sample.ID)
		}
		if sample.ExpectedCandidate != "" {
			eligible := intentDecisionEligible(graph, sample.Source, sample.ExternalMCP, sample.Prompt)
			if !slices.ContainsFunc(eligible, func(c semanticrouting.Candidate) bool { return c.ID == sample.ExpectedCandidate }) {
				t.Fatalf("case %q expects %q, which is not eligible for its source", sample.ID, sample.ExpectedCandidate)
			}
		}
		for _, message := range sample.History {
			if (message.Role != "user" && message.Role != "assistant") || strings.TrimSpace(message.Content) == "" {
				t.Fatalf("case %q has an invalid history message %#v", sample.ID, message)
			}
		}
		sources[sample.Source]++
		if len(sample.History) > 0 {
			multiTurn++
		}
		if sample.ExternalMCP {
			external++
		}
	}
	if sources[app.MessageSourceWeb] == 0 || sources[app.MessageSourceThirdPartyDevice] == 0 || sources[app.MessageSourceTimer] == 0 || multiTurn < 10 || external == 0 {
		t.Fatalf("context corpus coverage: sources=%v multi_turn=%d external_mcp=%d", sources, multiTurn, external)
	}
}

// TestRealIntentDecisionCorpus measures the direct routing decision against
// the configured models: the held-out, McDonald's and image corpora (web, no
// history) plus the source and multi-turn context corpus. Each case runs the
// request split and then the decision on the split's business span, as
// production does, so the latency covers both calls.
func TestRealIntentDecisionCorpus(t *testing.T) {
	if os.Getenv("SPARKCLAW_RUN_REAL_INTENT_DECISION") != "1" {
		t.Skip("set SPARKCLAW_RUN_REAL_INTENT_DECISION=1 to call the configured models")
	}
	configPath := os.Getenv("SPARKCLAW_INTENT_DECISION_CONFIG")
	if configPath == "" {
		configPath = filepath.Join("..", "..", "..", "..", "configs", "sparkclaw.default.json")
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Model.Mock = false
	catalog := capability.MustDefaultCatalog()
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(catalog)
	if err != nil {
		t.Fatal(err)
	}
	router := newSemanticIntentRouter(catalog.Revision(), graph)
	runtime := Runtime{store: store.NewMemoryStore(), models: modelrouter.New(cfg), semanticRouter: router}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Minute)
	defer cancel()

	type sample struct {
		id, query, expected string
		noClearRoute        bool
		acceptNoClearRoute  bool
		source              app.MessageSourceKind
		externalMCP         bool
		history             []app.Message
		resources           []app.MessagePart
		corpus              string
	}
	samples := make([]sample, 0)
	for _, c := range loadIntentRoutingHeldout(t).Cases {
		samples = append(samples, sample{id: c.ID, query: c.Prompt, expected: c.ExpectedCandidate, noClearRoute: c.ExpectNoClearRoute, source: app.MessageSourceWeb, corpus: "heldout"})
	}
	for _, c := range loadMCDRoutingCorpus(t).Cases {
		samples = append(samples, sample{id: c.ID, query: c.Prompt, expected: c.ExpectedCandidate, source: app.MessageSourceWeb, corpus: "mcd"})
	}
	for _, c := range loadImageRoutingCorpus(t).Cases {
		samples = append(samples, sample{id: c.ID, query: c.Prompt, expected: c.ExpectedCandidate, acceptNoClearRoute: c.AcceptNoClearRoute, source: app.MessageSourceWeb, resources: imageRoutingResources(c), corpus: "image"})
	}
	for _, c := range loadIntentRoutingContextCorpus(t).Cases {
		samples = append(samples, sample{id: c.ID, query: c.Prompt, expected: c.ExpectedCandidate, noClearRoute: c.ExpectNoClearRoute, source: c.Source, externalMCP: c.ExternalMCP, history: c.History, corpus: "context"})
	}
	if only := os.Getenv("SPARKCLAW_INTENT_DECISION_CORPUS"); only != "" {
		samples = slices.DeleteFunc(samples, func(s sample) bool { return !slices.Contains(strings.Split(only, ","), s.corpus) })
	}

	type outcome struct {
		ID        string   `json:"id"`
		Corpus    string   `json:"corpus"`
		Query     string   `json:"query"`
		Expected  string   `json:"expected,omitempty"`
		NoRoute   bool     `json:"expect_no_clear_route,omitempty"`
		Verdict   string   `json:"verdict"`
		Chosen    []string `json:"chosen,omitempty"`
		Failure   string   `json:"failure,omitempty"`
		Correct   bool     `json:"correct"`
		Misroute  bool     `json:"misroute"`
		Timeout   bool     `json:"timeout"`
		SplitMS   int64    `json:"split_ms"`
		DecideMS  int64    `json:"decision_ms"`
		RoutingMS int64    `json:"routing_ms"`
	}
	outcomes := make([]outcome, len(samples))
	// Acceptance latency is single-stream; raise the concurrency only for a
	// quick accuracy pass.
	concurrency := 1
	if value, err := strconv.Atoi(os.Getenv("SPARKCLAW_INTENT_DECISION_CONCURRENCY")); err == nil && value > 0 {
		concurrency = value
	}
	calibration := router.calibration
	semaphore := make(chan struct{}, concurrency)
	var wait sync.WaitGroup
	for index, s := range samples {
		wait.Add(1)
		go func() {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			history := agentContextSnapshot{Messages: s.history}
			documents := documentworkflow.DocumentContextResolution{References: documentworkflow.DocumentReferencesFromMessageParts(s.resources)}
			promptContext := newTreeRoutingPromptContext(s.resources, history, documents)
			runID := "decision_" + s.id
			started := time.Now()
			business := s.query
			split, splitErr := runtime.splitIntentRequest(ctx, "", runID, s.query, s.source, promptContext, s.externalMCP, time.Duration(calibration.SplitTimeoutMS)*time.Millisecond)
			splitDone := time.Now()
			if splitErr == nil && strings.TrimSpace(split.BusinessSpan) != "" {
				business = strings.TrimSpace(split.BusinessSpan)
			}
			if splitErr == nil {
				promptContext.DeliveryMode, promptContext.DeliveryObjectKind, promptContext.Deferred = split.DeliveryMode, split.DeliveryObjectKind, split.Deferred
			}
			eligible := intentDecisionEligible(graph, s.source, s.externalMCP, s.query)
			result := runtime.decideIntent(ctx, "", runID, business, promptContext, s.source, eligible, false)
			done := time.Now()
			o := outcome{
				ID: s.id, Corpus: s.corpus, Query: s.query, Expected: s.expected, NoRoute: s.noClearRoute,
				Verdict: string(result.decision.Verdict), Failure: result.failure,
				SplitMS: splitDone.Sub(started).Milliseconds(), DecideMS: done.Sub(splitDone).Milliseconds(), RoutingMS: done.Sub(started).Milliseconds(),
			}
			for _, candidate := range result.decision.Candidates {
				o.Chosen = append(o.Chosen, candidate.ID)
			}
			clear := result.decision.Verdict == semanticrouting.VerdictClear
			if s.noClearRoute {
				o.Correct, o.Misroute = !clear, clear
			} else {
				o.Correct = clear && o.Chosen[0] == s.expected || !clear && s.acceptNoClearRoute
				o.Misroute = clear && o.Chosen[0] != s.expected
			}
			o.Timeout = errors.Is(splitErr, context.DeadlineExceeded) || result.failure == "decision_call_failed" && o.DecideMS >= int64(calibration.DecisionTimeoutMS)
			outcomes[index] = o
			t.Logf("case=%s corpus=%s verdict=%s chosen=%v expected=%s correct=%t split_ms=%d decision_ms=%d failure=%s", s.id, s.corpus, o.Verdict, o.Chosen, s.expected, o.Correct, o.SplitMS, o.DecideMS, o.Failure)
		}()
	}
	wait.Wait()

	correct, misroutes, timeouts := 0, 0, 0
	latencies := make([]int64, 0, len(outcomes))
	for _, o := range outcomes {
		if o.Correct {
			correct++
		}
		if o.Misroute {
			misroutes++
		}
		if o.Timeout {
			timeouts++
		}
		latencies = append(latencies, o.RoutingMS)
	}
	slices.Sort(latencies)
	percentile := func(p float64) int64 { return latencies[min(len(latencies)-1, int(p*float64(len(latencies))))] }
	total := float64(len(outcomes))
	t.Logf("intent_decision cases=%d correct=%d (%.1f%%) misroute=%d (%.1f%%) timeout=%d (%.1f%%) routing_p50_ms=%d routing_p90_ms=%d",
		len(outcomes), correct, 100*float64(correct)/total, misroutes, 100*float64(misroutes)/total, timeouts, 100*float64(timeouts)/total, percentile(0.5), percentile(0.9))
	if out := os.Getenv("SPARKCLAW_INTENT_DECISION_OUT"); out != "" {
		raw, err := json.MarshalIndent(map[string]any{"graph": graph.Revision(), "calibration": calibration.Revision, "outcomes": outcomes}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// P0b acceptance gates (docs/qwen4-model-adjustment.md section 6).
	if float64(correct)/total < 0.97 || float64(misroutes)/total > 0.01 || float64(timeouts)/total > 0.01 {
		t.Errorf("acceptance failed: correct=%d misroute=%d timeout=%d of %d", correct, misroutes, timeouts, len(outcomes))
	}
	if concurrency == 1 && percentile(0.9) > 5000 {
		t.Errorf("split plus decision p90 = %d ms, want at most 5000", percentile(0.9))
	}
}
