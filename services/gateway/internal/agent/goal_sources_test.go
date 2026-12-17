package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// sourceGoalBackend is a goal backend that also reads synchronized mail and
// web pages.
type sourceGoalBackend struct {
	*fakeGoalBackend
	mails       []goals.GoalMail
	mailOff     bool
	searched    []string
	read        []string
	shopping    bool
	prices      map[string]float64
	shopStatus  map[string]string
	shopQueries []string
}

func (b *sourceGoalBackend) GoalMailReady() bool { return !b.mailOff }

func (b *sourceGoalBackend) SearchGoalMail(_ context.Context, ownerID, keyword string, limit int) ([]goals.GoalMail, error) {
	b.searched = append(b.searched, keyword)
	out := []goals.GoalMail{}
	for _, m := range b.mails {
		if strings.Contains(m.Subject, keyword) || strings.Contains(m.From, keyword) {
			out = append(out, goals.GoalMail{ID: m.ID, From: m.From, Subject: m.Subject, ArrivedAt: m.ArrivedAt})
		}
	}
	return out, nil
}

func (b *sourceGoalBackend) ReadGoalMail(_ context.Context, _, id string) (goals.GoalMail, error) {
	b.read = append(b.read, id)
	for _, m := range b.mails {
		if m.ID == id {
			return m, nil
		}
	}
	return goals.GoalMail{}, errors.New("not found")
}

func (b *sourceGoalBackend) GoalShoppingReady() bool { return b.shopping }

func (b *sourceGoalBackend) SearchGoalProduct(_ context.Context, platform string, q goal.ProductQuery, limit int) (goals.GoalProductResult, error) {
	b.shopQueries = append(b.shopQueries, platform+":"+strings.Join(strings.Fields(q.Brand+" "+q.Model+" "+q.Name), " "))
	if status := b.shopStatus[platform]; status != "" {
		if status == "error" {
			return goals.GoalProductResult{}, errors.New("后端浏览器里没有已授权的页面")
		}
		return goals.GoalProductResult{Platform: platform, Status: status, Message: "请登录"}, nil
	}
	price := b.prices[platform]
	other := price + 30
	return goals.GoalProductResult{Platform: platform, Status: "ok", SearchURL: "https://search.example/" + platform, Items: []goals.GoalProduct{
		{ID: "ad1", Title: "广告位", PriceText: "¥?"},
		{ID: platform + "-1", Title: "罗技 G304", Price: &price, PriceText: "99"},
		{ID: platform + "-2", Title: "罗技 G304 白色", Price: &other, PriceText: "129"},
	}}, nil
}

func newSourceGoalRuntime(t *testing.T) (Runtime, *sourceGoalBackend, app.Session, goal.Doc) {
	t.Helper()
	runtime, base, session, doc := newGoalRuntime(t)
	backend := &sourceGoalBackend{fakeGoalBackend: base}
	runtime = runtime.WithGoals(backend)
	// Drop the default search item: these goals watch mail or a page.
	c := goal.Base(doc, time.Now())
	for _, w := range doc.LiveWatchItems() {
		now := time.Now()
		w.RemovedAt = &now
		c.PutWatchItems = append(c.PutWatchItems, w)
	}
	doc, err := base.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c)
	if err != nil {
		t.Fatal(err)
	}
	return runtime, backend, session, doc
}

func putSourceItem(t *testing.T, b *sourceGoalBackend, doc goal.Doc, name, need string, spec *goal.SourceSpec) (goal.Doc, string) {
	t.Helper()
	c := goal.Base(doc, time.Now())
	id := goal.NewID("gwi")
	c.PutWatchItems = []goal.WatchItem{{ID: id, GoalID: doc.Goal.ID, Position: len(doc.LiveWatchItems()) + 1, Name: name, Need: need, Source: goal.SourceExternal, SourceSpec: spec}}
	out, err := b.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c)
	if err != nil {
		t.Fatal(err)
	}
	return out, id
}

