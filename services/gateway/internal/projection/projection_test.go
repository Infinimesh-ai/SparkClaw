package projection

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// validRequest builds a request envelope the way the Bridge tests do.
func validRequest(requestType, requestID, endpointID, sessionID, idempotencyKey string, payload any) Request {
	raw, _ := json.Marshal(payload)
	now := time.Now().UTC()
	return Request{
		ProtocolVersion: ProtocolVersion, Type: requestType, RequestID: requestID,
		EndpointID: endpointID, SessionID: sessionID, IdempotencyKey: idempotencyKey,
		IssuedAt: now, ExpiresAt: now.Add(5 * time.Minute), Payload: raw,
	}
}

func projectionFixture(t *testing.T) (*Projector, Principal, string) {
	t.Helper()
	st := store.NewMemoryStore()
	adapter := New(st)
	principal := Principal{OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID}
	ctx := context.Background()
	session, err := st.CreateSession(ctx, "Projection fixture")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	completedAt := now.Add(-time.Hour)
	if _, err := st.SaveRun(ctx, app.AgentRun{
		ID: "run_done", SessionID: session.ID, State: "completed",
		StartedAt: now.Add(-2 * time.Hour), CompletedAt: &completedAt,
		Summary: "整理产品评审资料",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveRun(ctx, app.AgentRun{
		ID: "run_live", SessionID: session.ID, State: "running",
		StartedAt: now.Add(-10 * time.Minute), Summary: "同步共享日历",
	}); err != nil {
		t.Fatal(err)
	}
	failedAt := now.Add(-30 * time.Minute)
	if _, err := st.SaveRun(ctx, app.AgentRun{
		ID: "run_failed", SessionID: session.ID, State: "failed",
		StartedAt: now.Add(-40 * time.Minute), CompletedAt: &failedAt,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveApproval(ctx, app.Approval{
		ID: "approval_1", SessionID: session.ID, RunID: "run_live",
		Tool: "send_email", Status: app.ApprovalStatusPending,
		Summary: "回复陈敏并确认会议", Reason: "外发邮件需要确认",
	}); err != nil {
		t.Fatal(err)
	}
	return adapter, principal, session.ID
}

func TestActivityListProjection(t *testing.T) {
	adapter, principal, sessionID := projectionFixture(t)
	request := validRequest(TypeActivityList, "req-act", "endpoint-app", "", "", ActivityListPayload{})
	response := adapter.ListActivities(t.Context(), request, principal, time.Now().UTC())
	if response.Status != "ok" {
		t.Fatalf("activity list failed: %#v", response)
	}
	raw, _ := json.Marshal(response.Result)
	var result struct {
		Date       string         `json:"date"`
		Activities []ActivityView `json:"activities"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, activity := range result.Activities {
		kinds[activity.Kind]++
		if activity.SessionID != sessionID {
			t.Fatalf("activity outside the visible session: %#v", activity)
		}
	}
	if kinds[ActivityKindApprovalPending] != 1 || kinds[ActivityKindRunRunning] != 1 ||
		kinds[ActivityKindRunCompleted] != 1 || kinds[ActivityKindRunFailed] != 1 {
		t.Fatalf("unexpected activity kinds: %#v", kinds)
	}
	// Approval carries the actionable title verbatim.
	if result.Activities[0].Kind != ActivityKindApprovalPending || result.Activities[0].Title != "回复陈敏并确认会议" {
		t.Fatalf("first activity = %#v", result.Activities[0])
	}
}

func TestActivityListRejectsBadDate(t *testing.T) {
	adapter, principal, _ := projectionFixture(t)
	request := validRequest(TypeActivityList, "req-bad", "endpoint-app", "", "", ActivityListPayload{Date: "not-a-date"})
	response := adapter.ListActivities(t.Context(), request, principal, time.Now().UTC())
	if response.Status != "error" || response.Error == nil || response.Error.Code != CodeInvalidRequest {
		t.Fatalf("expected invalid_request, got %#v", response)
	}
}

func TestSnapshotProjection(t *testing.T) {
	adapter, principal, _ := projectionFixture(t)
	request := validRequest(TypeSnapshotGet, "req-snap", "endpoint-app", "", "", struct{}{})
	response := adapter.Snapshot(t.Context(), request, principal, time.Now().UTC())
	if response.Status != "ok" {
		t.Fatalf("snapshot failed: %#v", response)
	}
	raw, _ := json.Marshal(response.Result)
	var result struct {
		GeneratedAt time.Time      `json:"generated_at"`
		Cards       []SnapshotCard `json:"cards"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	byID := map[string]SnapshotCard{}
	for _, card := range result.Cards {
		byID[card.ID] = card
	}
	if byID["approvals-pending"].Title != "1 项操作等待确认" || byID["approvals-pending"].Summary != "回复陈敏并确认会议" {
		t.Fatalf("approvals card = %#v", byID["approvals-pending"])
	}
	if byID["runs-running"].Summary != "同步共享日历" {
		t.Fatalf("running card = %#v", byID["runs-running"])
	}
	if byID["runs-today"].Summary != "今天完成 1 项，失败 1 项" {
		t.Fatalf("daily card = %#v", byID["runs-today"])
	}
	// A foreign principal sees nothing.
	foreign := adapter.Snapshot(t.Context(), validRequest(TypeSnapshotGet, "req-snap-2", "endpoint-app", "", "", struct{}{}),
		Principal{OwnerID: "someone-else", ActorID: "someone-else"}, time.Now().UTC())
	rawForeign, _ := json.Marshal(foreign.Result)
	var foreignResult struct {
		Cards []SnapshotCard `json:"cards"`
	}
	_ = json.Unmarshal(rawForeign, &foreignResult)
	if len(foreignResult.Cards) != 0 {
		t.Fatalf("foreign owner saw cards: %#v", foreignResult.Cards)
	}
}

// TestActivityKindCoversRuntimeRunStates pins the projection to the run
// states the runtime actually writes. The original switch bucketed on
// "running"/"pending"/"approval_required" — none of which any writer in
// internal/agent produces — so every in-flight run fell through to the
// default and vanished from both the feed and the snapshot.
func TestActivityKindCoversRuntimeRunStates(t *testing.T) {
	inFlight := []string{
		"received", "routing", "executing", "workflow_step",
		"approval_pending", "browser_login_blocked", "clarification_required",
		"accepted",
	}
	for _, state := range inFlight {
		run := app.AgentRun{ID: "r", State: state, StartedAt: time.Now().UTC()}
		if kind := activityKindForRun(run); kind != ActivityKindRunRunning {
			t.Errorf("state %q bucketed as %q, want %q", state, kind, ActivityKindRunRunning)
		}
	}
	terminal := map[string]string{
		"completed": ActivityKindRunCompleted,
		"succeeded": ActivityKindRunCompleted,
		"failed":    ActivityKindRunFailed,
		"blocked":   ActivityKindRunFailed,
		"cancelled": ActivityKindRunFailed,
		"canceled":  ActivityKindRunFailed,
	}
	completedAt := time.Now().UTC()
	for state, want := range terminal {
		run := app.AgentRun{ID: "r", State: state, StartedAt: completedAt, CompletedAt: &completedAt}
		if kind := activityKindForRun(run); kind != want {
			t.Errorf("state %q bucketed as %q, want %q", state, kind, want)
		}
	}
	// Casing and padding are normalized, never dropped.
	padded := app.AgentRun{ID: "r", State: "  Executing  ", StartedAt: time.Now().UTC()}
	if kind := activityKindForRun(padded); kind != ActivityKindRunRunning {
		t.Errorf("padded state bucketed as %q", kind)
	}
}

// TestProjectionDayFollowsClientTimeZone pins "today" to the phone's local
// midnight. 08:30 in Shanghai is 00:30 UTC, so a run finished at 07:00 local
// belongs to today in Shanghai but to yesterday in UTC.
func TestProjectionDayFollowsClientTimeZone(t *testing.T) {
	st := store.NewMemoryStore()
	adapter := New(st)
	principal := Principal{OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID}
	ctx := context.Background()
	session, err := st.CreateSession(ctx, "Time zone fixture")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 23, 0, 30, 0, 0, time.UTC)
	morning := time.Date(2026, 11, 22, 23, 0, 0, 0, time.UTC)   // 07:00 Shanghai, 23 Nov
	lastNight := time.Date(2026, 11, 22, 15, 0, 0, 0, time.UTC) // 23:00 Shanghai, 22 Nov
	for _, run := range []app.AgentRun{
		{ID: "run_morning", SessionID: session.ID, State: "completed", StartedAt: morning.Add(-time.Minute), CompletedAt: &morning, Summary: "早上完成"},
		{ID: "run_last_night", SessionID: session.ID, State: "completed", StartedAt: lastNight.Add(-time.Minute), CompletedAt: &lastNight, Summary: "昨晚完成"},
	} {
		if _, err := st.SaveRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}

	daily := func(zone string) string {
		t.Helper()
		response := adapter.Snapshot(ctx, validRequest(TypeSnapshotGet, "req-tz", "endpoint-app", "", "", SnapshotPayload{TimeZone: zone}), principal, now)
		if response.Status != "ok" {
			t.Fatalf("snapshot(%q) failed: %#v", zone, response)
		}
		raw, _ := json.Marshal(response.Result)
		var result struct {
			Cards []SnapshotCard `json:"cards"`
		}
		_ = json.Unmarshal(raw, &result)
		for _, card := range result.Cards {
			if card.ID == "runs-today" {
				return card.Summary
			}
		}
		return ""
	}
	if got := daily("Asia/Shanghai"); got != "今天完成 1 项" {
		t.Fatalf("Shanghai daily summary = %q", got)
	}
	if got := daily(""); got != "" {
		t.Fatalf("UTC daily summary = %q, want none (both runs were yesterday in UTC)", got)
	}
	if got := daily("Not/AZone"); got != "" {
		t.Fatalf("unknown zone should keep the UTC day, got %q", got)
	}

	activities := func(payload ActivityListPayload) (string, []string) {
		t.Helper()
		response := adapter.ListActivities(ctx, validRequest(TypeActivityList, "req-tz-act", "endpoint-app", "", "", payload), principal, now)
		if response.Status != "ok" {
			t.Fatalf("activity list failed: %#v", response)
		}
		raw, _ := json.Marshal(response.Result)
		var result struct {
			Date       string         `json:"date"`
			Activities []ActivityView `json:"activities"`
		}
		_ = json.Unmarshal(raw, &result)
		var ids []string
		for _, activity := range result.Activities {
			ids = append(ids, activity.ID)
		}
		return result.Date, ids
	}
	if date, ids := activities(ActivityListPayload{TimeZone: "Asia/Shanghai"}); date != "2026-11-23" || len(ids) != 1 || ids[0] != "run-run_morning" {
		t.Fatalf("Shanghai today = %s %v", date, ids)
	}
	if date, ids := activities(ActivityListPayload{TimeZone: "Asia/Shanghai", Date: "2026-11-22"}); date != "2026-11-22" || len(ids) != 1 || ids[0] != "run-run_last_night" {
		t.Fatalf("Shanghai 22 Nov = %s %v", date, ids)
	}
	if date, ids := activities(ActivityListPayload{}); date != "2026-11-23" || len(ids) != 0 {
		t.Fatalf("UTC today = %s %v", date, ids)
	}
}
