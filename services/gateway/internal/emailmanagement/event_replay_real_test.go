package emailmanagement

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// TestEmailEventReplayRealModel replays recorded production analysis inputs
// (classification subject/body stages and assignment) against the configured
// real model with the live event policy, and scores them against owner labels.
// The replay directory is private owner data and never part of the repository:
//
//	index.json  {"<mail id>": {"classification:subject": "<rel>", "classification:body": "<rel>", "assignment:": "<rel>"}}
//	labels.json {"<mail id>": {"categories": ["notification/general", ...], "scope": "single_event|single_event_new|", "note": "group"}}
//	a/<rel>     recorded artifacts ({"analysis": AnalysisInput, ...})
func TestEmailEventReplayRealModel(t *testing.T) {
	dir := os.Getenv("SPARKCLAW_EMAIL_REPLAY_DIR")
	if dir == "" {
		t.Skip("opt-in replay of recorded email analysis inputs")
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model.Mock {
		t.Fatal("mock profile cannot qualify semantics")
	}
	var index map[string]map[string]string
	var labels map[string]struct {
		Categories []string `json:"categories"`
		Scope      string   `json:"scope"`
		Note       string   `json:"note"`
	}
	readJSON := func(name string, into any) {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, into); err != nil {
			t.Fatal(err)
		}
	}
	readJSON("index.json", &index)
	readJSON("labels.json", &labels)
	load := func(rel string) (AnalysisInput, bool) {
		if rel == "" {
			return AnalysisInput{}, false
		}
		var artifact struct {
			Analysis AnalysisInput `json:"analysis"`
		}
		raw, err := os.ReadFile(filepath.Join(dir, "a", rel))
		if err != nil || json.Unmarshal(raw, &artifact) != nil {
			return AnalysisInput{}, false
		}
		artifact.Analysis.PolicyVersion = analysisPromptVersion
		// Recorded inputs predate current_evidence_refs; the first evidence
		// entry is always the current mail (the analyzer's own validation rule).
		if a := &artifact.Analysis; len(a.CurrentEvidenceRefs) == 0 && len(a.Evidence) > 0 {
			if k := strings.LastIndex(a.Evidence[0].Ref, ":"); k > 0 {
				for _, e := range a.Evidence {
					if strings.HasPrefix(e.Ref, a.Evidence[0].Ref[:k+1]) {
						a.CurrentEvidenceRefs = append(a.CurrentEvidenceRefs, e.Ref)
					}
				}
			}
		}
		return artifact.Analysis, true
	}
	recorder := &semanticRecordingClient{modelClient: modelrouter.New(cfg), outputs: map[string]string{}}
	analyzer := NewModelAnalyzer(recorder)
	type result struct {
		ID       string `json:"id"`
		Note     string `json:"note"`
		Subject  string `json:"subject"`
		Expected string `json:"expected"`
		Category string `json:"category"`
		Stage    string `json:"stage"`
		Scope    string `json:"scope,omitempty"`
		Action   string `json:"action,omitempty"`
		Reason   string `json:"reason,omitempty"`
		CatOK    bool   `json:"category_ok"`
		ScopeOK  bool   `json:"scope_ok"`
		Error    string `json:"error,omitempty"`
		Raw      string `json:"raw,omitempty"`
	}
	ids := make([]string, 0, len(labels))
	for id := range labels {
		if index[id] != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if limit := os.Getenv("SPARKCLAW_EMAIL_REPLAY_ONLY"); limit != "" {
		ids = slices.DeleteFunc(ids, func(id string) bool { return !strings.Contains(limit, labels[id].Note) })
	}
	results := make([]result, len(ids))
	queue := make(chan int)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				id := ids[i]
				label := labels[id]
				r := result{ID: id, Note: label.Note, Expected: strings.Join(label.Categories, "|"), CatOK: true, ScopeOK: true}
				subject, hasSubject := load(index[id]["classification:subject"])
				body, hasBody := load(index[id]["classification:body"])
				if hasSubject || hasBody {
					r.Subject = subject.Subject + body.Subject
					var out AnalysisOutput
					var err error
					finished := false
					if hasSubject {
						subject.ClassificationStage = "subject"
						out, err = analyzer.Analyze(t.Context(), subject)
						r.Stage = "subject"
						finished = err == nil && out.Category == "interaction" && !out.Uncertainty
					}
					if !finished && hasBody && err == nil {
						body.ClassificationStage = "body"
						out, err = analyzer.Analyze(t.Context(), body)
						r.Stage = "body"
					}
					if err != nil {
						r.Error = err.Error()
						recorder.mu.Lock()
						r.Raw = recorder.outputs[id]
						recorder.mu.Unlock()
						r.CatOK = false
					} else {
						r.Category = out.Category
						if out.Category == "notification" {
							r.Category += "/" + out.NotificationSubtype
						}
						r.CatOK = slices.Contains(label.Categories, r.Category)
					}
				}
				if assignment, ok := load(index[id]["assignment:"]); ok && label.Scope != "" {
					out, err := analyzer.Analyze(t.Context(), assignment)
					if err != nil {
						r.Error += " assignment:" + err.Error()
						recorder.mu.Lock()
						r.Raw += " | " + recorder.outputs[id]
						recorder.mu.Unlock()
						r.ScopeOK = false
					} else {
						r.Scope, r.Action, r.Reason = out.EventScope, out.Action, out.Reason
						r.ScopeOK = out.EventScope == "single_event" && out.Action != "pending"
						if label.Scope == "single_event_new" {
							// Each automated run is its own occurrence: joining another run is wrong.
							r.ScopeOK = r.ScopeOK && out.Action == "new"
						}
					}
				}
				results[i] = r
			}
		}()
	}
	for i := range ids {
		queue <- i
	}
	close(queue)
	wg.Wait()
	groups := map[string][2]int{}
	scopes := map[string][2]int{}
	catOK, scopeOK, scopeTotal := 0, 0, 0
	for _, r := range results {
		g := groups[r.Note]
		g[1]++
		if r.CatOK {
			g[0]++
			catOK++
		}
		groups[r.Note] = g
		if r.Scope != "" || strings.Contains(r.Error, "assignment:") {
			s := scopes[r.Note]
			s[1]++
			scopeTotal++
			if r.ScopeOK {
				s[0]++
				scopeOK++
			}
			scopes[r.Note] = s
		}
	}
	report := map[string]any{"prompt_version": analysisPromptVersion, "model_profile": cfg.Model.CapacityProfile, "samples": len(results), "category_ok": catOK, "scope_ok": scopeOK, "scope_total": scopeTotal, "category_by_group": groups, "scope_by_group": scopes, "results": results}
	raw, _ := json.MarshalIndent(report, "", "  ")
	path := os.Getenv("SPARKCLAW_EMAIL_EVAL_REPORT")
	if path == "" {
		path = filepath.Join(t.TempDir(), "event-replay-report.json")
	}
	if err = os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("samples=%d category_ok=%d scope_ok=%d/%d groups=%v scopes=%v report=%s", len(results), catOK, scopeOK, scopeTotal, groups, scopes, path)
}
