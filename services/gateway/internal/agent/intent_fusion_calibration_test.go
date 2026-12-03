package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func TestRealIntentFusionAlphaCalibration(t *testing.T) {
	if os.Getenv("SPARKCLAW_RUN_REAL_INTENT_CALIBRATION") != "1" {
		t.Skip("set SPARKCLAW_RUN_REAL_INTENT_CALIBRATION=1 to call the configured models")
	}
	configPath := os.Getenv("SPARKCLAW_INTENT_CALIBRATION_CONFIG")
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
	models := modelrouter.New(cfg)
	router := newSemanticIntentRouter(catalog.Revision(), graph)
	// The held-out set plus the regression corpora run about 200 cases at
	// three in flight; allow well over the observed ~10s per case.
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Minute)
	defer cancel()
	if _, err := router.initializeEmbeddingIndex(ctx, models); err != nil {
		t.Fatal(err)
	}
	runtime := Runtime{store: store.NewMemoryStore(), models: models, semanticRouter: router}
	eligible := graph.EligibleCandidates(app.MessageSourceWeb)
	registeredCalibration := semanticrouting.DefaultCalibration()
	t.Logf("graph=%s catalog=%s calibration=%s clarify_floor=%.4f candidates=%d mock=%t", graph.Revision(), catalog.Revision(), registeredCalibration.Revision, registeredCalibration.ClarifyFloor, len(eligible), cfg.Model.Mock)

	type calibrationSample struct {
		query     string
		expected  string
		confusion string
		// noClearRoute marks requests no registered capability can serve;
		// they pass only when the router does not reach a clear verdict.
		noClearRoute bool
		// resources are current-turn uploads presented to the Tree channel.
		resources []app.MessagePart
	}
	tests := make([]calibrationSample, 0)
	for _, sample := range loadIntentRoutingHeldout(t).Cases {
		tests = append(tests, calibrationSample{query: sample.Prompt, expected: sample.ExpectedCandidate, confusion: sample.Confusion, noClearRoute: sample.ExpectNoClearRoute})
	}
	for _, sample := range loadMCDRoutingCorpus(t).Cases {
		confusion := mcdOrderCandidateID
		if sample.ExpectedCandidate == mcdOrderCandidateID {
			confusion = "conversation.answer#answer"
		}
		tests = append(tests, calibrationSample{query: sample.Prompt, expected: sample.ExpectedCandidate, confusion: confusion})
	}
	for _, sample := range loadImageRoutingCorpus(t).Cases {
		confusion := "conversation.answer#answer"
		if sample.ExpectedCandidate != "document.read#read" {
			confusion = "document.read#read"
		}
		tests = append(tests, calibrationSample{query: sample.Prompt, expected: sample.ExpectedCandidate, confusion: confusion, resources: imageRoutingResources(sample)})
	}

	type channelScores struct {
		embedding embeddingChannelResult
		tree      treeChannelResult
	}
	results := make([]channelScores, len(tests))
	// SPARKCLAW_INTENT_CALIBRATION_CONCURRENCY lowers parallel calls when the
	// Fast endpoint queues concurrent requests: three in flight have pushed
	// single ~9s Tree calls past the 30s Tree timeout.
	concurrency := 3
	if value, err := strconv.Atoi(os.Getenv("SPARKCLAW_INTENT_CALIBRATION_CONCURRENCY")); err == nil && value > 0 {
		concurrency = value
	}
	semaphore := make(chan struct{}, concurrency)
	var wait sync.WaitGroup
	for index, test := range tests {
		wait.Add(1)
		go func() {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			embeddingCh := make(chan embeddingChannelResult, 1)
			treeCh := make(chan treeChannelResult, 1)
			go func() {
				embeddingCh <- runtime.scoreEmbeddingChannel(ctx, "", fmt.Sprintf("calibration_%d", index), test.query, eligible)
			}()
			go func() {
				promptContext := newTreeRoutingPromptContext(test.resources, agentContextSnapshot{}, documentContextResolution{References: documentReferencesFromMessageParts(test.resources)})
				treeCh <- runtime.scoreTreeChannel(ctx, "", fmt.Sprintf("calibration_%d", index), test.query, promptContext, app.MessageSourceWeb, eligible)
			}()
			results[index] = channelScores{embedding: <-embeddingCh, tree: <-treeCh}
		}()
	}
	wait.Wait()
	type registeredOutcome struct {
		Query      string  `json:"query"`
		Attachment bool    `json:"attachment"`
		Expected   string  `json:"expected"`
		Top1       string  `json:"top1"`
		Top2       string  `json:"top2"`
		Score      float64 `json:"score"`
		Margin     float64 `json:"margin"`
		Verdict    string  `json:"verdict"`
		Correct    bool    `json:"correct"`
		// EmbeddingTop1 and TreeTop1 are each channel's own winner, so a
		// semantics revision can show which channel it improved.
		EmbeddingTop1 string `json:"embedding_top1"`
		TreeTop1      string `json:"tree_top1"`
	}
	outcomes := make([]registeredOutcome, 0, len(tests))
	for index, test := range tests {
		result := results[index]
		channels := map[string]semanticrouting.ChannelState{"embedding": result.embedding.state, "tree": result.tree.state}
		ranked, err := semanticrouting.RankFusion(eligible, result.embedding.evidence, result.tree.evidence, channels, registeredCalibration)
		if err != nil || len(ranked) == 0 {
			t.Fatalf("registered calibration %q: %v", test.query, err)
		}
		aboveFloor := 0
		for _, score := range ranked {
			if score.FusionScore >= registeredCalibration.ClarifyFloor {
				aboveFloor++
			}
		}
		decision, err := semanticrouting.Decide(append([]semanticrouting.CandidateScore(nil), ranked...), channels, registeredCalibration)
		if err != nil {
			t.Fatalf("decide %q: %v", test.query, err)
		}
		outcome := registeredOutcome{Query: test.query, Attachment: len(test.resources) > 0, Expected: test.expected, Top1: ranked[0].Candidate.ID,
			Score: ranked[0].FusionScore, Margin: decision.Margin, Verdict: string(decision.Verdict)}
		if len(ranked) > 1 {
			outcome.Top2 = ranked[1].Candidate.ID
		}
		outcome.Correct = outcome.Top1 == test.expected && decision.Verdict == semanticrouting.VerdictClear
		if test.noClearRoute {
			outcome.Correct = decision.Verdict != semanticrouting.VerdictClear
		}
		outcome.EmbeddingTop1, outcome.TreeTop1 = channelWinner(result.embedding.evidence), channelWinner(result.tree.evidence)
		outcomes = append(outcomes, outcome)
		t.Logf("registered_threshold query=%q attachment=%t expected=%s top1=%s score=%.4f margin=%.4f verdict=%s above_clarify_floor=%d", test.query, outcome.Attachment, test.expected, ranked[0].Candidate.ID, ranked[0].FusionScore, decision.Margin, decision.Verdict, aboveFloor)
	}
	clear, embeddingCorrect, treeCorrect, labeled := 0, 0, 0, 0
	for index, outcome := range outcomes {
		if outcome.Correct {
			clear++
		}
		if tests[index].noClearRoute {
			continue
		}
		labeled++
		if outcome.EmbeddingTop1 == outcome.Expected {
			embeddingCorrect++
		}
		if outcome.TreeTop1 == outcome.Expected {
			treeCorrect++
		}
	}
	t.Logf("registered_calibration expected_and_clear=%d/%d embedding_top1=%d/%d tree_top1=%d/%d", clear, len(outcomes), embeddingCorrect, labeled, treeCorrect, labeled)
	// SPARKCLAW_INTENT_CALIBRATION_OUT keeps the per-query outcomes so two
	// revisions of the routing semantics can be compared query by query.
	if out := os.Getenv("SPARKCLAW_INTENT_CALIBRATION_OUT"); out != "" {
		raw, err := json.MarshalIndent(map[string]any{"graph": graph.Revision(), "catalog": catalog.Revision(), "outcomes": outcomes}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	bestAlpha, bestCorrect := 0.0, -1
	for step := 0; step <= 20; step++ {
		alpha := float64(step) / 20
		correct := 0
		for index, test := range tests {
			result := results[index]
			if result.embedding.state.Status != semanticrouting.ChannelHealthy || result.tree.state.Status != semanticrouting.ChannelHealthy {
				t.Fatalf("semantic channel failed for %q: embedding=%#v tree=%#v", test.query, result.embedding.state, result.tree.state)
			}
			calibration := semanticrouting.DefaultCalibration()
			calibration.Alpha = alpha
			ranked, err := semanticrouting.RankFusion(eligible, result.embedding.evidence, result.tree.evidence, map[string]semanticrouting.ChannelState{
				"embedding": result.embedding.state,
				"tree":      result.tree.state,
			}, calibration)
			if err != nil {
				t.Fatal(err)
			}
			if !test.noClearRoute && len(ranked) > 0 && ranked[0].Candidate.ID == test.expected {
				correct++
			}
		}
		t.Logf("alpha=%.2f exact_top1=%d/%d", alpha, correct, labeled)
		if correct > bestCorrect || (correct == bestCorrect && math.Abs(alpha-0.5) < math.Abs(bestAlpha-0.5)) {
			bestAlpha, bestCorrect = alpha, correct
		}
	}

	t.Logf("best alpha=%.2f exact_top1=%d/%d", bestAlpha, bestCorrect, labeled)
	calibration := semanticrouting.DefaultCalibration()
	calibration.Alpha = bestAlpha
	for index, test := range tests {
		result := results[index]
		ranked, err := semanticrouting.RankFusion(eligible, result.embedding.evidence, result.tree.evidence, map[string]semanticrouting.ChannelState{
			"embedding": result.embedding.state,
			"tree":      result.tree.state,
		}, calibration)
		if err != nil || len(ranked) == 0 {
			t.Fatalf("rank %q: %v", test.query, err)
		}
		expectedEmbedding := result.embedding.evidence[test.expected].Score
		expectedTree := result.tree.evidence[test.expected].Score
		confusionEmbedding, confusionTree := 0.0, 0.0
		if test.confusion != "" {
			confusionEmbedding = result.embedding.evidence[test.confusion].Score
			confusionTree = result.tree.evidence[test.confusion].Score
		}
		t.Logf("query=%q expected=%s top1=%s embedding=%.4f tree=%.4f confusion=%s confusion_embedding=%.4f confusion_tree=%.4f",
			test.query, test.expected, ranked[0].Candidate.ID, expectedEmbedding, expectedTree,
			test.confusion, confusionEmbedding, confusionTree)
	}
}

// channelWinner returns the candidate with the highest score in one channel's
// evidence, breaking ties by candidate ID so reruns compare stably.
func channelWinner[E semanticrouting.EmbeddingEvidence | semanticrouting.TreeEvidence](evidence map[string]E) string {
	winner, best := "", math.Inf(-1)
	for id, item := range evidence {
		var score float64
		switch value := any(item).(type) {
		case semanticrouting.EmbeddingEvidence:
			score = value.Score
		case semanticrouting.TreeEvidence:
			score = value.Score
		}
		if score > best || (score == best && id < winner) {
			winner, best = id, score
		}
	}
	return winner
}
