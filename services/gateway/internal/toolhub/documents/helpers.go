package documents

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Result is the output of one tool execution.
type Result = core.Result

// The argument readers, value readers and schema constructors live in core.
var (
	stringArg          = core.StringArg
	intArg             = core.IntArg
	boolArg            = core.BoolArg
	arrayItems         = core.ArrayItems
	numberValue        = core.NumberValue
	reportToolProgress = core.ReportToolProgress

	schema             = core.Schema
	objectSchema       = core.ObjectSchema
	strictObjectSchema = core.StrictObjectSchema
	stringSchema       = core.StringSchema
	integerSchema      = core.IntegerSchema
	booleanSchema      = core.BooleanSchema
	objectValueSchema  = core.ObjectValueSchema
	arraySchema        = core.ArraySchema
	stringArraySchema  = core.StringArraySchema
	scalarValueSchema  = core.ScalarValueSchema
)

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
