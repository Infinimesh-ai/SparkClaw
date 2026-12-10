package toolhub

import (
	"fmt"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// specOf is the static metadata of a built-in tool. A tool without a toolspec
// entry is a programming error, so it fails at startup.
func specOf(name string) toolspec.Spec {
	spec, ok := toolspec.Lookup(name)
	if !ok {
		panic(fmt.Sprintf("toolhub: tool %q has no toolspec entry", name))
	}
	return spec
}

// withSpecRisk sets each definition's risk and approval requirement from its
// toolspec entry.
func withSpecRisk(definitions []app.ToolDefinition) []app.ToolDefinition {
	for i := range definitions {
		spec := specOf(definitions[i].Name)
		definitions[i].Risk = spec.Risk
		definitions[i].RequiresApproval = spec.RequiresApproval
	}
	return definitions
}
