package store

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

const EmailSourceSummaryPolicy = "policy:email-source-summaries-v1"

func emailSummaryKind(kind string) bool {
	return kind == app.EmailJobMessageSummary || kind == app.EmailJobConversationSummary
}

// Canonical dependencies exclude all generated text, classifications and viewing.
func emailSourceSummaryRefs(e *emailEngine, kind, id string) []string {
	refs := []string{EmailSourceSummaryPolicy}
	if kind == app.EmailJobMessageSummary {
		return append(refs, "source:"+id)
	}
	refs = append(refs, "members:"+id)
	for _, member := range emailList[app.EmailMail](e, emailRowsQuery{Kind: "mail", Related: id, Limit: 20}) {
		refs = append(refs, "source:"+member.ID)
	}
	return refs
}

func emailHasSourceSummaryPolicy(t app.EmailAnalysisTarget) bool {
	_, ok := t.Inputs[EmailSourceSummaryPolicy]
	return ok
}
