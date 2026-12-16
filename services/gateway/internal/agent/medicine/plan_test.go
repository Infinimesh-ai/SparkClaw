package medicine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	medicinesvc "github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
)

func TestMedicineModelPlanRejectsDuplicateFields(t *testing.T) {
	if _, err := DecodeMedicineModelPlan(`{"items":[{"action":"create","changes":[{"field":"name","value":"甲","evidence":"甲"},{"field":"name","value":"乙","evidence":"乙"}],"unresolved":[]}]}`); err == nil {
		t.Fatal("duplicate changed field accepted")
	}
	if _, err := DecodeMedicinePlan(`{"operation":"create","operation":"delete","items":[]}`); err == nil {
		t.Fatal("duplicate operation accepted")
	}
}

func TestMedicineAmbiguousRequestedCategoryRequiresCompletion(t *testing.T) {
	base := medicinesvc.Item{ID: "medicine_one", Version: 3, Fields: medicinesvc.Fields{Name: "布洛芬", Category: "pain", Quantity: 1, Unit: "box", NoExpiry: true}}
	plan := MedicineEditPlan{Operation: "update", Items: []MedicinePlannedEntry{{Target: &MedicineTarget{Name: "布洛芬"}, Changes: map[string]any{}, Unresolved: []MedicineUnresolved{{Field: "category", Reason: "ambiguous"}}, Evidence: map[string]string{"target": "布洛芬"}}}}
	draft, form, err := FreezeMedicinePlan(plan, []medicinesvc.Item{base}, "run", "布洛芬分类改一下", true)
	if err != nil || form == nil || len(form.Entries) != 1 || len(form.Entries[0].Fields) != 1 || form.Entries[0].Fields[0].Name != "category" {
		t.Fatalf("form=%+v err=%v", form, err)
	}
	batch, err := MaterializeMedicineBatch(draft, app.ApprovalInputValues{"entry_1": {"category": "fever"}})
	if err != nil || batch.Items[0].BaseVersion != 3 || batch.Items[0].Fields.Category != "fever" || batch.Items[0].Fields.Quantity != 1 {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
}

func TestMedicineModelPlanTakesActionPerEntry(t *testing.T) {
	update := `{"action":"update","changes":[{"field":"quantity_delta","value":-2,"evidence":"减两粒"}],"target":{"name":"布洛芬","expires_on":"","location":"","evidence":"布洛芬"},"unresolved":[]}`
	plan, err := DecodeMedicineModelPlan(`{"items":[` + update + `,` + strings.ReplaceAll(update, "布洛芬", "感冒灵") + `]}`)
	if err != nil || plan.Operation != "update" || len(plan.Items) != 2 {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	if _, err := DecodeMedicineModelPlan(`{"items":[` + update + `,{"action":"delete","changes":[],"target":{"name":"碘伏","expires_on":"","location":"","evidence":"碘伏"},"unresolved":[]}]}`); !errors.Is(err, ErrMedicineMixedOperations) {
		t.Fatalf("mixed actions err=%v", err)
	}
	if _, err := DecodeMedicineModelPlan(`{"items":[` + strings.Replace(update, `"update"`, `"mixed"`, 1) + `]}`); err == nil || errors.Is(err, ErrMedicineMixedOperations) || errors.Is(err, ErrMedicineBatchLimit) {
		t.Fatalf("unknown action must be repairable, err=%v", err)
	}
	// A delete writes no fields, so stray changes and field gaps cannot block it.
	plan, err = DecodeMedicineModelPlan(`{"items":[{"action":"delete","changes":[{"field":"location","value":"","evidence":"药箱里"}],"target":{"name":"蒙脱石散","expires_on":"","location":"","evidence":"蒙脱石散"},"unresolved":[{"field":"expiry","reason":"missing"},{"field":"target","reason":"ambiguous"}]}]}`)
	if err != nil || plan.Operation != "delete" || len(plan.Items[0].Changes) != 0 || len(plan.Items[0].Unresolved) != 1 || plan.Items[0].Unresolved[0].Field != "target" {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
}

func TestMedicineTargetCandidatesNarrowByTier(t *testing.T) {
	items := []medicinesvc.Item{
		{ID: "a", Fields: medicinesvc.Fields{Name: "布洛芬缓释胶囊", Location: "客厅抽屉"}},
		{ID: "b", Fields: medicinesvc.Fields{Name: "布洛芬混悬液", Location: "卧室柜子"}},
		{ID: "c", Fields: medicinesvc.Fields{Name: "感冒灵颗粒", Location: "客厅抽屉"}},
		{ID: "d", Fields: medicinesvc.Fields{Name: "碘伏", Location: "卫生间", NoExpiry: true}},
	}
	ids := func(target MedicineTarget, items []medicinesvc.Item) string {
		out := []string{}
		for _, item := range MedicineTargetCandidates(target, items) {
			out = append(out, item.ID)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		target MedicineTarget
		want   string
	}{
		{MedicineTarget{Name: "感冒灵"}, "c"},
		{MedicineTarget{Name: "布洛芬"}, "a,b"},
		{MedicineTarget{Name: "布洛芬", Location: "卧室"}, "b"},
		{MedicineTarget{Name: "碘伏消毒液"}, "d"},
		{MedicineTarget{Name: "阿莫西林"}, ""},
		{MedicineTarget{Name: "感冒灵", Location: "药箱"}, ""},
	} {
		if got := ids(c.target, items); got != c.want {
			t.Errorf("target=%+v got=%q want=%q", c.target, got, c.want)
		}
	}
	// An exact or normalized name wins over longer names that contain it.
	withExact := append([]medicinesvc.Item{{ID: "e", Fields: medicinesvc.Fields{Name: "布 洛芬"}}}, items...)
	if got := ids(MedicineTarget{Name: "布洛芬"}, withExact); got != "e" {
		t.Fatalf("got=%q", got)
	}
}

func TestMedicineUnclearUpdateNameAsksForTargetNotRename(t *testing.T) {
	base := medicinesvc.Item{ID: "medicine_one", Version: 2, Fields: medicinesvc.Fields{Name: "布洛芬缓释胶囊", Category: "fever", Quantity: 12, Unit: "capsule", NoExpiry: true}}
	plan := MedicineEditPlan{Operation: "update", Items: []MedicinePlannedEntry{{Target: &MedicineTarget{Name: "布洛芬"}, Changes: map[string]any{"quantity_delta": -2.0}, Unresolved: []MedicineUnresolved{{Field: "name", Reason: "ambiguous"}}, Evidence: map[string]string{"target": "布洛芬", "quantity_delta": "减两粒"}}}}
	draft, form, err := FreezeMedicinePlan(plan, []medicinesvc.Item{base}, "run", "布洛芬减两粒", true)
	if err != nil || form == nil || len(form.Entries[0].Fields) != 1 || form.Entries[0].Fields[0].Name != "target" || len(form.Entries[0].Fields[0].Options) != 1 {
		t.Fatalf("form=%+v err=%v", form, err)
	}
	batch, err := MaterializeMedicineBatch(draft, app.ApprovalInputValues{"entry_1": {"target": base.ID}})
	if err != nil || batch.Items[0].Fields.Name != base.Name || batch.Items[0].Fields.Quantity != 10 {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
}

func TestMedicineReceiptNotesZeroOnlyWhenQuantityReachesIt(t *testing.T) {
	item := func(quantity float64, location string) *medicinesvc.Item {
		return &medicinesvc.Item{Fields: medicinesvc.Fields{Name: "氯雷他定片", Quantity: quantity, Unit: "tablet", Location: location}}
	}
	moved := MedicineReceiptText(medicinesvc.Receipt{Items: []medicinesvc.Change{{Before: item(0, "卧室柜子"), After: item(0, "客厅抽屉")}}})
	used := MedicineReceiptText(medicinesvc.Receipt{Items: []medicinesvc.Change{{Before: item(2, "客厅抽屉"), After: item(0, "客厅抽屉")}}})
	if strings.Contains(moved, "数量已变为 0") || !strings.Contains(used, "数量已变为 0") {
		t.Fatalf("moved=%q used=%q", moved, used)
	}
}
