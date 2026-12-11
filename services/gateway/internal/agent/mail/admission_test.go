package mail

import (
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type testToolCodedError struct{ code app.ToolErrorCode }

func (e testToolCodedError) Error() string                    { return "coded failure" }
func (e testToolCodedError) ToolErrorCode() app.ToolErrorCode { return e.code }

func TestEmailAdmissionReasonKeepsStableCodeAndDiagnostic(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{errEmailOperationUnsupported, "email_operation_unsupported: Unsupported email operation"},
		{errEmailAdmissionUnavailable, "email_unsupported_here: Browser email is not configured"},
		{testToolCodedError{app.ToolErrorEmailLoginRequired}, "email_login_required: coded failure"},
		{testToolCodedError{app.ToolErrorEmailBrowserBusy}, "email_browser_busy: coded failure"},
		{errors.New("Email login admission returned an incomplete binding"), "email_admission_unavailable: Email login admission returned an incomplete binding"},
	} {
		if got := AdmissionReason(test.err); got != test.want {
			t.Fatalf("AdmissionReason(%v) = %q, want %q", test.err, got, test.want)
		}
	}
}
