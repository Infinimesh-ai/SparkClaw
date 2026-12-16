package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

type workflowStepAction struct {
	Type      string         `json:"type"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	Reason    string         `json:"reason,omitempty"`
}

type workflowStepFinal struct {
	Type   string `json:"type"`
	Answer string `json:"answer"`
	// Verdict is set only in a gathering stage.
	Verdict *app.GatherVerdict `json:"verdict,omitempty"`
	// Unsupported is the typed outcome of a stage that offers it: no
	// visible tool implements the request.
	Unsupported bool `json:"-"`
}

type workflowStepOutput struct {
	Kind   string
	Action workflowStepAction
	Final  workflowStepFinal
}
