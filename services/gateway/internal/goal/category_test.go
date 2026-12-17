package goal

import (
	"testing"
	"time"
)

func TestGuessCategory(t *testing.T) {
	cases := map[string]string{
		"每天收盘后告诉我我的持仓表现": CategoryFinance,
		"帮我盯一下港股腾讯":      CategoryFinance,
		"每周提醒我量两次血压":     CategoryHealth,
		"每周跑 3 次":        CategorySport,
		"每天早上汇总 AI 要闻":   CategoryNews,
		"帮我看看演唱会门票":      CategoryLife,
		"提醒我给妈妈打电话":      CategoryOther,
	}
	for text, want := range cases {
		if got := GuessCategory(text); got != want {
			t.Errorf("GuessCategory(%q) = %s, want %s", text, got, want)
		}
	}
}

func classify(t *testing.T, g Goal, p RequirementsPatch) Goal {
	t.Helper()
	change, _, err := ApplyUpdate(Doc{Goal: g}, UpdateContext{Operation: OperationCreate, Trigger: TriggerSetup}, Update{Requirements: &p}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return change.Goal
}

func TestSetupClassifiesOnlyAnUnchosenCategory(t *testing.T) {
	now := time.Now()
	finance, health := CategoryFinance, CategoryHealth
	auto, err := NewGoal(NewGoalInput{OwnerID: "o", CategoryAuto: true, Request: "帮我关注一下宁德时代"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if auto.Category != CategoryOther || !auto.Flags.CategoryAuto {
		t.Fatalf("an unchosen category starts as a guess: %+v", auto)
	}
	// The recommended rhythm follows the new category.
	got := classify(t, auto, RequirementsPatch{Category: &finance})
	if got.Category != CategoryFinance || !got.Cadence.Same(RecommendedCadence(CategoryFinance)) || got.DailyTime != "17:40" {
		t.Fatalf("classified goal = %s %+v %s", got.Category, got.Cadence, got.DailyTime)
	}
	// A rhythm given in the same turn, or set before, is kept.
	own := DailyCadence("07:15")
	if got = classify(t, auto, RequirementsPatch{Category: &finance, Cadence: &own}); !got.Cadence.Same(own) {
		t.Fatalf("cadence of this turn lost: %+v", got.Cadence)
	}
	custom := auto
	custom.Cadence, custom.DailyTime = own, own.Time
	if got = classify(t, custom, RequirementsPatch{Category: &finance}); !got.Cadence.Same(own) {
		t.Fatalf("earlier cadence lost: %+v", got.Cadence)
	}

	chosen, err := NewGoal(NewGoalInput{OwnerID: "o", Category: CategorySport, Request: "帮我每周跑 3 次"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got = classify(t, chosen, RequirementsPatch{Category: &health}); got.Category != CategorySport {
		t.Fatalf("a chosen category stays, got %s", got.Category)
	}

	// The owner's own edit settles the category.
	change, err := Patch(Doc{Goal: auto}, PatchInput{Category: &health}, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if got = classify(t, change.Goal, RequirementsPatch{Category: &finance}); got.Category != CategoryHealth {
		t.Fatalf("setup overrode the owner's category: %s", got.Category)
	}
}

// Confirming the guess is a choice too: the category is settled even when
// the value does not change.
func TestOwnerConfirmingTheGuessSettlesTheCategory(t *testing.T) {
	g, err := NewGoal(NewGoalInput{OwnerID: "o", CategoryAuto: true, Request: "每天收盘后告诉我大盘"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	same := g.Category
	change, err := Patch(Doc{Goal: g}, PatchInput{Category: &same}, "", time.Now())
	if err != nil || change.Goal.Flags.CategoryAuto {
		t.Fatalf("flags = %+v err = %v", change.Goal.Flags, err)
	}
}
