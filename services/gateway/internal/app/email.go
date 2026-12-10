package app

import (
	"slices"
	"time"
)

const (
	EmailProviderQQMail  = "qq_mail"
	EmailProviderOutlook = "outlook"
	EmailProviderGmail   = "gmail"

	EmailAccountDefault = "default"

	EmailStateNotConfigured          = IntegrationStateNotConfigured
	EmailStateLoginRequired          = "login_required"
	EmailStateReady                  = IntegrationStateReady
	EmailStateNeedsAttention         = IntegrationStateNeedsAttention
	EmailStateTemporarilyUnavailable = IntegrationStateTemporarilyUnavailable

	EmailRouteFactProvider                    = "email_provider"
	EmailRouteFactAccount                     = "email_account"
	EmailRouteFactAccountHint                 = "email_account_hint"
	EmailRouteFactSettingVersion              = "email_setting_version"
	EmailRouteFactBrowserCredentialGeneration = "email_browser_credential_generation"
	EmailRouteFactProbeRevision               = "email_probe_revision"
	EmailRouteFactSendScriptRevision          = "email_send_script_revision"
	EmailRouteFactReadScriptRevision          = "email_read_script_revision"
	EmailRouteFactValidatedAt                 = "email_validated_at"
	EmailRouteFactInvocationID                = "email_invocation_id"
)

// emailProviderIDs is the single registration point for browser-backed mail
// providers. The Controller registry (tools/browser-controller) owns each
// provider's scripts, login URL, and origins; the Gateway binds to that
// registry through the generated provider_scripts.json contract.
var emailProviderIDs = []string{EmailProviderQQMail, EmailProviderOutlook, EmailProviderGmail}

// EmailProviderCapabilities are the behaviors in which mail providers differ.
// Code outside the provider definition reads these fields instead of
// comparing provider identities.
type EmailProviderCapabilities struct {
	// ReplySubjectPrefix is the prefix the provider's reply composer puts
	// before the original subject; the composer keeps no other subject a page
	// script sets. Empty means the conventional, editable "Re: ".
	ReplySubjectPrefix string
	// MarksReadAfterPageIntake: after page intake commits a complete
	// original, the qualified reader marks it read remotely and confirms the
	// effect from a fresh provider list response.
	MarksReadAfterPageIntake bool
	// DiscoveryReceivedAt: discovery targets carry the provider receipt time.
	DiscoveryReceivedAt bool
	// SubMicrosecondReceivedAt: receipt times are finer than the Store's
	// microsecond precision, so a re-listed target compares at that precision.
	SubMicrosecondReceivedAt bool
	// SentOriginalRead: the read script can match and capture one Sent
	// original by its predicate.
	SentOriginalRead bool
	// AccountAddressMayBeInternal: the account address may be a
	// non-deliverable internal namespace, so only an explicit delivery
	// address is a contact address.
	AccountAddressMayBeInternal bool
	// Legacy15BindingDigest is the send binding digest under which a
	// release-15 pre-dispatch failure still proves "not sent"; empty when the
	// provider has no such records.
	Legacy15BindingDigest string
}

type emailProviderDefinition struct {
	displayName  string
	capabilities EmailProviderCapabilities
}

var emailProviders = map[string]emailProviderDefinition{
	EmailProviderQQMail: {displayName: "QQ Mail", capabilities: EmailProviderCapabilities{
		ReplySubjectPrefix:       "回复：",
		MarksReadAfterPageIntake: true,
		DiscoveryReceivedAt:      true,
		Legacy15BindingDigest:    EmailLegacy15QQBindingDigest,
	}},
	EmailProviderOutlook: {displayName: "Outlook", capabilities: EmailProviderCapabilities{
		DiscoveryReceivedAt:         true,
		SubMicrosecondReceivedAt:    true,
		AccountAddressMayBeInternal: true,
	}},
	EmailProviderGmail: {displayName: "Gmail", capabilities: EmailProviderCapabilities{
		SentOriginalRead: true,
	}},
}

// EmailProviderIDs returns the supported provider identities in registration
// order.
func EmailProviderIDs() []string { return slices.Clone(emailProviderIDs) }

// KnownEmailProvider reports whether id names a supported provider.
func KnownEmailProvider(id string) bool { return slices.Contains(emailProviderIDs, id) }

// EmailProviderDisplayName returns the owner-facing provider name, or "" for
// an unknown provider.
func EmailProviderDisplayName(id string) string { return emailProviders[id].displayName }

// EmailProviderCapabilitiesOf returns a provider's capabilities; an unknown
// provider has none.
func EmailProviderCapabilitiesOf(id string) EmailProviderCapabilities {
	return emailProviders[id].capabilities
}