func runGoalCheck(t *testing.T, runtime Runtime, session app.Session, doc goal.Doc) Result {
	t.Helper()
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "立即跟进", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerManual}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.State != "completed" {
		t.Fatalf("run = %#v reply = %q", result.Run, result.Message.Content)
	}
	return result
}

func provenanceSources(rec goal.Record) []string {
	out := []string{}
	for _, p := range rec.Provenance {
		out = append(out, p.Source)
	}
	return out
}

// A mail watch item finds its mail among the synchronized mail by its
// keywords, reads the newest bodies and never searches the web.
func TestGoalMailItemReadsSynchronizedMailByKeywords(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	now := time.Now().UTC()
	backend.mails = []goals.GoalMail{
		{ID: "m1", From: "hr@acme.example", Subject: "Acme 面试邀请", ArrivedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), Summary: "周五 10 点二面", Body: "请于周五 10 点参加二面。"},
		{ID: "m2", From: "news@other.example", Subject: "周报", ArrivedAt: now.Format(time.RFC3339)},
	}
	doc, id := putSourceItem(t, backend, doc, "面试进展", "Acme 公司发来的面试通知", &goal.SourceSpec{Channel: goal.ChannelMail, Keywords: []string{"Acme"}})
	runGoalCheck(t, runtime, session, doc)
	if len(backend.queries) != 0 {
		t.Fatalf("a mail item searched Info: %v", backend.queries)
	}
	if strings.Join(backend.searched, ",") != "Acme" || strings.Join(backend.read, ",") != "m1" {
		t.Fatalf("searched %v read %v", backend.searched, backend.read)
	}
	after := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
	w, _ := after.WatchItem(id)
	if w.Value == "" || len(w.Provenance) == 0 || w.Provenance[0].Source != "mail" {
		t.Fatalf("watch item = %#v", w)
	}
	if got := provenanceSources(after.Records[0]); strings.Join(got, ",") != "mail" {
		t.Fatalf("record provenance = %v", got)
	}
}

// A mail item set up without keywords gets them from the model once, and
// keeps them for the next check.
func TestGoalMailItemLearnsKeywords(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	doc, id := putSourceItem(t, backend, doc, "快递", "快递到件通知", &goal.SourceSpec{Channel: goal.ChannelMail})
	runGoalCheck(t, runtime, session, doc)
	after := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
	w, _ := after.WatchItem(id)
	if w.SourceSpec == nil || strings.Join(w.SourceSpec.Keywords, ",") != "快递" {
		t.Fatalf("spec = %#v", w.SourceSpec)
	}
	if after.Records[0].Outcome == goal.OutcomeFailed {
		t.Fatalf("record = %#v", after.Records[0])
	}
}

// Without a mail reader a mail item is not searched on the web: the check
// still finishes and says what it could not read.
func TestGoalMailItemWithoutMailNeverSearchesTheWeb(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	backend.mailOff = true
	doc, _ = putSourceItem(t, backend, doc, "账单", "银行信用卡账单", &goal.SourceSpec{Channel: goal.ChannelMail, Keywords: []string{"账单"}})
	runGoalCheck(t, runtime, session, doc)
	if len(backend.queries) != 0 || len(backend.searched) != 0 {
		t.Fatalf("queries %v searched %v", backend.queries, backend.searched)
	}
}

