package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

var (
	uniqueNonEmpty = workflowprofile.UniqueNonEmpty
)