// EmailProviderSetting is the durable, non-secret owner configuration for one
// browser-backed mail provider. Authentication remains in Chromium.
type EmailProviderSetting struct {
	OwnerID       string     `json:"owner_id"`
	Provider      string     `json:"provider"`
	Enabled       bool       `json:"enabled"`
	Default       bool       `json:"default"`
	Account       string     `json:"account"`
	AccountHint   string     `json:"account_hint,omitempty"`
	State         string     `json:"state"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	ErrorCode     string     `json:"error_code,omitempty"`
	Version       int64      `json:"version"`
	UpdatedBy     string     `json:"updated_by,omitempty"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// EmailAdmissionBinding is the fresh Runtime-owned proof that one configured
// provider was logged in immediately before a browser.email Workflow was
// created. These fields are persisted as route facts and never selected by the
// model.
type EmailAdmissionBinding struct {
	Provider                    string
	Account                     string
	AccountHint                 string
	SettingVersion              int64
	BrowserCredentialGeneration uint64
	ProbeRevision               int
	SendScriptRevision          int
	ReadScriptRevision          int
	ValidatedAt                 time.Time
}

// EmailSendRequest contains the complete approved send contract. Provider,
// account, revisions, generation, and invocation identity are Runtime-owned;
// only recipient, subject, and body originate from the model.
type EmailReplyTarget struct {
	EmailCaptureTarget
	Subject string `json:"subject"`
}

// EmailAttachmentObject identifies a bounded upload from SparkX's owned local
// files. It deliberately contains no desktop or Gateway filesystem path.
type EmailAttachmentObject struct {
	ObjectID  string `json:"object_id"`
	Version   uint64 `json:"version"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Purpose   string `json:"purpose"`
	Name      string `json:"name,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

// EmailSendAttachment binds the reviewed local file to a principal-bound object.
// Path only decodes legacy drafts so they can be rejected; it is never read.
// StagedPath is a temporary verified copy for the trusted browser runtime.
type EmailSendAttachment struct {
	LocalFileID string                `json:"local_file_id"`
	Object      EmailAttachmentObject `json:"object"`
	Path        string                `json:"path,omitempty"`
	Name        string                `json:"name"`
	SizeBytes   int64                 `json:"size_bytes"`
	SHA256      string                `json:"sha256"`
	StagedPath  string                `json:"-"`
}

const EmailSendAttachmentPurpose = "mail_send_attachment"

const EmailSendMaxAttachments = 5
const EmailSendMaxAttachmentBytes int64 = 10 << 20

type EmailSendRequest struct {
	Attachments                 []EmailSendAttachment
	To                          []string
	CC                          []string
	Mode                        string
	AccountAddress              string
	ReplyTarget                 *EmailReplyTarget
	Provider                    string
	Account                     string
	Recipient                   string
	Subject                     string
	Body                        string
	InvocationID                string
	BrowserCredentialGeneration uint64
	ProbeRevision               int
	ScriptRevision              int
	SettingVersion              int64
}

// EmailRuntimeLifecycle is kept on receipts recorded before App-CLI was
// retired. It bound a send result to an App-CLI task so the
// Gateway can acknowledge durable receipt of that exact terminal revision.
type EmailRuntimeLifecycle struct {
	OperationID      string `json:"operation_id"`
	TaskID           string `json:"task_id"`
	TerminalRevision int64  `json:"terminal_revision"`
	ResultDigest     string `json:"result_digest"`
	Acknowledged     bool   `json:"acknowledged,omitempty"`
}

type EmailSendResult struct {
	Lifecycle                   *EmailRuntimeLifecycle `json:"lifecycle,omitempty"`
	NotSent                     *EmailNotSentProof     `json:"not_sent,omitempty"`
	ProviderThreadID            string                 `json:"provider_thread_id,omitempty"`
	Provider                    string                 `json:"provider"`
	Status                      string                 `json:"status"`
	RecipientDigest             string                 `json:"recipient_digest"`
	ProviderMessageID           string                 `json:"provider_message_id,omitempty"`
	BrowserCredentialGeneration uint64                 `json:"browser_credential_generation"`
	ScriptRevision              int                    `json:"script_revision"`
}

// EmailReadRequest binds discovery or capture to Runtime-owned admission.
// A non-nil Target selects capture by identity instead of first-unread reading.
type EmailReadRequest struct {
	Provider                    string
	Account                     string
	OwnerScope                  string
	InvocationID                string
	BrowserCredentialGeneration uint64
	ProbeRevision               int
	ScriptRevision              int
	SettingVersion              int64
	Target                      *EmailCaptureTarget
	Discovery                   *EmailDiscoveryOptions
	SentMatch                   *EmailSentMatch
	// AccountAddress is supplied by the Controller only for SentMatch, from
	// the owner's unique active mailbox. It is never a public tool argument.
	AccountAddress string
}

// EmailDiscoveryOptions pins a bounded received-time observation to the admitted
// account. The recent_inbound lane is the only discovery lane. An incomplete
// observation never advances the interval boundary.
type EmailDiscoveryOptions struct {
	Lane                   string               `json:"lane"`
	AccountAddress         string               `json:"account_address"`
	IntervalStart          time.Time            `json:"interval_start"`
	IntervalEnd            time.Time            `json:"interval_end"`
	Continuation           string               `json:"continuation"`
	Limit                  int                  `json:"limit"`
	ProviderMode           string               `json:"provider_mode,omitempty"`
	RetryTargets           []EmailCaptureTarget `json:"retry_targets,omitempty"`
	SkipProviderMessageIDs []string             `json:"skip_provider_message_ids,omitempty"`
	// DirectTargetIDs marks retry targets built from qualified notification
	// identifiers. It never leaves the Gateway: the Reader treats them as
	// ordinary retry targets and prefers its own row when it lists the same ID.
	DirectTargetIDs []string `json:"-"`
}

// EmailCaptureTarget is Runtime-owned discovery evidence, never model-selected.
type EmailCaptureTarget struct {
	RecoveryCapture     *EmailCaptureVersion `json:"recovery_capture,omitempty"`
	ProviderNativeID    string               `json:"provider_native_id,omitempty"`
	ReceivedAt          *time.Time           `json:"received_at,omitempty"`
	AccountAddress      string               `json:"account_address"`
	ProviderMessageID   string               `json:"provider_message_id"`
	ProviderSelectionID string               `json:"provider_selection_id"`
	ProviderThreadID    string               `json:"provider_thread_id,omitempty"`
	Folder              string               `json:"folder,omitempty"`
}

type EmailDiscoveryCoverage struct {
	Scope             string     `json:"scope"`
	ScanComplete      bool       `json:"scan_complete"`
	ScannedRows       int        `json:"scanned_rows"`
	UnsupportedRows   int        `json:"unsupported_rows"`
	Limited           bool       `json:"limited"`
	Lane              string     `json:"lane,omitempty"`
	Continuation      string     `json:"continuation,omitempty"`
	Reason            string     `json:"reason,omitempty"`
	BoundaryQualified bool       `json:"boundary_qualified,omitempty"`
	OldestObservedAt  *time.Time `json:"oldest_observed_at,omitempty"`
	Ordering          string     `json:"ordering,omitempty"`
}

type EmailThreadTarget struct {
	AccountAddress      string `json:"account_address"`
	ProviderThreadID    string `json:"provider_thread_id"`
	ProviderSelectionID string `json:"provider_selection_id"`
	Folder              string `json:"folder"`
}

// The runtime supplies this receipt only after canonical source publication.
// Controller re-verifies its bytes and identity before opening the provider.
type EmailMarkReadRequest struct {
	Binding             EmailReadRequest
	CommittedCapture    EmailCaptureReceipt
	CaptureInvocationID string
}

type EmailMarkReadResult struct {
	SchemaVersion int                `json:"schema_version"`
	Provider      string             `json:"provider"`
	Target        EmailCaptureTarget `json:"target"`
	ReadState     string             `json:"read_state"`
	ObservedAt    time.Time          `json:"observed_at"`
}

type EmailDiscoveryResult struct {
	DeliveryAddress string                 `json:"delivery_address,omitempty"`
	AccountAliases  []string               `json:"account_aliases,omitempty"`
	SchemaVersion   int                    `json:"schema_version"`
	Provider        string                 `json:"provider"`
	Status          string                 `json:"status"`
	AccountAddress  string                 `json:"account_address"`
	Candidates      []EmailCaptureTarget   `json:"candidates"`
	Threads         []EmailThreadTarget    `json:"threads,omitempty"`
	Coverage        EmailDiscoveryCoverage `json:"coverage"`
	ObservedAt      time.Time              `json:"observed_at"`
}

// EmailCaptureReceipt references script-captured source material; it is not
// canonical Store admission or model analysis.
type EmailCaptureReceipt struct {
	ManifestPath     string `json:"manifest_path"`
	ManifestSHA256   string `json:"manifest_sha256"`
	MailID           string `json:"mail_id"`
	MailboxID        string `json:"mailbox_id"`
	CaptureID        string `json:"capture_id"`
	AttachmentsCount int    `json:"attachments_count"`
	ReadState        string `json:"read_state"`
}

type EmailReadResult struct {
	Provider                    string               `json:"provider"`
	Status                      string               `json:"status"`
	Capture                     *EmailCaptureReceipt `json:"capture"`
	BrowserCredentialGeneration uint64               `json:"browser_credential_generation"`
	ScriptRevision              int                  `json:"script_revision"`
}

// EmailPageResult is one durable browser-page checkpoint. The caller acknowledges
// PageID only after every verified capture has been published to the mail Store.
type EmailPageResult struct {
	SchemaVersion    int                   `json:"schema_version"`
	Provider         string                `json:"provider"`
	Status           string                `json:"status"`
	AccountAddress   string                `json:"account_address"`
	PageID           string                `json:"page_id"`
	Discovery        EmailDiscoveryResult  `json:"discovery"`
	DiscoveryOptions EmailDiscoveryOptions `json:"discovery_options"`
	Captures         []EmailPageCapture    `json:"captures"`
	Failures         []EmailPageFailure    `json:"failures"`
	ObservedAt       time.Time             `json:"observed_at"`
}

type EmailPageCapture struct {
	Target EmailCaptureTarget `json:"target"`
	Result EmailReadResult    `json:"result"`
}

type EmailPageFailure struct {
	Target    EmailCaptureTarget `json:"target"`
	ErrorCode string             `json:"error_code"`
	Scope     string             `json:"failure_scope"`
	Qualified bool               `json:"qualified"`
}
