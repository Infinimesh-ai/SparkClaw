package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// toolPersistenceRedactor rewrites the arguments and output of the tool
// calls it applies to before they are persisted, from the run's Workflow
// state (nil when the run is not found), and the error text of a failed
// call without it.
type toolPersistenceRedactor struct {
	Applies     func(tool string) bool
	Redact      func(state *app.WorkflowState, arguments map[string]any, output any) (map[string]any, any)
	RedactError func(text string) string
}

// toolPersistenceRedactors are registered by the composition files
// (domains*.go) and run in registration order.
var toolPersistenceRedactors []toolPersistenceRedactor

// redactToolPersistence applies every redactor that applies to tool. The
// run is read only when one applies.
func (r Runtime) redactToolPersistence(ctx context.Context, runID, tool string, arguments map[string]any, output any) (map[string]any, any, error) {
	for _, redactor := range toolPersistenceRedactors {
		if !redactor.Applies(tool) {
			continue
		}
		var state *app.WorkflowState
		run, ok, err := r.store.GetRun(ctx, runID)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			state = run.Workflow
		}
		arguments, output = redactor.Redact(state, arguments, output)
	}
	return arguments, output, nil
}

// redactToolErrorPersistence applies every redactor that applies to tool
// to the error text of a failed call.
func redactToolErrorPersistence(tool, text string) string {
	for _, redactor := range toolPersistenceRedactors {
		if redactor.Applies(tool) {
			text = redactor.RedactError(text)
		}
	}
	return text
}
