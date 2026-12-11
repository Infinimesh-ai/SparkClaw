package agent

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
)

var stringValue = workflowprofile.StringValue

var stringSliceValue = workflowprofile.StringSliceValue

var anyMap = workflowprofile.AnyMap

var anySlice = workflowprofile.AnySlice

var cloneAnyMap = workflowprofile.CloneAnyMap

func firstPresent(values map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := values[key]; ok && strings.TrimSpace(stringValue(value)) != "" && stringValue(value) != "<nil>" {
			return value
		}
	}
	return nil
}

var intLikeValue = workflowprofile.IntLikeValue

var boolLikeValue = workflowprofile.BoolLikeValue
