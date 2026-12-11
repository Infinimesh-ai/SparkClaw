package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// medicineBatchApprovalSummary names every record a frozen batch changes, so
// the owner approves the whole batch rather than one entry.
func (r Runtime) medicineBatchApprovalSummary(ctx context.Context, runID string, args map[string]any) (string, bool) {
	raw, err := json.Marshal(args["batch"])
	if err != nil {
		return "", false
	}
	var batch medicine.Batch
	if json.Unmarshal(raw, &batch) != nil || len(batch.Items) == 0 {
		return "", false
	}
	names := map[string]string{}
	if run, ok, err := r.store.GetRun(ctx, runID); err == nil && ok {
		if calls, err := r.store.ListToolCalls(ctx, run.SessionID); err == nil {
			for _, call := range calls {
				if call.RunID != runID || call.Tool != toolspec.MedicineBoxRead || !workflowprofile.ToolCallCompleted(call) {
					continue
				}
				var snapshot struct {
					Items []medicine.Item `json:"items"`
				}
				raw, _ := json.Marshal(call.Result)
				_ = json.Unmarshal(raw, &snapshot)
				for _, item := range snapshot.Items {
					names[item.ID] = item.Name
				}
			}
		}
	}
	labels := make([]string, 0, len(batch.Items))
	for _, entry := range batch.Items {
		name := strings.TrimSpace(entry.Fields.Name)
		if name == "" {
			name = names[entry.ID]
		}
		if name == "" {
			name = entry.ID
		}
		labels = append(labels, name)
	}
	verb := map[string]string{medicine.OperationCreate: "添加", medicine.OperationUpdate: "修改", medicine.OperationDelete: "删除"}[batch.Operation]
	if verb == "" {
		return "", false
	}
	return fmt.Sprintf("从药箱%s %d 条记录：%s", verb, len(labels), strings.Join(labels, "、")), true
}
