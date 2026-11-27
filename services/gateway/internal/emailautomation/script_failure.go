package emailautomation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
)

// scriptWaitGrace covers the extension round trip on top of a script's own
// budget.
const scriptWaitGrace = 60 * time.Second

// scriptContext bounds a controller call by the script's declared budget so a
// wedged controller cannot pin the request and the per-provider operation gate.
func scriptContext(ctx context.Context, script Script) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, script.Timeout+scriptWaitGrace)
}

func scriptFailure(provider Provider, raw json.RawMessage) error {
	var output struct {
		SchemaVersion int    `json:"schema_version"`
		Status        string `json:"status"`
		Provider      string `json:"provider"`
		Code          string `json:"code"`
	}
	if err := decodeStrictJSON(raw, &output); err != nil || output.SchemaVersion != 1 ||
		output.Status != "error" || output.Provider != provider.ID ||
		!scriptCodePattern.MatchString(output.Code) {
		return codedError(app.ToolErrorEmailScriptInvalidOutput, "Email provider script returned an invalid error")
	}
	if code, ok := hostRejectionCodes[output.Code]; ok {
		return &Error{Code: code, Message: publicScriptErrorMessage(code), localOperational: true, diagnostic: scriptFailureDetails(output.Code)}
	}
	code := normalizeScriptErrorCode(output.Code)
	local := output.Code == "email_batch_limit" || output.Code == "email_local_io" || output.Code == "email_source_conflict" || output.Code == "email_source_recovery_pending"
	return &Error{Code: code, Message: publicScriptErrorMessage(code), localOperational: local, diagnostic: scriptFailureDetails(output.Code)}
}

func mapBrowserError(err error, send bool) (mapped error) {
	defer func() {
		if typed, ok := mapped.(*Error); ok {
			typed.diagnostic = controllerFailureDetails(err)
		}
	}()
	if err == nil {
		return nil
	}
	if !send && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return err
	}
	switch browsercontrol.ErrorCode(err) {
	case browsercontrol.CodeBusy:
		return &Error{Code: app.ToolErrorEmailBrowserBusy, Message: "Email browser is busy; retry shortly", localOperational: true}
	case browsercontrol.CodeInvalidRequest:
		return codedError(app.ToolErrorEmailInvalidInput, "Email request is invalid")
	case browsercontrol.CodeNotConfigured:
		return codedError(app.ToolErrorEmailNotConfigured, "Browser control is not configured")
	case browsercontrol.CodeCredentialStale:
		return codedError(app.ToolErrorEmailAdmissionStale, "Email login admission is stale; check login status again")
	case browsercontrol.CodeScriptTimeout:
		return codedError(app.ToolErrorEmailScriptTimeout, "Email provider script timed out")
	case browsercontrol.CodeCleanupPending:
		// Rejected before any page or dispatch, for sends as well.
		return &Error{Code: app.ToolErrorEmailBrowserCleanupPending, Message: publicScriptErrorMessage(app.ToolErrorEmailBrowserCleanupPending), localOperational: true}
	case browsercontrol.CodePageStale:
		return codedError(app.ToolErrorEmailPageContractChanged, "Email provider page contract changed")
	case browsercontrol.CodeControllerUnavailable:
		if send {
			return codedError(app.ToolErrorEmailSendOutcomeUnknown, "Email send outcome is unknown and must not be retried")
		}
		return codedError(app.ToolErrorEmailProviderUnavailable, "Email provider is unavailable")
	default:
		return codedError(app.ToolErrorEmailProviderUnavailable, "Email provider is unavailable")
	}
}
