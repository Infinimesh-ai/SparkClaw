package emailmanagement

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"regexp"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Generated Store identities, and op3 identities App-CLI issued before its retirement.
var sendDiagnosticID = regexp.MustCompile(`^(?:email_send_(?:[0-9a-f]{16}|fallback)|op3\.(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})\.[0-9a-f]{32})$`)

// Caller-supplied draft IDs may be descriptive. Hash them with their owner;
// operation IDs are emitted only in the product's generated identity formats.
func recordSendDiagnostic(owner string, d store.EmailDraft, stage, mode, outcome string, cause error) {
	digest := sha256.Sum256([]byte(owner + "\x00" + d.ID))
	invocation := ""
	if d.Snapshot != nil {
		id := d.Snapshot.InvocationID
		if sendDiagnosticID.MatchString(id) {
			invocation = id
		}
	}
	detail := emailautomation.FailureDetails(cause)
	if code := diagnosticStoreCode(cause); code != "" {
		detail = emailautomation.FailureDiagnostic{Code: code, Stage: stage, Source: "store"}
	}
	slog.Info("email send boundary", "schema_version", 1, "draft_scope_sha256", hex.EncodeToString(digest[:]), "operation_id", invocation,
		"stage", stage, "identity_mode", mode, "business_outcome", outcome,
		"business_persisted", (stage == "persist_result" && cause == nil) || stage == "ack", "evidence", "boundary_only",
		"cause_code", detail.Code, "cause_stage", detail.Stage, "cause_source", detail.Source)
}
