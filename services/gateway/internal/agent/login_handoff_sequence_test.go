package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// The browser login handoff's observable sequence — every audit event with
// its fields, every login block write with the status it left and every run
// save — is recorded in testdata/login_handoff_sequence.json. Structural
// changes to the handoff (refactor follow-up plan, F6) must leave that record
// identical. Regenerate it only for an intended behavior change:
//
//	SPARKCLAW_UPDATE_LOGIN_HANDOFF_SEQUENCE=1 go test ./internal/agent -run TestBrowserLoginHandoffSequence
const loginHandoffSequencePath = "testdata/login_handoff_sequence.json"

// sequenceStore records the order of the handoff's store writes.
type sequenceStore struct {
	*store.MemoryStore
	mu     sync.Mutex
	writes []string
}

func (s *sequenceStore) record(entry string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, entry)
}

func (s *sequenceStore) SaveBrowserLoginBlock(ctx context.Context, block app.BrowserLoginBlock) (app.BrowserLoginBlock, error) {
	saved, err := s.MemoryStore.SaveBrowserLoginBlock(ctx, block)
	if err != nil {
		s.record("block.save error=" + err.Error())
		return saved, err
	}
	s.record(fmt.Sprintf("block.save status=%s version=%d last_error=%s", saved.Status, saved.Version, saved.LastError))
	return saved, nil
}

func (s *sequenceStore) UpdateBrowserLoginBlock(ctx context.Context, block app.BrowserLoginBlock, expectedVersion int64) (app.BrowserLoginBlock, error) {
	updated, err := s.MemoryStore.UpdateBrowserLoginBlock(ctx, block, expectedVersion)
	if err != nil {
		s.record(fmt.Sprintf("block.update status=%s expected=%d error=%v", block.Status, expectedVersion, err))
		return updated, err
	}
	s.record(fmt.Sprintf("block.update status=%s version=%d last_error=%s", updated.Status, updated.Version, updated.LastError))
	return updated, nil
}

func (s *sequenceStore) SaveRun(ctx context.Context, run app.AgentRun) (app.AgentRun, error) {
	saved, err := s.MemoryStore.SaveRun(ctx, run)
	entry := "run.save state=" + run.State
	if run.Workflow != nil {
		entry += " workflow=" + string(run.Workflow.Status)
		for _, id := range run.Workflow.ActiveNodeIDs {
			entry += fmt.Sprintf(" node=%s/%s", id, run.Workflow.Nodes[id].Stage)
		}
	}
	if err != nil {
		entry += " error=" + err.Error()
	}
	s.record(entry)
	return saved, err
}

type loginHandoffSequence struct {
	Writes []string            `json:"writes"`
	Audit  []loginHandoffAudit `json:"audit"`
	Blocks []map[string]any    `json:"final_blocks"`
	Result map[string]any      `json:"result"`
	Extra  map[string]any      `json:"extra,omitempty"`
}

type loginHandoffAudit struct {
	Type    string         `json:"type"`
	Actor   string         `json:"actor"`
	Summary string         `json:"summary"`
	Fields  map[string]any `json:"fields,omitempty"`
}

type loginHandoffScenario struct {
	runtime Runtime
	st      *sequenceStore
	session string
	adapter *loginBlockBrowserAdapter
	first   Result
}

func newLoginHandoffScenario(t *testing.T, title string) *loginHandoffScenario {
	t.Helper()
	runtime, mem, sessionID, adapter := newBrowserLoginStateMachineTest(t, title)
	st := &sequenceStore{MemoryStore: mem}
	runtime.store = st
	scenario := &loginHandoffScenario{runtime: runtime, st: st, session: sessionID, adapter: adapter}
	scenario.first = startBrowserLoginStateMachineTest(t, runtime, sessionID)
	return scenario
}

// restart returns a Runtime with a new instance ID over the same store, as
// after a Gateway restart.
func (s *loginHandoffScenario) restart() Runtime {
	restarted := NewRuntime(s.st, s.runtime.tools, s.runtime.policy, s.runtime.models, s.runtime.traces)
	return restarted
}

// setActiveBlock writes the session's active block as a previous runtime
// instance would have left it mid-transition.
func (s *loginHandoffScenario) setActiveBlock(t *testing.T, change func(*app.BrowserLoginBlock)) {
	t.Helper()
	block, ok := storetest.MustFindActiveBrowserLoginBlock(t, s.st.MemoryStore, s.session)
	if !ok {
		t.Fatal("active handoff missing")
	}
	change(&block)
	beginBrowserHandoffTransition(&block, "retired-runtime")
	if _, err := s.st.MemoryStore.UpdateBrowserLoginBlock(t.Context(), block, block.Version); err != nil {
		t.Fatal(err)
	}
}

