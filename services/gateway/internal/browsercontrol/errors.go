package browsercontrol

import "errors"

const (
	CodeInvalidRequest        = "browser_control_invalid_request"
	CodeNotConfigured         = "browser_control_not_configured"
	CodeControllerUnavailable = "browser_controller_unavailable"
	CodeExtensionUnavailable  = "browser_extension_unavailable"
	CodeExtensionRejected     = "browser_extension_rejected"
	CodeBusy                  = "browser_busy"
	CodeCleanupPending        = "browser_cleanup_pending"
	CodeCredentialStale       = "browser_credential_stale"
	CodeControllerStale       = "browser_controller_stale"
	CodeSessionNotFound       = "browser_session_not_found"
	CodeSessionStale          = "browser_session_stale"
	CodePageStale             = "browser_page_stale"
	CodeOperationUnavailable  = "browser_operation_unavailable"
	CodeScriptUnavailable     = "browser_script_unavailable"
	CodeScriptTimeout         = "browser_script_timeout"
	CodeVaultUnavailable      = "browser_control_vault_unavailable"
	CodeWriteUnknown          = "browser_write_outcome_unknown"
	CodeResultUnavailable     = "browser_result_unavailable"
	// CodeActionNotApplied: the browser proved the page did not take the
	// action (for example, fill on a <select>). Nothing changed and no
	// reconciliation is needed; another target may succeed.
	CodeActionNotApplied = "browser_action_not_applied"
	// CodeOwnerControl: the owner holds the page through the browser's
	// control swap button. Nothing was sent to the page; the run waits until
	// the owner hands control back.
	CodeOwnerControl = "browser_owner_control"
)

type Error struct {
	Code      string
	Retryable bool
	cause     error
}

func (e *Error) Error() string {
	switch e.Code {
	case CodeInvalidRequest:
		return "browser control input is invalid"
	case CodeNotConfigured:
		return "browser control is not configured"
	case CodeExtensionUnavailable:
		return "browser extension is temporarily unavailable"
	case CodeExtensionRejected:
		return "browser extension rejected the credential"
	case CodeBusy:
		return "browser profile is busy"
	case CodeCredentialStale:
		return "browser credential generation is stale"
	case CodeControllerStale, CodeSessionNotFound, CodeSessionStale, CodePageStale:
		return "browser session is stale"
	case CodeOperationUnavailable:
		return "browser operation is unavailable"
	case CodeScriptUnavailable:
		return "browser provider script is unavailable"
	case CodeScriptTimeout:
		return "browser provider script timed out"
	case CodeVaultUnavailable:
		return "encrypted browser credential storage is unavailable"
	case CodeControllerUnavailable:
		return "browser controller is temporarily unavailable"
	case CodeWriteUnknown:
		return "browser action outcome requires reconciliation; do not repeat the action"
	case CodeResultUnavailable:
		return "browser operation completed but its result is unavailable; do not repeat the action"
	case CodeActionNotApplied:
		return "browser action was not applied: the target element cannot take this action; choose another target"
	case CodeOwnerControl:
		return "the owner has taken control of the browser page"
	default:
		return "browser control operation failed"
	}
}

func (e *Error) Unwrap() error { return e.cause }

func ErrorCode(err error) string {
	var target *Error
	if errors.As(err, &target) {
		return target.Code
	}
	return ""
}

func ErrorRetryable(err error) bool {
	var target *Error
	return errors.As(err, &target) && target.Retryable
}

func newError(code string, retryable bool, cause error) *Error {
	return &Error{Code: code, Retryable: retryable, cause: cause}
}
