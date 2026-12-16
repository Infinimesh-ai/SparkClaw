package medicine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func TestMedicineSourceSchemaRejectsAmbiguousAndInvalidPairs(t *testing.T) {
	for _, raw := range []string{
		`{"source":"info","reason_code":"stable_knowledge"}`, `{"source":"model","reason_code":"safety_notice","answer":"x"}`,
		`{"source":"model","source":"info","reason_code":"safety_notice"}`, `{"source":"info","reason_code":"safety_notice","x":1}`,
		`{"source":"model","reason_code":"explicit_no_search","answer":"x"} {}`,
		// A model read must carry its answer; an info read must not.
		`{"source":"model","reason_code":"stable_knowledge"}`, `{"source":"model","reason_code":"stable_knowledge","answer":" "}`,
		`{"source":"info","reason_code":"safety_notice","answer":"x"}`,
	} {
		if _, e := parseMedicineSource(raw); e == nil {
			t.Fatal(raw)
		}
	}
	if source, e := parseMedicineSource(`{"source":"model","reason_code":"explicit_no_search","answer":"布洛芬通过抑制环氧化酶起效。"}`); e != nil || source.Answer == "" {
		t.Fatal(source, e)
	}
	if _, e := parseMedicineSource(`{"source":"info","reason_code":"price_or_purchase"}`); e != nil {
		t.Fatal(e)
	}
}

func TestRealMedicineInfoSource(t *testing.T) {
	if os.Getenv("SPARKCLAW_RUN_REAL_MEDICINE") != "1" {
		t.Skip("set SPARKCLAW_RUN_REAL_MEDICINE=1 to call configured Fast")
	}
	cfg, err := config.Load(filepath.Join("..", "..", "..", "..", "..", "configs", "sparkclaw.default.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Model.Mock = false
	h := hub{chatHost{models: modelrouter.New(cfg)}}
	for _, c := range []struct{ query, source, reason string }{{"布洛芬的常见副作用是什么？", "model", "stable_knowledge"}, {"这个药最近有没有召回？", "info", "safety_notice"}, {"不要联网，布洛芬现在多少钱？不确定请说明。", "model", "explicit_no_search"}} {
		source, err := h.chooseMedicineSource(t.Context(), "synthetic", "run", c.query, "2026-11-02")
		if err != nil || source.Source != c.source || source.ReasonCode != c.reason {
			t.Errorf("query=%q source=%+v err=%v", c.query, source, err)
		} else {
			t.Logf("source=%s reason=%s", source.Source, source.ReasonCode)
		}
	}
}
