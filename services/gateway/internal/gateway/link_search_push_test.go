package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/apns"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/link/consoleapi"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

func linkTestRequest(t *testing.T, deviceID, class string, params any) *link.Request {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return &link.Request{Principal: link.Principal{Principal: contract.Principal{OwnerID: app.DefaultOwnerID, DeviceID: deviceID, Class: class}, ClientID: linkClientID(deviceID)}, Params: raw}
}

func linkTestErrCode(err error) string {
	var cerr *contract.Error
	if errors.As(err, &cerr) {
		return cerr.Code
	}
	return ""
}

func TestLinkSessionSearch(t *testing.T) {
	b := newLinkTestBackend(t)
	s := b.server
	ctx := context.Background()
	trip, err := s.store.CreateDeviceSession(ctx, "Trip to Kyoto", app.DefaultOwnerID, "", "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	food, err := s.store.CreateDeviceSession(ctx, "Groceries", app.DefaultOwnerID, "", "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.store.CreateDeviceSession(ctx, "kyoto elsewhere", app.DefaultOwnerID, "", "dev-b")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := s.store.CreateDeviceSession(ctx, "kyoto foreign", "someone-else", "", "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Add(-time.Hour)
	add := func(sessionID, content string, offset time.Duration) app.Message {
		t.Helper()
		m, err := s.store.AddMessage(ctx, app.Message{SessionID: sessionID, Role: "assistant", Content: content, CreatedAt: base.Add(offset)})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	long := strings.Repeat("前文 ", 60) + "**Kyoto** matcha" + strings.Repeat(" 后文", 60)
	older := add(food.ID, long, time.Second)
	newer := add(food.ID, "more kyoto tofu", 2*time.Second)
	add(other.ID, "kyoto", 3*time.Second)
	add(foreign.ID, "kyoto", 4*time.Second)

	search := func(class string, params contract.SessionSearchParams) (contract.SessionSearchResult, error) {
		v, err := s.linkSessionSearch(ctx, linkTestRequest(t, "dev-a", class, params))
		if err != nil {
			return contract.SessionSearchResult{}, err
		}
		return v.(contract.SessionSearchResult), nil
	}
	res, err := search(contract.ClassPhone, contract.SessionSearchParams{Query: " KYOTO "})
	if err != nil {
		t.Fatal(err)
	}
	// Newest first: the trip title (updated when created, after the
	// messages' back-dated times), then the two message hits.
	if len(res.Results) != 3 {
		t.Fatalf("results %+v", res.Results)
	}
	title := res.Results[0]
	if title.Session.ID != trip.ID || title.Message != nil || title.Snippet != "Trip to Kyoto" {
		t.Fatalf("title hit %+v", title)
	}
	if hit := res.Results[1]; hit.Session.ID != food.ID || hit.Message == nil || hit.Message.ID != newer.ID || hit.Snippet != "more kyoto tofu" {
		t.Fatalf("newer hit %+v", hit)
	}
	hit := res.Results[2]
	if hit.Message == nil || hit.Message.ID != older.ID || hit.Message.Content != long {
		t.Fatalf("older hit %+v", hit)
	}
	if !strings.HasPrefix(hit.Snippet, "…") || !strings.HasSuffix(hit.Snippet, "…") || !strings.Contains(hit.Snippet, "**Kyoto** matcha") {
		t.Fatalf("snippet %q", hit.Snippet)
	}
	if n := len([]rune(hit.Snippet)); n > contract.SessionSearchSnippetRunes+2 {
		t.Fatalf("snippet has %d runes", n)
	}
	for _, r := range res.Results {
		if r.Session.ID == other.ID || r.Session.ID == foreign.ID {
			t.Fatalf("another device's or owner's conversation returned: %+v", r)
		}
	}

	// A conversation whose title and messages both match is listed by its
	// messages only.
	if _, err := s.store.UpdateSessionTitle(ctx, food.ID, "Kyoto groceries"); err != nil {
		t.Fatal(err)
	}
	res, err = search(contract.ClassPhone, contract.SessionSearchParams{Query: "kyoto"})
	if err != nil || len(res.Results) != 3 {
		t.Fatalf("after rename %+v %v", res.Results, err)
	}
	limited, err := search(contract.ClassPhone, contract.SessionSearchParams{Query: "kyoto", Limit: 1})
	if err != nil || len(limited.Results) != 1 || limited.Results[0].Session.ID != trip.ID {
		t.Fatalf("limit %+v %v", limited, err)
	}
	watch, err := search(contract.ClassWatch, contract.SessionSearchParams{Query: "matcha"})
	if err != nil || len(watch.Results) != 1 || watch.Results[0].Message == nil || strings.Contains(watch.Results[0].Message.Content, "**") {
		t.Fatalf("watch projection %+v %v", watch, err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("字", contract.SessionSearchQueryMaxRunes+1)} {
		if _, err := search(contract.ClassPhone, contract.SessionSearchParams{Query: bad}); linkTestErrCode(err) != contract.CodeInvalidRequest {
			t.Fatalf("query %q: %v", bad, err)
		}
	}
	if _, err := search(contract.ClassPhone, contract.SessionSearchParams{Query: strings.Repeat("字", contract.SessionSearchQueryMaxRunes)}); err != nil {
		t.Fatalf("longest query: %v", err)
	}
}

func TestLinkSearchSnippet(t *testing.T) {
	if got := linkSearchSnippet("short\n text", "text", 80); got != "short text" {
		t.Fatalf("short %q", got)
	}
	text := strings.Repeat("a", 100) + "NEEDLE" + strings.Repeat("b", 100)
	got := linkSearchSnippet(text, "needle", 20)
	if got != "…aaaaaaaNEEDLEbbbbbbb…" {
		t.Fatalf("middle %q", got)
	}
	if got := linkSearchSnippet("NEEDLE"+strings.Repeat("b", 100), "needle", 20); got != "NEEDLE"+strings.Repeat("b", 14)+"…" {
		t.Fatalf("start %q", got)
	}
	if got := linkSearchSnippet(strings.Repeat("a", 100)+"NEEDLE", "needle", 20); got != "…"+strings.Repeat("a", 14)+"NEEDLE" {
		t.Fatalf("end %q", got)
	}
}

type fakePushSender struct {
	mu   sync.Mutex
	sent []apns.Notification
	fail map[string]error // push type -> error
}

func (f *fakePushSender) Send(_ context.Context, n apns.Notification) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, n)
	return f.fail[n.PushType]
}

func (f *fakePushSender) take() []apns.Notification {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

func pushOK(t *testing.T) func(any, error) contract.DevicePushResult {
	return func(v any, err error) contract.DevicePushResult {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v.(contract.DevicePushResult)
	}
}

var (
	testPushToken     = strings.Repeat("a1", 32)
	testActivityToken = strings.Repeat("b2", 40)
)

func TestLinkDevicePushRegistrationValidationAndPersistence(t *testing.T) {
	b := newLinkTestBackend(t)
	s := b.server
	ctx := context.Background()
	reg := func(device string, p contract.DevicePushRegisterParams) (any, error) {
		return s.linkDevicePushRegister(ctx, linkTestRequest(t, device, contract.ClassPhone, p))
	}
	good := contract.DevicePushRegisterParams{Token: strings.ToUpper(testPushToken), Environment: "sandbox", Topic: "ai.infinimesh.JingSi"}
	for name, p := range map[string]contract.DevicePushRegisterParams{
		"short token":  {Token: "abcd", Environment: "sandbox", Topic: good.Topic},
		"non-hex":      {Token: strings.Repeat("zz", 32), Environment: "sandbox", Topic: good.Topic},
		"too long":     {Token: strings.Repeat("a", 202), Environment: "sandbox", Topic: good.Topic},
		"no env":       {Token: testPushToken, Topic: good.Topic},
		"bad env":      {Token: testPushToken, Environment: "staging", Topic: good.Topic},
		"no topic":     {Token: testPushToken, Environment: "sandbox"},
		"bad topic":    {Token: testPushToken, Environment: "sandbox", Topic: "not a topic"},
		"push topic":   {Token: testPushToken, Environment: "sandbox", Topic: "ai.x.push-type.liveactivity"},
		"one segment ": {Token: testPushToken, Environment: "sandbox", Topic: "JingSi"},
	} {
		if _, err := reg("dev-a", p); linkTestErrCode(err) != contract.CodeInvalidRequest {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := reg("", good); linkTestErrCode(err) != contract.CodeUnauthorized {
		t.Fatalf("no device: %v", err)
	}
	res := pushOK(t)(reg("dev-a", good))
	if !res.Registered || res.Delivery != contract.PushDeliveryUnconfigured {
		t.Fatalf("register %+v", res)
	}
	path := filepath.Join(b.stateDir, linkPushFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("registration file %v %v", info, err)
	}
	s.link.pushSender = &fakePushSender{}
	res = pushOK(t)(reg("dev-a", good))
	if res.Delivery != contract.PushDeliveryAPNs {
		t.Fatalf("configured delivery %+v", res)
	}
	reopened, err := openLinkPushRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := reopened.get("dev-a")
	if !ok || rec.Token != testPushToken || rec.Environment != "sandbox" || rec.Topic != good.Topic || rec.OwnerID != app.DefaultOwnerID {
		t.Fatalf("persisted %+v %v", rec, ok)
	}

	// Live Activity tokens.
	mine, err := s.store.CreateDeviceSession(ctx, "mine", app.DefaultOwnerID, "", "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := s.store.CreateDeviceSession(ctx, "theirs", app.DefaultOwnerID, "", "dev-b")
	if err != nil {
		t.Fatal(err)
	}
	act := func(device string, p contract.DevicePushActivityParams) (any, error) {
		return s.linkDevicePushActivity(ctx, linkTestRequest(t, device, contract.ClassPhone, p))
	}
	started := 785_000_000.25
	if _, err := act("dev-a", contract.DevicePushActivityParams{SessionID: theirs.ID, Token: testActivityToken, StartedAt: started}); linkTestErrCode(err) != contract.CodeNotFound {
		t.Fatalf("another device's conversation: %v", err)
	}
	if _, err := act("dev-a", contract.DevicePushActivityParams{SessionID: mine.ID, Token: "xyz", StartedAt: started}); linkTestErrCode(err) != contract.CodeInvalidRequest {
		t.Fatalf("bad token: %v", err)
	}
	if _, err := act("dev-a", contract.DevicePushActivityParams{SessionID: mine.ID, Token: testActivityToken}); linkTestErrCode(err) != contract.CodeInvalidRequest {
		t.Fatalf("missing started_at: %v", err)
	}
	if _, err := act("dev-a", contract.DevicePushActivityParams{Token: testActivityToken, StartedAt: started}); linkTestErrCode(err) != contract.CodeInvalidRequest {
		t.Fatalf("missing session: %v", err)
	}
	if _, err := act("dev-b", contract.DevicePushActivityParams{SessionID: theirs.ID, Token: testActivityToken, StartedAt: started}); linkTestErrCode(err) != contract.CodeInvalidRequest {
		t.Fatalf("activity before register: %v", err)
	}
	if res := pushOK(t)(act("dev-a", contract.DevicePushActivityParams{SessionID: mine.ID, Token: testActivityToken, StartedAt: started})); !res.Registered {
		t.Fatalf("activity %+v", res)
	}
	if rec, _ := s.link.push.get("dev-a"); rec.Activities[mine.ID].Token != testActivityToken || rec.Activities[mine.ID].StartedAt != started {
		t.Fatalf("activity stored %+v", rec)
	}
	if res := pushOK(t)(act("dev-a", contract.DevicePushActivityParams{SessionID: mine.ID})); res.Registered {
		t.Fatalf("activity removal %+v", res)
	}
	if rec, _ := s.link.push.get("dev-a"); len(rec.Activities) != 0 {
		t.Fatalf("activity not removed %+v", rec)
	}

	// Unregistering keeps the topic so Live Activities still work.
	res = pushOK(t)(reg("dev-a", contract.DevicePushRegisterParams{Token: ""}))
	if res.Registered {
		t.Fatalf("unregister %+v", res)
	}
	if rec, ok := s.link.push.get("dev-a"); !ok || rec.Token != "" || rec.Topic != good.Topic {
		t.Fatalf("after unregister %+v %v", rec, ok)
	}

	// A revoked device's registrations are dropped.
	s.revokeLinkDevice("dev-a")
	if _, ok := s.link.push.get("dev-a"); ok {
		t.Fatal("registration survived revocation")
	}
	if again, _ := openLinkPushRegistry(path); again != nil {
		if _, ok := again.get("dev-a"); ok {
			t.Fatal("revocation not persisted")
		}
	}
}

func TestLinkRunFinishPushesToTheConversationsDevice(t *testing.T) {
	b := newLinkTestBackend(t)
	s := b.server
	ctx := context.Background()
	rec := consoleapi.DeviceRecord{DeviceID: "dev-phone", Type: contract.ClassPhone, Role: consoleapi.RoleOwnerDevice, State: consoleapi.StateTrusted, Name: "phone"}
	writeLinkDirectory(t, b.stateDir, rec)
	if _, ok := s.link.directory.Lookup("dev-phone"); !ok {
		t.Fatal("test device not trusted")
	}
	sender := &fakePushSender{}
	s.link.pushSender = sender
	sess, err := s.store.CreateDeviceSession(ctx, "Secret plan", app.DefaultOwnerID, "", "dev-phone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.AddMessage(ctx, app.Message{SessionID: sess.ID, Role: "user", Content: "private words"}); err != nil {
		t.Fatal(err)
	}
	req := func(p any) *link.Request { return linkTestRequest(t, "dev-phone", contract.ClassPhone, p) }
	pushOK(t)(s.linkDevicePushRegister(ctx, req(contract.DevicePushRegisterParams{Token: testPushToken, Environment: "production", Topic: "ai.infinimesh.JingSi"})))
	started := 785_000_123.5
	pushOK(t)(s.linkDevicePushActivity(ctx, req(contract.DevicePushActivityParams{SessionID: sess.ID, Token: testActivityToken, StartedAt: started})))

	finish := func(state string) []apns.Notification {
		t.Helper()
		s.linkRunFinish(ctx, sess.ID, "run-"+state, agent.Result{Run: app.AgentRun{State: state}}, nil)
		s.link.pushWG.Wait()
		return sender.take()
	}
	decode := func(raw []byte) map[string]any {
		t.Helper()
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	before := time.Now().Unix()
	sent := finish("completed")
	if len(sent) != 2 {
		t.Fatalf("sent %d notifications", len(sent))
	}
	alert := sent[0]
	if alert.PushType != apns.PushTypeAlert || alert.Topic != "ai.infinimesh.JingSi" || alert.Environment != "production" || alert.Token != testPushToken || alert.Priority != 10 || alert.CollapseID != sess.ID {
		t.Fatalf("alert %+v", alert)
	}
	wantAlert := map[string]any{"aps": map[string]any{"alert": map[string]any{"title-loc-key": "jingsi.push.title", "loc-key": "jingsi.push.completed"}, "sound": "default", "thread-id": "jingsi.run"}, "jingsi_session": sess.ID}
	if got := decode(alert.Payload); !reflect.DeepEqual(got, wantAlert) {
		t.Fatalf("alert payload %v", got)
	}
	for _, n := range sent {
		if strings.Contains(string(n.Payload), "Secret plan") || strings.Contains(string(n.Payload), "private words") {
			t.Fatalf("payload leaks conversation data: %s", n.Payload)
		}
	}
	live := sent[1]
	if live.PushType != apns.PushTypeLiveActivity || live.Topic != "ai.infinimesh.JingSi.push-type.liveactivity" || live.Token != testActivityToken || live.Environment != "production" {
		t.Fatalf("live activity %+v", live)
	}
	aps := decode(live.Payload)["aps"].(map[string]any)
	ts := int64(aps["timestamp"].(float64))
	if ts < before || aps["event"] != "end" || int64(aps["dismissal-date"].(float64)) != ts+15*60 {
		t.Fatalf("live activity aps %v", aps)
	}
	if cs := aps["content-state"].(map[string]any); !reflect.DeepEqual(cs, map[string]any{"status": "completed", "title": nil, "startedAt": started}) {
		t.Fatalf("content-state %v", cs)
	}
	if rec, _ := s.link.push.get("dev-phone"); len(rec.Activities) != 0 {
		t.Fatal("ended activity token kept")
	}

	// Cancelled runs are silent.
	if sent := finish("cancelled"); len(sent) != 0 {
		t.Fatalf("cancelled pushed %v", sent)
	}

	// With titles allowed, the alert names the conversation; an approval
	// keeps its Live Activity on screen.
	pushOK(t)(s.linkDevicePushRegister(ctx, req(contract.DevicePushRegisterParams{Token: testPushToken, Environment: "production", Topic: "ai.infinimesh.JingSi", Titles: true})))
	pushOK(t)(s.linkDevicePushActivity(ctx, req(contract.DevicePushActivityParams{SessionID: sess.ID, Token: testActivityToken, StartedAt: started})))
	sent = finish("approval_pending")
	if len(sent) != 2 {
		t.Fatalf("approval sent %d", len(sent))
	}
	gotAlert := decode(sent[0].Payload)["aps"].(map[string]any)["alert"]
	if !reflect.DeepEqual(gotAlert, map[string]any{"title": "Secret plan", "loc-key": "jingsi.push.approval"}) {
		t.Fatalf("titled alert %v", gotAlert)
	}
	aps = decode(sent[1].Payload)["aps"].(map[string]any)
	if _, ok := aps["dismissal-date"]; ok {
		t.Fatalf("approval activity has a dismissal date %v", aps)
	}
	if cs := aps["content-state"].(map[string]any); cs["status"] != "approval" || cs["title"] != "Secret plan" || cs["startedAt"] != started {
		t.Fatalf("approval content-state %v", cs)
	}

	// Blocked reads as failed; a gone token is forgotten.
	sender.fail = map[string]error{apns.PushTypeAlert: &apns.Error{Status: 410, Reason: "Unregistered"}}
	sent = finish("blocked")
	if len(sent) != 1 || !strings.Contains(string(sent[0].Payload), "jingsi.push.failed") {
		t.Fatalf("blocked %v", sent)
	}
	if rec, ok := s.link.push.get("dev-phone"); !ok || rec.Token != "" {
		t.Fatalf("unregistered token kept %+v", rec)
	}
	sender.fail = nil
	if sent := finish("failed"); len(sent) != 0 {
		t.Fatalf("pushed without a token %v", sent)
	}

	// A device no longer trusted in the directory is dropped at the next
	// push.
	pushOK(t)(s.linkDevicePushRegister(ctx, req(contract.DevicePushRegisterParams{Token: testPushToken, Environment: "production", Topic: "ai.infinimesh.JingSi"})))
	writeLinkDirectory(t, b.stateDir)
	if sent := finish("completed"); len(sent) != 0 {
		t.Fatalf("pushed to a revoked device %v", sent)
	}
	if _, ok := s.link.push.get("dev-phone"); ok {
		t.Fatal("revoked device's registration kept")
	}
}

func TestLinkSearchAndPushOverTheLink(t *testing.T) {
	b := newLinkTestBackend(t)
	phone, _, rec, _ := newLinkTestDevice(t, b, contract.ClassPhone, contract.Conditions{Screen: contract.ScreenSmall})
	writeLinkDirectory(t, b.stateDir, rec)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	phone.Start(ctx)
	defer phone.Close()
	if phone.WaitReady(ctx) != nil {
		t.Fatal("not ready")
	}
	if !phone.Available(contract.OpSessionSearch) || !phone.Available(contract.OpDevicePushRegister) || !phone.Available(contract.OpDevicePushActivity) {
		t.Fatal("new operations not offered")
	}
	var h contract.SessionHeader
	if err := phone.Request(ctx, contract.OpSessionCreate, contract.SessionCreateParams{Title: "Find me", ClientRequestID: "find"}, &h); err != nil {
		t.Fatal(err)
	}
	var found contract.SessionSearchResult
	if err := phone.Request(ctx, contract.OpSessionSearch, contract.SessionSearchParams{Query: "find"}, &found); err != nil {
		t.Fatal(err)
	}
	if len(found.Results) != 1 || found.Results[0].Session.ID != h.ID || found.Results[0].Message != nil {
		t.Fatalf("search %+v", found)
	}
	var reg contract.DevicePushResult
	if err := phone.Request(ctx, contract.OpDevicePushRegister, contract.DevicePushRegisterParams{Token: testPushToken, Environment: "sandbox", Topic: "ai.infinimesh.JingSi"}, &reg); err != nil {
		t.Fatal(err)
	}
	if !reg.Registered || reg.Delivery != contract.PushDeliveryUnconfigured {
		t.Fatalf("register %+v", reg)
	}
	if err := phone.Request(ctx, contract.OpDevicePushActivity, contract.DevicePushActivityParams{SessionID: h.ID, Token: testActivityToken, StartedAt: 785_000_000}, &reg); err != nil || !reg.Registered {
		t.Fatalf("activity %+v %v", reg, err)
	}
}
