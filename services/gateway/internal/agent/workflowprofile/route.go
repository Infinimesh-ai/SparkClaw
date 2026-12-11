package workflowprofile

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"

// RouteRuntime is the part of the agent Runtime a domain's route source
// or resolver uses: the stage primitives (store, model router) and the
// capability catalog. The agent Runtime implements it.
type RouteRuntime interface {
	StageRuntime
	RouteCatalog() RouteCatalog
}

// RoutingFailureReason is the route reason of a routing step that failed
// on err: a model outage, or any other failure.
func RoutingFailureReason(err error) string {
	if modelrouter.IsUnavailable(err) {
		return "model_unavailable: " + err.Error()
	}
	return "routing_failed: " + err.Error()
}

// CloneFacts copies route facts; an empty set is nil.
func CloneFacts(value map[string]string) map[string]string {
	if len(value) == 0 {
		return nil
	}
	out := make(map[string]string, len(value))
	for key, item := range value {
		out[key] = item
	}
	return out
}

// The website URL lookup's route fact and clarification reasons.
const (
	// WebsiteURLQuestionFact marks a website URL question, including a
	// pending clarification of one.
	WebsiteURLQuestionFact = "website_url_subject"
	WebsiteURLNeedsInput   = "website_url_needed"
	WebsiteURLUnavailable  = "website_url_unavailable"
)