func (s *loginHandoffScenario) record(t *testing.T, result Result, extra map[string]any) loginHandoffSequence {
	t.Helper()
	norm := newSequenceNormalizer()
	norm.learn(s.session, "session")
	norm.learn(s.first.Run.ID, "run")
	events := mustAgentListAudit(t, s.st.MemoryStore, s.session)
	audit := make([]loginHandoffAudit, 0, len(events))
	for _, event := range events {
		audit = append(audit, loginHandoffAudit{
			Type: event.Type, Actor: event.Actor, Summary: norm.text(event.Summary),
			Fields: norm.mapValue(event.Fields),
		})
	}
	blocks := []map[string]any{}
	for _, block := range storetest.MustListBrowserLoginBlocks(t, s.st.MemoryStore, s.session, "") {
		blocks = append(blocks, norm.mapValue(map[string]any{
			"status": block.Status, "version": block.Version, "last_error": block.LastError,
			"last_user_reply": block.LastUserReply, "resume_tool": block.ResumeTool,
			"resume_args": block.ResumeArgs, "login_handoff_url": block.LoginHandoffURL,
			"login_handoff_page_id": block.LoginHandoffPageID, "last_visible_page_id": block.LastVisiblePageID,
			"site_origin": block.SiteOrigin, "session_generation": block.SessionGeneration,
			"workflow_id": block.WorkflowID, "workflow_revision": block.WorkflowRevision,
			"workflow_node_id": block.WorkflowNodeID, "resolved": block.ResolvedAt != nil,
			"visible_evidence": block.VisibleEvidence != nil,
		}))
	}
	resultFields := map[string]any{
		"run_state": result.Run.State, "message": result.Message.Content,
		"tool_calls": len(result.ToolCalls), "approvals": len(result.Approvals),
		"completed": result.Run.CompletedAt != nil,
	}
	if result.Run.Workflow != nil {
		resultFields["workflow_status"] = result.Run.Workflow.Status
	}
	if result.WorkflowResult != nil {
		resultFields["workflow_result_status"] = result.WorkflowResult.Status
	}
	s.st.mu.Lock()
	writes := append([]string(nil), s.st.writes...)
	s.st.mu.Unlock()
	for index := range writes {
		writes[index] = norm.text(writes[index])
	}
	sequence := loginHandoffSequence{
		Writes: writes, Audit: audit, Blocks: blocks,
		Result: norm.mapValue(resultFields),
	}
	if len(extra) > 0 {
		sequence.Extra = norm.mapValue(extra)
	}
	return sequence
}

// sequenceNormalizer replaces random IDs by stable names in order of first
// appearance and drops wall-clock values.
type sequenceNormalizer struct {
	names  map[string]string
	counts map[string]int
}

var (
	sequenceIDPattern   = regexp.MustCompile(`\b([a-z][a-z0-9]*(?:_[a-z][a-z0-9]*)*)_([0-9a-f]{16,64})\b`)
	sequenceTimePattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
)

func newSequenceNormalizer() *sequenceNormalizer {
	return &sequenceNormalizer{names: map[string]string{}, counts: map[string]int{}}
}

func (n *sequenceNormalizer) learn(id, prefix string) {
	if id == "" || n.names[id] != "" {
		return
	}
	n.counts[prefix]++
	n.names[id] = fmt.Sprintf("<%s#%d>", prefix, n.counts[prefix])
}

func (n *sequenceNormalizer) text(value string) string {
	value = sequenceIDPattern.ReplaceAllStringFunc(value, func(match string) string {
		if name, ok := n.names[match]; ok {
			return name
		}
		parts := sequenceIDPattern.FindStringSubmatch(match)
		n.learn(match, parts[1])
		return n.names[match]
	})
	for id, name := range n.names {
		value = strings.ReplaceAll(value, id, name)
	}
	return sequenceTimePattern.ReplaceAllString(value, "<time>")
}

func (n *sequenceNormalizer) mapValue(values map[string]any) map[string]any {
	if values == nil {
		return nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		panic(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		panic(err)
	}
	return n.any(decoded).(map[string]any)
}

func (n *sequenceNormalizer) any(value any) any {
	switch typed := value.(type) {
	case string:
		return n.text(typed)
	case map[string]any:
		out := map[string]any{}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if strings.HasSuffix(key, "_at") || key == "time" || key == "lease_until" {
				out[key] = "<time>"
				continue
			}
			// Sizes and latencies vary with the random IDs and the clock.
			if key == "bytes" || strings.HasSuffix(key, "_ms") {
				out[key] = "<n>"
				continue
			}
			out[key] = n.any(typed[key])
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = n.any(item)
		}
		return out
	default:
		return typed
	}
}