// A shopping item searches its product on both platforms, follows the
// first listing with a plain price on each, and keeps following it.
func TestGoalShoppingItemTracksAListingOnEachPlatform(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	backend.shopping = true
	backend.prices = map[string]float64{goal.PlatformJD: 99, goal.PlatformTaobao: 95}
	doc, id := putSourceItem(t, backend, doc, "鼠标价格", "罗技 G304 的到手价", &goal.SourceSpec{Channel: goal.ChannelShopping, Product: &goal.ProductQuery{Brand: "罗技", Model: "G304"}})
	runGoalCheck(t, runtime, session, doc)
	if len(backend.queries) != 0 || strings.Join(backend.shopQueries, ",") != "jd:罗技 G304,taobao:罗技 G304" {
		t.Fatalf("info %v shops %v", backend.queries, backend.shopQueries)
	}
	after := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
	w, _ := after.WatchItem(id)
	if w.SourceSpec == nil || w.SourceSpec.Tracked[goal.PlatformJD] != "jd-1" || w.SourceSpec.Tracked[goal.PlatformTaobao] != "taobao-1" {
		t.Fatalf("tracked = %#v", w.SourceSpec)
	}
	if got := provenanceSources(after.Records[0]); strings.Join(got, ",") != "jd,taobao" || after.Records[0].Provenance[0].URL != "https://search.example/jd" {
		t.Fatalf("record provenance = %#v", after.Records[0].Provenance)
	}

	// Later checks keep the listings chosen first, even when the order changes.
	backend.prices[goal.PlatformJD] = 89
	runGoalCheck(t, runtime, session, after)
	again := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
	w2, _ := again.WatchItem(id)
	if w2.SourceSpec.Tracked[goal.PlatformJD] != "jd-1" || w2.SourceSpec.Product.Model != "G304" {
		t.Fatalf("spec = %#v", w2.SourceSpec)
	}
}

// A platform that needs a login, or a missing tab, does not fail the check;
// a shopping item with no product searches its name; an owner who named one
// platform gets only that one.
func TestGoalShoppingItemPlatformProblemsAndDefaults(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	backend.shopping = true
	backend.prices = map[string]float64{goal.PlatformJD: 99}
	backend.shopStatus = map[string]string{goal.PlatformTaobao: "login_required"}
	doc, id := putSourceItem(t, backend, doc, "奶粉", "飞鹤奶粉价格", &goal.SourceSpec{Channel: goal.ChannelShopping})
	doc, _ = putSourceItem(t, backend, doc, "鼠标", "罗技鼠标价格", &goal.SourceSpec{Channel: goal.ChannelShopping, Product: &goal.ProductQuery{Name: "鼠标", Brand: "罗技"}, Platforms: []string{goal.PlatformJD}})
	runGoalCheck(t, runtime, session, doc)
	if strings.Join(backend.shopQueries, ",") != "jd:奶粉,taobao:奶粉,jd:罗技 鼠标" {
		t.Fatalf("shops %v", backend.shopQueries)
	}
	after := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
	w, _ := after.WatchItem(id)
	if w.SourceSpec.Product == nil || w.SourceSpec.Product.Name != "奶粉" || w.SourceSpec.Tracked[goal.PlatformJD] != "jd-1" || w.SourceSpec.Tracked[goal.PlatformTaobao] != "" {
		t.Fatalf("spec = %#v", w.SourceSpec)
	}
	if after.Records[0].Outcome == goal.OutcomeFailed {
		t.Fatalf("record = %#v", after.Records[0])
	}
}

// Without the product search scripts a shopping item falls back to Info.
func TestGoalShoppingItemWithoutScriptsSearchesInfo(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	doc, _ = putSourceItem(t, backend, doc, "鼠标价格", "罗技 G304 价格", &goal.SourceSpec{Channel: goal.ChannelShopping, Product: &goal.ProductQuery{Model: "G304"}})
	runGoalCheck(t, runtime, session, doc)
	if len(backend.queries) == 0 || len(backend.shopQueries) != 0 {
		t.Fatalf("info %v shops %v", backend.queries, backend.shopQueries)
	}
}
// In a discussion the planner decides once; a mail item it names is read.
func TestGoalDiscussionReadsPlannedMailItem(t *testing.T) {
	runtime, backend, session, doc := newSourceGoalRuntime(t)
	backend.mails = []goals.GoalMail{{ID: "m1", From: "bank@example.com", Subject: "信用卡账单", ArrivedAt: time.Now().UTC().Format(time.RFC3339)}}
	doc, _ = putSourceItem(t, backend, doc, "账单", "信用卡账单", &goal.SourceSpec{Channel: goal.ChannelMail, Keywords: []string{"账单"}})
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "这个月账单出了吗", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerManual}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(backend.searched, ",") != "账单" || len(backend.queries) != 0 {
		t.Fatalf("searched %v queries %v", backend.searched, backend.queries)
	}
}
