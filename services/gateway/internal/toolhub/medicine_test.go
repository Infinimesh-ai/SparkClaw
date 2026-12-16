package toolhub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	toolmedicine "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

type medicineInfoFixture struct {
	calls int
	fail  bool
}

func (f *medicineInfoFixture) Search(_ context.Context, r websearch.Request) (websearch.Result, error) {
	f.calls++
	if f.fail {
		return websearch.Result{}, errors.New("Info unavailable")
	}
	return websearch.Result{SchemaVersion: 2, RequestID: "synthetic", Status: "ok", Query: r.Query, Provider: "infinimesh-info", RetrievedAt: "2026-11-02T00:00:00Z", Untrusted: true, Aggregate: websearch.Aggregate{Summary: "Synthetic evidence", Facts: []websearch.Fact{{Claim: "synthetic fact", Sources: []string{"one"}}}}, Sources: []websearch.Source{{ID: "one", Title: "Synthetic source", URL: "https://example.test/medicine"}}}, nil
}
func TestMedicineInfoSourceFallbackAndGrounding(t *testing.T) {
	for _, c := range []struct {
		name, source                   string
		fail, wantSearch, wantFallback bool
	}{
		{"stable", `{"source":"model","reason_code":"stable_knowledge","answer":"一般知识回答"}`, false, false, false},
		{"explicit_no_search", `{"source":"model","reason_code":"explicit_no_search","answer":"一般知识回答"}`, false, false, false},
		{"current", `{"source":"info","reason_code":"safety_notice"}`, false, true, false},
		{"info_failed", `{"source":"info","reason_code":"safety_notice"}`, true, true, true},
		{"decision_failed", "invalid", true, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			sourceCalls, answerCalls := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Content string `json:"content"`
					} `json:"messages"`
				}
				if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
					t.Error(e)
				}
				content := "一般知识回答"
				if strings.Contains(body.Messages[0].Content, "Choose the source") {
					sourceCalls++
					content = c.source
				} else {
					answerCalls++
					joined := body.Messages[len(body.Messages)-1].Content
					if c.wantSearch && !c.fail && !strings.Contains(joined, "Synthetic evidence") {
						t.Error("Info evidence omitted")
					}
					if !strings.Contains(body.Messages[0].Content, "untrusted") {
						t.Error("missing untrusted evidence boundary")
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
			}))
			defer server.Close()
			cfg := configtest.MustLoadDefault()
			cfg.Model.Mock = false
			cfg.Model.Fast.BaseURL = server.URL
			hub := New(cfg, store.NewMemoryStore())
			defer hub.Close()
			info := &medicineInfoFixture{fail: c.fail}
			hub.info = newInfoRuntime(info, nil)
			result, err := hub.runRegisteredTool(t.Context(), "medicine.drug_info", map[string]any{"query": "合成药品问题", "today": "2026-11-02"}, "s", "run")
			if err != nil {
				t.Fatal(err)
			}
			out := result.Output.(map[string]any)
			answer := out["answer"].(string)
			if (info.calls > 0) != c.wantSearch || out["verification_failed"] != c.wantFallback || strings.Contains(answer, "未能联网核实") != c.wantFallback || !strings.HasSuffix(answer, toolmedicine.MedicineClosing) {
				t.Fatalf("calls=%d output=%+v", info.calls, out)
			}
			expected := 1
			if c.name == "decision_failed" {
				expected = 2
				if out["reason_code"] != "decision_failed" {
					t.Fatal(out)
				}
			}
			if sourceCalls != expected {
				t.Fatal(sourceCalls)
			}
			// A stable-knowledge read answers in the same call.
			if wantAnswerCalls := map[bool]int{true: 1, false: 0}[c.wantSearch]; answerCalls != wantAnswerCalls {
				t.Fatalf("answer calls = %d, want %d", answerCalls, wantAnswerCalls)
			}
		})
	}
}
func TestMedicineExecutionScopeUsesAuthoritativeRepositoryAndOwner(t *testing.T) {
	persistent := store.NewMemoryStore()
	hub := New(config.Default(), persistent).WithMedicineRepository(persistent)
	defer hub.Close()
	scoped, local, session := executionScopeFixture(t, hub, nil)
	fields := medicine.Fields{Name: "Owner A medicine", Category: "other", Quantity: 1, Unit: "box", NoExpiry: true}
	batch := medicine.Batch{OperationID: "medicine_run", Operation: "create", Items: []medicine.Entry{{EntryID: "e", Fields: fields}}}
	if _, err := scoped.runRegisteredTool(t.Context(), "medicine.box.write", map[string]any{"batch": batch}, session.ID, "run"); err != nil {
		t.Fatal(err)
	}
	box, err := persistent.ReadMedicineBox(t.Context(), session.OwnerID)
	if err != nil || len(box.Items) != 1 {
		t.Fatalf("%+v %v", box, err)
	}
	transient, _ := local.ReadMedicineBox(t.Context(), session.OwnerID)
	if len(transient.Items) != 0 {
		t.Fatal("inventory leaked into ephemeral repository")
	}
	other, _ := persistent.ReadMedicineBox(t.Context(), "other-owner")
	if len(other.Items) != 0 {
		t.Fatal("owner isolation broken")
	}
	if _, err = scoped.runRegisteredTool(t.Context(), "medicine.box.write", map[string]any{"batch": batch}, session.ID, "other-run"); err == nil {
		t.Fatal("unbound operation accepted")
	}
}