func TestBrowserLoginHandoffSequence(t *testing.T) {
	scenarios := map[string]func(t *testing.T) loginHandoffSequence{
		// Sign-in detected, visible handoff, owner confirms, visible and hidden
		// validation, the Workflow resumes and completes.
		"full_handoff": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff sequence")
			s.adapter.selectedTabURL = "https://example.com/protected"
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "登录完成")
			if err != nil {
				t.Fatal(err)
			}
			if result.Run.ID != s.first.Run.ID || result.Run.State != "completed" {
				t.Fatalf("handoff did not complete the original run: %#v", result.Run)
			}
			return s.record(t, result, map[string]any{"first_message": s.first.Message.Content})
		},
		"ambiguous_reply": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff ambiguous")
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "我已经看到了")
			if err != nil {
				t.Fatal(err)
			}
			return s.record(t, result, nil)
		},
		"cancel": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff cancel")
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "取消")
			if err != nil {
				t.Fatal(err)
			}
			return s.record(t, result, nil)
		},
		"wrong_page_then_complete": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff wrong page")
			wrong, err := s.runtime.HandleMessage(context.Background(), s.session, "页面不对 https://example.com/protected")
			if err != nil {
				t.Fatal(err)
			}
			s.adapter.selectedTabURL = "https://example.com/protected"
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "登录完成")
			if err != nil {
				t.Fatal(err)
			}
			return s.record(t, result, map[string]any{"wrong_page_message": wrong.Message.Content, "wrong_page_state": wrong.Run.State})
		},
		"target_mismatch": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff mismatch")
			s.adapter.selectedTabURL = "https://other.example/"
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "登录完成")
			if err != nil {
				t.Fatal(err)
			}
			return s.record(t, result, nil)
		},
		"visible_rejected": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff visible rejected")
			s.adapter.selectedTabURL = "https://example.com/protected"
			s.adapter.visibleAuthReject = true
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "登录完成")
			if err != nil {
				t.Fatal(err)
			}
			return s.record(t, result, nil)
		},
		"hidden_continuity_lost": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff hidden lost")
			s.adapter.selectedTabURL = "https://example.com/protected"
			s.adapter.hiddenAuthReject = true
			result, err := s.runtime.HandleMessage(context.Background(), s.session, "登录完成")
			if err != nil {
				t.Fatal(err)
			}
			return s.record(t, result, nil)
		},
		"restart_reopening_visible": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff restart reopening")
			s.setActiveBlock(t, func(block *app.BrowserLoginBlock) {
				block.Status = app.BrowserHandoffStatusReopeningVisible
				block.LastUserReply = "页面不对"
				block.LastError = "user_reported_wrong_page"
			})
			before := browserLoginAdapterCallCounts(s.adapter)
			result := mustRestartHandoff(t, s)
			if result.Run.State != "browser_login_blocked" {
				t.Fatalf("restart in reopening_visible did not return to waiting: %#v", result.Run)
			}
			if got := browserLoginAdapterCallCounts(s.adapter); got.open != before.open+1 {
				t.Fatalf("restart in reopening_visible did not reopen the page: before=%#v after=%#v", before, got)
			}
			if block, ok := storetest.MustFindActiveBrowserLoginBlock(t, s.st.MemoryStore, s.session); !ok ||
				block.Status != app.BrowserHandoffStatusWaitingOwner {
				t.Fatalf("restart in reopening_visible left the block in %#v", block)
			}
			return s.record(t, result, nil)
		},
		"restart_validating_visible": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff restart visible")
			s.adapter.selectedTabURL = "https://example.com/protected"
			s.setActiveBlock(t, func(block *app.BrowserLoginBlock) {
				block.Status = app.BrowserHandoffStatusValidatingVisible
				block.LastUserReply = "登录完成"
			})
			result := mustRestartHandoff(t, s)
			return s.record(t, result, nil)
		},
		"restart_transferring": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff restart transfer")
			s.adapter.selectedTabURL = "https://example.com/protected"
			s.adapter.visibleValidated = true
			s.setActiveBlock(t, func(block *app.BrowserLoginBlock) {
				block.Status = app.BrowserHandoffStatusTransferring
				block.SessionGeneration = 2
				block.VisibleEvidence = browserLoginTestVisibleEvidence(*block)
			})
			result := mustRestartHandoff(t, s)
			return s.record(t, result, nil)
		},
		"restart_validating_hidden": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff restart hidden")
			s.adapter.selectedTabURL = "https://example.com/protected"
			s.adapter.visibleValidated = true
			block, _ := storetest.MustFindActiveBrowserLoginBlock(t, s.st.MemoryStore, s.session)
			run, _ := testGetRun(s.st.MemoryStore, s.first.Run.ID)
			if err := resetBrowserWorkflowAfterHandoff(&run, block.WorkflowNodeID, browserworkflow.BrowserAutomationProfile{}); err != nil {
				t.Fatal(err)
			}
			run.State = "executing"
			testSaveRun(s.st.MemoryStore, run)
			s.setActiveBlock(t, func(block *app.BrowserLoginBlock) {
				block.Status = app.BrowserHandoffStatusValidatingHidden
				block.SessionGeneration = 2
				block.VisibleEvidence = browserLoginTestVisibleEvidence(*block)
			})
			result := mustRestartHandoff(t, s)
			return s.record(t, result, nil)
		},
		"restart_resuming_workflow": func(t *testing.T) loginHandoffSequence {
			s := newLoginHandoffScenario(t, "login handoff restart resuming")
			s.adapter.selectedTabURL = "https://example.com/protected"
			if _, err := s.runtime.HandleMessage(context.Background(), s.session, "登录完成"); err != nil {
				t.Fatal(err)
			}
			// A restart between the completed Workflow and the block's
			// resolution leaves the block in resuming_workflow.
			blocks := storetest.MustListBrowserLoginBlocks(t, s.st.MemoryStore, s.session, app.BrowserHandoffStatusResolved)
			if len(blocks) != 1 {
				t.Fatalf("handoff fixture did not resolve: %#v", blocks)
			}
			block := blocks[0]
			block.Status = app.BrowserHandoffStatusResumingWorkflow
			block.ResolvedAt = nil
			beginBrowserHandoffTransition(&block, "retired-runtime")
			if _, err := s.st.MemoryStore.UpdateBrowserLoginBlock(t.Context(), block, block.Version); err != nil {
				t.Fatal(err)
			}
			before := browserLoginAdapterCallCounts(s.adapter)
			result := mustRestartHandoff(t, s)
			if result.Run.State != "completed" {
				t.Fatalf("restart in resuming_workflow did not return the completed run: %#v", result.Run)
			}
			if got := browserLoginAdapterCallCounts(s.adapter); got != before {
				t.Fatalf("restart in resuming_workflow touched the browser again: before=%#v after=%#v", before, got)
			}
			if _, ok := storetest.MustFindActiveBrowserLoginBlock(t, s.st.MemoryStore, s.session); ok {
				t.Fatal("restart in resuming_workflow left the block active")
			}
			return s.record(t, result, nil)
		},
	}
	names := make([]string, 0, len(scenarios))
	for name := range scenarios {
		names = append(names, name)
	}
	sort.Strings(names)
	recorded := map[string]loginHandoffSequence{}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			recorded[name] = scenarios[name](t)
		})
	}
	if t.Failed() {
		return
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(recorded); err != nil {
		t.Fatal(err)
	}
	raw := buffer.Bytes()
	if os.Getenv("SPARKCLAW_UPDATE_LOGIN_HANDOFF_SEQUENCE") == "1" {
		if err := os.MkdirAll(filepath.Dir(loginHandoffSequencePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(loginHandoffSequencePath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(loginHandoffSequencePath)
	if err != nil {
		t.Fatalf("read %s: %v (regenerate with SPARKCLAW_UPDATE_LOGIN_HANDOFF_SEQUENCE=1)", loginHandoffSequencePath, err)
	}
	if string(want) != string(raw) {
		got := filepath.Join(os.TempDir(), "login_handoff_sequence.got.json")
		_ = os.WriteFile(got, raw, 0o644)
		t.Fatalf("the browser login handoff sequence changed; diff %s %s", loginHandoffSequencePath, got)
	}
}

func mustRestartHandoff(t *testing.T, s *loginHandoffScenario) Result {
	t.Helper()
	result, err := s.restart().HandleMessage(context.Background(), s.session, "继续")
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.ID != s.first.Run.ID {
		t.Fatalf("restart did not continue the original run: first=%s got=%s", s.first.Run.ID, result.Run.ID)
	}
	return result
}
