package browser

import (
	_ "embed"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

//go:embed scripts/browser_readability.js
var browserReadabilityAdapterScript string

var (
	stringArg = core.StringArg
	intArg    = core.IntArg
	boolArg   = core.BoolArg
)

func stringList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := []string{}
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
