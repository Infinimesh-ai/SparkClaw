package agent

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func assessBrowserAuthentication(call app.ToolCall, fields map[string]any) browserauth.Assessment {
	status := strings.ToLower(strings.TrimSpace(stringValue(fields["browser_auth_status"])))
	pageState := strings.ToLower(strings.TrimSpace(stringValue(fields["browser_page_auth_state"])))
	pageConfidence := strings.TrimSpace(stringValue(fields["browser_page_auth_confidence"]))
	pageSignals := stringSliceValue(fields["browser_page_auth_signals"])
	if pageState == string(browserauth.Challenged) {
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: firstNonEmptyString(pageConfidence, "provider"),
			Signals:    append([]string(nil), pageSignals...),
		}
	}
	if pageState == string(browserauth.Authenticated) {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: firstNonEmptyString(pageConfidence, "provider"),
			Signals:    append([]string(nil), pageSignals...),
		}
	}
	if status == "handoff_waiting" || status == "handoff_required" || boolValue(fields["auth_challenge_detected"]) || boolValue(fields["login_handoff_required"]) {
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: "provider",
			Signals:    []string{"structured_auth_challenge"},
		}
	}
	if status == "profile_verified" || status == "authenticated" || status == "verified" || status == "signed_in" {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: "provider",
			Signals:    []string{"structured_" + status},
		}
	}
	if pageState == string(browserauth.Unknown) || status == "profile_inconclusive" {
		return browserauth.Assessment{
			State:      browserauth.Unknown,
			Confidence: firstNonEmptyString(pageConfidence, "insufficient"),
			Signals:    append([]string(nil), pageSignals...),
		}
	}
	if browserauth.TitleChallenge(firstNonEmptyString(fields["title"], fields["current_title"])) {
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: "structured_title",
			Signals:    []string{"structured_auth_title"},
		}
	}

	text := browserLoginObservationText(call, fields)
	challenge := browserauth.ObservationChallenge(text)
	authenticated := browserauth.ObservationSignedIn(text)
	if challenge && authenticated {
		return browserauth.Assessment{
			State:      browserauth.Unknown,
			Confidence: "conflicting",
			Signals:    []string{"visible_auth_challenge", "visible_authenticated_control"},
		}
	}
	if challenge {
		if call.Tool == toolspec.BrowserOpen || call.Tool == toolspec.BrowserNavigate {
			return browserauth.Assessment{
				State:      browserauth.Unknown,
				Confidence: "untrusted_page_text",
				Signals:    []string{"untrusted_auth_text"},
			}
		}
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: "visible_ui",
			Signals:    []string{"visible_auth_challenge"},
		}
	}
	if authenticated {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: "visible_ui",
			Signals:    []string{"visible_authenticated_control"},
		}
	}
	if value, ok := fields["auth_challenge_detected"]; ok && !boolValue(value) && (boolValue(fields["rendered"]) || status != "") {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: "provider_negative",
			Signals:    []string{"structured_no_auth_challenge"},
		}
	}
	return browserauth.Assessment{State: browserauth.Unknown, Confidence: "insufficient"}
}

func addBrowserAuthAssessmentFields(fields map[string]any, assessment browserauth.Assessment) {
	fields["auth_evidence_state"] = string(assessment.State)
	fields["auth_evidence_confidence"] = assessment.Confidence
	if len(assessment.Signals) > 0 {
		fields["auth_evidence_signals"] = append([]string(nil), assessment.Signals...)
	}
}
