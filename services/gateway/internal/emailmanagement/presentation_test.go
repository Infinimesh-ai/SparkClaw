package emailmanagement

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type presentationSources struct{ *store.MemoryStore }

func (r *presentationSources) GetEmailMail(context.Context, string, string) (app.EmailMail, bool, error) {
	return app.EmailMail{ID: "m", Subject: "Original subject code 123456", Verification: &app.EmailVerification{Code: "123456"}, RepresentationID: "r", Summary: &app.EmailSummary{Text: "OLD_ATTACHMENT_BASED_SUMMARY"}, Classification: &app.EmailClassification{EffectiveEntry: "interaction", ReasonCode: "confirmation_requested"}}, true, nil
}
func (r *presentationSources) GetEmailRepresentation(context.Context, string, string) (app.EmailRepresentation, bool, error) {
	return app.EmailRepresentation{BodyText: "Please confirm the terms in the attachment. Code: 123456.", Attachments: []app.EmailAttachment{{Name: "PRIVATE_ATTACHMENT_NAME", Text: "PRIVATE_ATTACHMENT_TEXT"}}}, true, nil
}
func TestPresentationUsesBodyOnlyAndExplicitLanguage(t *testing.T) {
	s := &Service{repository: &presentationSources{store.NewMemoryStore()}}
	input, err := s.presentationInput(t.Context(), "owner", app.EmailLocalizedPresentation{TargetKind: "mail", TargetID: "m", Language: "zh"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(input)
	for _, forbidden := range []string{"PRIVATE_ATTACHMENT_NAME", "PRIVATE_ATTACHMENT_TEXT", "OLD_ATTACHMENT_BASED_SUMMARY"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("excluded material leaked: %s", forbidden)
		}
	}
	if input.OutputLanguage != "zh" || !strings.Contains(input.Messages[0].Body, "confirm") || !strings.Contains(input.Messages[0].Body, "123456") || !strings.Contains(string(raw), "attachment_contents_not_analyzed") {
		t.Fatalf("missing language/body coverage: %s", raw)
	}
}

type legacyVerificationPresentationSources struct{ *store.MemoryStore }

func (r *legacyVerificationPresentationSources) GetEmailMail(context.Context, string, string) (app.EmailMail, bool, error) {
	return app.EmailMail{ID: "legacy", Subject: "Your temporary login code", RepresentationID: "legacy-representation"}, true, nil
}
func (r *legacyVerificationPresentationSources) GetEmailRepresentation(context.Context, string, string) (app.EmailRepresentation, bool, error) {
	return app.EmailRepresentation{BodyText: "@font-face { font-family: mail; }\n.ExternalClass { width: 100%; }\nYour verification code is 632980. Enter it to continue."}, true, nil
}
func TestPresentationKeepsLegacyVerificationTokensAndRemovesCSS(t *testing.T) {
	s := &Service{repository: &legacyVerificationPresentationSources{store.NewMemoryStore()}}
	input, err := s.presentationInput(t.Context(), "owner", app.EmailLocalizedPresentation{TargetKind: "mail", TargetID: "legacy", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(input)
	if !strings.Contains(string(raw), "632980") || strings.Contains(string(raw), "@font-face") || strings.Contains(string(raw), ".ExternalClass") {
		t.Fatalf("legacy verification presentation input mismatch: %s", raw)
	}
	output := normalizePresentation(input, PresentationOutput{Summary: "Use code 632980 to continue.", Title: "Login code 632980", Concerns: []PresentationConcern{}})
	if !strings.Contains(output.Summary, "632980") || !strings.Contains(output.Title, "632980") {
		t.Fatalf("verification code was hidden from presentation output: %+v", output)
	}
}
func TestPresentationValidatesConcernIdentity(t *testing.T) {
	input := PresentationInput{OutputLanguage: "zh", Concerns: []PresentationConcern{{ID: "c1", Text: "Duplicate"}, {ID: "c2", Text: "Conflict"}}}
	good := PresentationOutput{Title: "标题", Summary: "摘要", Concerns: []PresentationConcern{{ID: "c2", Text: "冲突"}, {ID: "c1", Text: "疑似重复"}}}
	if err := validatePresentation(input, good); err != nil {
		t.Fatal(err)
	}
	for _, concerns := range [][]PresentationConcern{{{ID: "c1", Text: "重复"}}, {{ID: "c1", Text: "重复"}, {ID: "c1", Text: "重复"}}, {{ID: "c1", Text: "重复"}, {ID: "other", Text: "其他"}}} {
		bad := good
		bad.Concerns = concerns
		if validatePresentation(input, bad) == nil {
			t.Fatal("unbound or omitted concern accepted")
		}
	}
}

func TestPresentationAdapterRejectsMockAndUntrustedOutput(t *testing.T) {
	input := PresentationInput{OutputLanguage: "zh", Concerns: []PresentationConcern{{ID: "concern", Text: "suspected duplicate"}}}
	valid := PresentationOutput{Title: "标题", Summary: "摘要", Explanation: "分类依据", Concerns: []PresentationConcern{{ID: "concern", Text: "疑似重复"}}}
	raw, _ := json.Marshal(valid)
	for _, tc := range []struct {
		content string
		mock    bool
	}{{string(raw), true}, {"{", false}, {string(raw) + " {}", false}, {strings.TrimSuffix(string(raw), "}") + `,"action":"send"}`, false}} {
		client := &modelFixture{result: modelrouter.ChatResult{Content: tc.content, Mock: tc.mock, Model: "fixture"}}
		if _, err := NewModelAnalyzer(client).Present(t.Context(), input); err == nil {
			t.Fatal("untrusted presentation output admitted")
		}
	}
	client := &modelFixture{result: modelrouter.ChatResult{Content: string(raw), Model: "fixture"}}
	if _, err := NewModelAnalyzer(client).Present(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	input.Messages = []PresentationMessage{{Body: strings.Repeat("x", defaultAnalysisInputBytes)}}
	if _, err := NewModelAnalyzer(client).Present(t.Context(), input); err == nil || client.calls != 1 {
		t.Fatal("unbounded input reached model")
	}
}

type explicitReplySources struct {
	*store.MemoryStore
	calls []string
}

func (r *explicitReplySources) GetEmailMail(_ context.Context, owner, id string) (app.EmailMail, bool, error) {
	r.calls = append(r.calls, id)
	if owner != "owner" {
		return app.EmailMail{}, false, nil
	}
	switch id {
	case "reply":
		return app.EmailMail{ID: id, ReplyMailID: "original", RepresentationID: "reply-rep"}, true, nil
	case "original":
		return app.EmailMail{ID: id, ReplyMailID: "older", RepresentationID: "original-rep", Classification: &app.EmailClassification{EffectiveEntry: "notification"}}, true, nil
	}
	return app.EmailMail{}, false, nil
}
func (r *explicitReplySources) GetEmailRepresentation(_ context.Context, _, id string) (app.EmailRepresentation, bool, error) {
	return app.EmailRepresentation{ID: id, BodyText: "body:" + id, Attachments: []app.EmailAttachment{{Text: "DO_NOT_ANALYZE_ATTACHMENT"}}}, true, nil
}
func TestExplicitReplyContextRemainsBoundedBodyOnly(t *testing.T) {
	repo := &explicitReplySources{MemoryStore: store.NewMemoryStore()}
	s := &Service{repository: repo}
	input, err := s.presentationInput(t.Context(), "owner", app.EmailLocalizedPresentation{TargetKind: "mail", TargetID: "reply", Language: "zh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(input.Messages) != 2 || !input.Messages[1].ContextOnly || input.Messages[1].Body != "body:original-rep" {
		t.Fatal("explicit reply original missing from presentation")
	}
	for _, id := range repo.calls {
		if id == "older" {
			t.Fatal("recursive reply context crawl")
		}
	}
	analysis := AnalysisInput{Kind: app.EmailJobMessageSummary}
	refs := []string{}
	if err := s.addExplicitReplyEvidence(t.Context(), "owner", app.EmailMail{ID: "reply", ReplyMailID: "original"}, &analysis, &refs); err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0] != "mail:original" {
		t.Fatal("reply dependency missing")
	}
	raw, _ := json.Marshal(analysis)
	if !strings.Contains(string(raw), "body:original-rep") || strings.Contains(string(raw), "DO_NOT_ANALYZE_ATTACHMENT") {
		t.Fatal("reply context body/attachment boundary violated")
	}
}

func TestPresentationRejectsEnglishGeneratedFieldsForChinese(t *testing.T) {
	input := PresentationInput{OutputLanguage: "zh"}
	good := PresentationOutput{Title: "CloudDesk发货通知", Summary: "包裹已发货。", Explanation: "根据正文判断为通知。", Purpose: "发货状态提醒"}
	if err := validatePresentation(input, good); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"title", "summary", "explanation", "purpose", "requested_response"} {
		bad := good
		switch field {
		case "title":
			bad.Title = "CloudDesk delivery"
		case "summary":
			bad.Summary = "Package shipped"
		case "explanation":
			bad.Explanation = "Notification"
		case "purpose":
			bad.Purpose = "Shipping"
		case "requested_response":
			bad.RequestedResponse = "Please confirm"
		}
		if err := validatePresentation(input, bad); err == nil {
			t.Fatalf("English %s accepted in Chinese projection", field)
		}
	}
}

func TestPresentationChineseEnumGlossCleanup(t *testing.T) {
	original := PresentationOutput{Explanation: "交互（interaction）、通知(notification)、不确定（unknown）；CloudDesk(Delivery) 保留。", ServiceLabel: "CloudDesk(interaction)"}
	got := normalizePresentation(PresentationInput{OutputLanguage: "zh"}, original)
	if got.Explanation != "交互、通知、不确定；CloudDesk(Delivery) 保留。" || got.ServiceLabel != original.ServiceLabel {
		t.Fatalf("cleanup changed unrelated content: %+v", got)
	}
	if got := normalizePresentation(PresentationInput{OutputLanguage: "en"}, original); got.Explanation != original.Explanation {
		t.Fatal("English presentation changed")
	}
}

type longPresentationSources struct{ *presentationSources }

func (r *longPresentationSources) GetEmailRepresentation(context.Context, string, string) (app.EmailRepresentation, bool, error) {
	return app.EmailRepresentation{BodyText: strings.Repeat("Agenda item. ", 4000) + "The deadline is May 9."}, true, nil
}

// A mail longer than the default bound is presented whole on a model whose
// window holds it, and cut with a note on one whose window does not.
func TestPresentationBodyFollowsTheInputBound(t *testing.T) {
	for _, c := range []struct {
		bound int
		whole bool
	}{{0, false}, {200000, true}} {
		s := &Service{repository: &longPresentationSources{&presentationSources{store.NewMemoryStore()}}, opts: Options{AnalysisInputBytes: c.bound}}
		input, err := s.presentationInput(t.Context(), "owner", app.EmailLocalizedPresentation{TargetKind: "mail", TargetID: "m", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		whole := strings.Contains(input.Messages[0].Body, "May 9")
		if whole != c.whole || slices.Contains(input.MissingContext, "body_window_limited") == whole {
			t.Fatalf("bound %d: whole=%v missing=%v", c.bound, whole, input.MissingContext)
		}
	}
}
