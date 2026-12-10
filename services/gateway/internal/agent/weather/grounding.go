// Grounded summary builders for the weather-card strategy.
package weather

import (
	"path/filepath"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// CardSummary is the grounded answer once a weather card is rendered.
func CardSummary(calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Tool != toolspec.MediaRenderWeatherCard || !workflowprofile.ToolCallCompleted(call) {
			continue
		}
		result, ok := workflowprofile.AnyMap(call.Result)
		if !ok {
			continue
		}
		mediaPath := strings.TrimSpace(workflowprofile.StringValue(result["media_path"]))
		if mediaPath == "" {
			mediaPath = strings.TrimSpace(workflowprofile.StringValue(result["uri"]))
			mediaPath = strings.TrimPrefix(mediaPath, "workspace://")
		}
		if mediaPath == "" || !strings.HasPrefix(filepath.ToSlash(mediaPath), "media/") {
			continue
		}
		return "天气卡片已生成。", true
	}
	return "", false
}

// FailureSummary is the grounded answer when the card could not be made.
func FailureSummary(calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Tool != toolspec.MediaRenderWeatherCard {
			continue
		}
		if workflowprofile.ToolCallCompleted(call) {
			return "", false
		}
		if !call.Status.Failed() && call.Error == "" {
			return "", false
		}
		reason := strings.TrimSpace(call.Error)
		if reason == "" {
			reason = "Info weather evidence or card rendering failed"
		}
		return "天气查询失败：" + reason, true
	}
	return "", false
}
