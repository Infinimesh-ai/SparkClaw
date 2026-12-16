package agent

import (
	"encoding/json"
	"strings"
	"testing"

	medicineworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func medicineUpdatePlan(target, evidence string, delta float64, deltaText string) string {
	raw, _ := json.Marshal(medicineworkflow.MedicineEditPlan{Operation: "update", Items: []medicineworkflow.MedicinePlannedEntry{{
		Target: &medicineworkflow.MedicineTarget{Name: target}, Changes: map[string]any{"quantity_delta": delta},
		Unresolved: []medicineworkflow.MedicineUnresolved{}, Evidence: map[string]string{"target": evidence, "quantity_delta": deltaText},
	}}})
	return string(raw)
}

func seedMedicines(t *testing.T, st *store.MemoryStore, owner string, names map[string]float64) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for name, quantity := range names {
		receipt, err := medicine.New(st).Apply(t.Context(), owner, medicine.Batch{OperationID: app.NewID("seed"), Operation: "create", Items: []medicine.Entry{
			{EntryID: "one", Fields: medicine.Fields{Name: name, Category: "other", Quantity: quantity, Unit: "tablet", ExpiresOn: "2028-01-01"}}}})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = receipt.Items[0].After.ID
	}
	return ids
}

func medicineQuantities(t *testing.T, st *store.MemoryStore, owner string) map[string]float64 {
	t.Helper()
	box, err := st.ReadMedicineBox(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, item := range box.Items {
		out[item.Name] = item.Quantity
	}
	return out
}

func TestMedicineUnknownNameOffersTheBoxRecords(t *testing.T) {
	for name, evidence := range map[string]string{"not in the box": "退热片", "target not quoted": "家里那盒药"} {
		t.Run(name, func(t *testing.T) {
			r, st, s := newMedicineRuntime(t, medicineUpdatePlan("退热片", evidence, -1, "减1片"))
			ids := seedMedicines(t, st, s.OwnerID, map[string]float64{"布洛芬": 5, "感冒灵": 6})
			run, result := dispatchMedicineTest(t, r, st, s, app.RouteOperationEdit, "退热片减1片", app.MessageSourceWeb)
			if len(result.Approvals) != 1 || len(result.Approvals[0].InputForm.Entries[0].Fields) != 1 || len(result.Approvals[0].InputForm.Entries[0].Fields[0].Options) != 2 {
				t.Fatalf("%+v", result)
			}
			final := answerOwnerForm(t, r, st, run, result.Approvals[0], app.ApprovalInputValues{"entry_1": {"target": ids["布洛芬"]}})
			if got := medicineQuantities(t, st, s.OwnerID); final.Run.State != "completed" || got["布洛芬"] != 4 || got["感冒灵"] != 6 {
				t.Fatalf("state=%s box=%v", final.Run.State, got)
			}
		})
	}
}

func TestMedicineUnknownNameInEmptyBoxStaysText(t *testing.T) {
	r, st, s := newMedicineRuntime(t, medicineUpdatePlan("退热片", "退热片", -1, "减1片"))
	_, result := dispatchMedicineTest(t, r, st, s, app.RouteOperationEdit, "退热片减1片", app.MessageSourceWeb)
	if len(result.Approvals) != 0 || !strings.Contains(result.FinalAnswer, "药箱里没有 退热片 的记录") {
		t.Fatalf("%+v", result)
	}
}

func TestMedicineShortageAsksWhatIsLeft(t *testing.T) {
	r, st, s := newMedicineRuntime(t, medicineUpdatePlan("布洛芬", "布洛芬", -8, "吃了8片"))
	seedMedicines(t, st, s.OwnerID, map[string]float64{"布洛芬": 5})
	run, result := dispatchMedicineTest(t, r, st, s, app.RouteOperationEdit, "布洛芬吃了8片", app.MessageSourceWeb)
	if len(result.Approvals) != 1 {
		t.Fatalf("%+v", result)
	}
	field := result.Approvals[0].InputForm.Entries[0].Fields[0]
	if field.Name != "quantity" || !strings.Contains(field.Label, "记录为 5片，不够减 8") {
		t.Fatalf("%+v", field)
	}
	final := answerOwnerForm(t, r, st, run, result.Approvals[0], app.ApprovalInputValues{"entry_1": {"quantity": 2.0}})
	if got := medicineQuantities(t, st, s.OwnerID); final.Run.State != "completed" || got["布洛芬"] != 2 {
		t.Fatalf("state=%s box=%v", final.Run.State, got)
	}
}

// The record picked in the first form can hold too little; the second form
// keeps that pick and only asks for its quantity.
func TestMedicinePickedRecordShortageAsksASecondTime(t *testing.T) {
	r, st, s := newMedicineRuntime(t, medicineUpdatePlan("退热片", "退热片", -8, "吃了8片"))
	ids := seedMedicines(t, st, s.OwnerID, map[string]float64{"布洛芬": 5, "感冒灵": 20})
	run, result := dispatchMedicineTest(t, r, st, s, app.RouteOperationEdit, "退热片吃了8片", app.MessageSourceWeb)
	second := answerOwnerForm(t, r, st, run, result.Approvals[0], app.ApprovalInputValues{"entry_1": {"target": ids["布洛芬"]}})
	if len(second.Approvals) != 1 || second.Run.State != "approval_pending" {
		t.Fatalf("no second form: %+v", second.Run)
	}
	entry := second.Approvals[0].InputForm.Entries[0]
	if entry.Label != "布洛芬" || len(entry.Fields) != 1 || entry.Fields[0].Name != "quantity" {
		t.Fatalf("%+v", entry)
	}
	final := answerOwnerForm(t, r, st, run, second.Approvals[0], app.ApprovalInputValues{"entry_1": {"quantity": 0.0}})
	if got := medicineQuantities(t, st, s.OwnerID); final.Run.State != "completed" || got["布洛芬"] != 0 || got["感冒灵"] != 20 {
		t.Fatalf("state=%s box=%v", final.Run.State, got)
	}
}

func TestMedicineOwnerFixesStayTextWithoutForms(t *testing.T) {
	for _, tc := range []struct{ target, delta, request, want string }{
		{"退热片", "吃了1片", "退热片吃了1片", "药箱里没有 退热片 的记录；整批未写入"},
		{"布洛芬", "吃了8片", "布洛芬吃了8片", "当前数量为 5，不能减少 8；整批未写入"},
	} {
		amount := -1.0
		if tc.target == "布洛芬" {
			amount = -8
		}
		r, st, s := newMedicineRuntime(t, medicineUpdatePlan(tc.target, tc.target, amount, tc.delta))
		seedMedicines(t, st, s.OwnerID, map[string]float64{"布洛芬": 5})
		_, result := dispatchMedicineTest(t, r, st, s, app.RouteOperationEdit, tc.request, app.MessageSourceThirdPartyDevice)
		if len(result.Approvals) != 0 || !strings.Contains(result.FinalAnswer, tc.want) || medicineQuantities(t, st, s.OwnerID)["布洛芬"] != 5 {
			t.Fatalf("%s: %+v", tc.target, result)
		}
	}
}
