package goals

import (
	"context"
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func TestRetryIncompleteOutputTriesOnceMore(t *testing.T) {
	calls := 0
	_, err := RetryIncompleteOutput(t.Context(), func() (modelrouter.ChatResult, error) {
		calls++
		if calls == 1 {
			return modelrouter.ChatResult{}, &modelrouter.IncompleteOutputError{FinishReason: "length"}
		}
		return modelrouter.ChatResult{Content: "{}"}, nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("calls = %d err = %v", calls, err)
	}
	calls = 0
	_, err = RetryIncompleteOutput(t.Context(), func() (modelrouter.ChatResult, error) {
		calls++
		return modelrouter.ChatResult{}, &modelrouter.IncompleteOutputError{FinishReason: "length"}
	})
	if calls != 2 || err == nil {
		t.Fatalf("two runaways: calls = %d err = %v", calls, err)
	}
	calls = 0
	_, _ = RetryIncompleteOutput(t.Context(), func() (modelrouter.ChatResult, error) {
		calls++
		return modelrouter.ChatResult{}, errors.New("502")
	})
	if calls != 1 {
		t.Fatalf("other errors are not retried: calls = %d", calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	_, _ = RetryIncompleteOutput(ctx, func() (modelrouter.ChatResult, error) {
		calls++
		return modelrouter.ChatResult{}, &modelrouter.IncompleteOutputError{FinishReason: "length"}
	})
	if calls != 1 {
		t.Fatalf("no retry past the run's deadline: calls = %d", calls)
	}
}

func TestStripConfirmPrompt(t *testing.T) {
	cases := map[string]string{
		"Here is today's news.\n1. A\nTap 开始跟进 / Start to confirm this setup and receive daily updates at 08:00.": "Here is today's news.\n1. A",
		"Tap **开始跟进 / Start** to begin daily updates.":                                                            "",
		"今天的要点如下。\n请回复“开始跟进”以启动服务。":                                                                               "今天的要点如下。",
		"点击「开始跟进」即可。\n其余不变":                                                                                       "其余不变",
		"沪指涨 0.4%，开始跟进以来最大涨幅。":                                                                                    "沪指涨 0.4%，开始跟进以来最大涨幅。",
	}
	for in, want := range cases {
		if got := StripConfirmPrompt(in); got != want {
			t.Errorf("stripConfirmPrompt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameRecordText(t *testing.T) {
	if !SameRecordText("Anthropic delays training; OpenAI pushes GPT-6.2.", "anthropic delays training, OpenAI pushes GPT 6.2") {
		t.Fatal("same text with other punctuation")
	}
	if SameRecordText("沪指涨0.40%", "沪指涨0.41%") || SameRecordText("", "") {
		t.Fatal("different or empty text")
	}
}
