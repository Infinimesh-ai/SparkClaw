package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// receiptGroundedSummaries write the whole answer from a domain tool's
// receipt. groundedSummaryWithStrategy checks them before every other
// grounded strategy, in registration order. The composition files
// (domains*.go) register them.
var receiptGroundedSummaries []func(calls []app.ToolCall) (string, bool)
