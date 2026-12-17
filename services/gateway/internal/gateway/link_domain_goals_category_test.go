package gateway

import (
	"net/http"
	"testing"
)

func TestGoalCreateCategoryAuto(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		args goalCreateArgs
		want bool
	}{
		{goalCreateArgs{Category: "finance", CategoryChosen: &yes}, false},
		{goalCreateArgs{Category: "other", CategoryChosen: &yes}, false},
		{goalCreateArgs{Category: "other", CategoryChosen: &no}, true},
		{goalCreateArgs{Category: ""}, true},
		{goalCreateArgs{Category: "sport"}, false},
		{goalCreateArgs{Category: "other"}, true},
	} {
		if got := c.args.categoryAuto(); got != c.want {
			t.Errorf("%+v: categoryAuto = %v, want %v", c.args, got, c.want)
		}
	}
}

// The arguments the phones send, through the link layer: setup's category
// wins only when the owner picked none.
func TestLinkGoalCreateClassifiesTheCategory(t *testing.T) {
	r := newGoalTestRig(t)
	setup := `帮我关注一下宁德时代 MOCK_GOAL_RESPONSE:{"category":"finance","reply":"好的"}`
	for _, c := range []struct {
		category string
		chosen   bool
		want     string
	}{{"", false, "finance"}, {"life", true, "life"}} {
		var created, got goalBody
		if status := r.call(t, "goals.create", map[string]any{"category": c.category, "category_chosen": c.chosen, "request": setup}, &created); status != http.StatusOK {
			t.Fatalf("create = %d", status)
		}
		r.idle(t, created.SessionID)
		r.call(t, "goals.get", map[string]any{"id": created.Goal["id"]}, &got)
		if got.Goal["category"] != c.want {
			t.Errorf("chosen=%v: category = %v, want %s", c.chosen, got.Goal["category"], c.want)
		}
	}
}
