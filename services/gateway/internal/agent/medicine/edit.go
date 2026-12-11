package medicine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	medicinesvc "github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func MedicineReceiptText(receipt medicinesvc.Receipt) string {
	lines := []string{fmt.Sprintf("已写入 %d 条药品记录：", len(receipt.Items))}
	for _, change := range receipt.Items {
		if change.Deleted && change.Before != nil {
			b := change.Before
			lines = append(lines, fmt.Sprintf("已删除：%s，分类 %s，%g%s，有效期 %s，位置 %s，用途 %s，备注 %s", b.Name, medicineLabel(b.Category), b.Quantity, medicineLabel(b.Unit), medicineExpiryText(*b), b.Location, b.Usage, b.Notes))
			continue
		}
		if change.After == nil {
			continue
		}
		a := change.After
		if change.Before == nil {
			lines = append(lines, fmt.Sprintf("已新增：%s，%g%s，有效期 %s，位置 %s", a.Name, a.Quantity, medicineLabel(a.Unit), medicineExpiryText(*a), a.Location))
			continue
		}
		lines = append(lines, "已更新："+a.Name+"，"+medicineChangedFields(change.Before.Fields, a.Fields))
		if a.Quantity == 0 && change.Before.Quantity != 0 {
			lines = append(lines, "数量已变为 0")
		}
	}
	return strings.Join(lines, "\n")
}
func medicineExpiryText(item medicinesvc.Item) string {
	if item.NoExpiry {
		return "无有效期"
	}
	if item.ExpiresOn == "" {
		return "未记录"
	}
	return item.ExpiresOn
}

func medicineChangedFields(before, after medicinesvc.Fields) string {
	pairs := []struct{ label, b, a string }{
		{"名称", before.Name, after.Name}, {"分类", medicineLabel(before.Category), medicineLabel(after.Category)},
		{"数量", fmt.Sprintf("%g%s", before.Quantity, medicineLabel(before.Unit)), fmt.Sprintf("%g%s", after.Quantity, medicineLabel(after.Unit))},
		{"有效期", medicineExpiryText(medicinesvc.Item{Fields: before}), medicineExpiryText(medicinesvc.Item{Fields: after})},
		{"位置", before.Location, after.Location}, {"用途", before.Usage, after.Usage}, {"备注", before.Notes, after.Notes},
	}
	parts := []string{}
	for _, p := range pairs {
		if p.b != p.a {
			b, a := p.b, p.a
			if b == "" {
				b = "未填写"
			}
			if a == "" {
				a = "已清空"
			}
			parts = append(parts, p.label+"："+b+" → "+a)
		}
	}
	if len(parts) == 0 {
		return "字段未变化"
	}
	return strings.Join(parts, "；")
}

// ApprovedFinalAnswer answers a box edit resumed after the owner approved a
// batch with the receipt of the approved write
// (workflowprofile.ApprovedFinalAnswerProfile).
func (BoxEditProfile) ApprovedFinalAnswer(_ *app.WorkflowState, approvedCalls []app.ToolCall) (string, bool) {
	return ApprovedMedicineReceipt(approvedCalls)
}

// ApprovedMedicineReceipt is the answer after the owner approved a batch:
// the receipt of the write that ran after approval.
func ApprovedMedicineReceipt(calls []app.ToolCall) (string, bool) {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.Tool != toolspec.MedicineBoxWrite || call.Status != app.ToolCallStatusCompletedAfterApproval {
			continue
		}
		var receipt medicinesvc.Receipt
		raw, _ := json.Marshal(call.Result)
		if json.Unmarshal(raw, &receipt) != nil || len(receipt.Items) == 0 {
			return "", false
		}
		return MedicineReceiptText(receipt), true
	}
	return "", false
}
