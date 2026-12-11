package workflowprofile

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// ScheduleAction is a typed scheduled-task action the owner submits through
// a client instead of a sentence. It is routed without intent routing. Nil
// fields leave the schedule's value unchanged.
type ScheduleAction struct {
	Operation         app.RouteOperation
	ScheduleID        string
	ExpectedUpdatedAt string
	Text              *string
	DueTime           *string
	Timezone          *string
	Recurrence        *string
}
