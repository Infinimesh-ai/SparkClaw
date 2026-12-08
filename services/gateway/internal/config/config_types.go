package config

import (
	"encoding/json"
	"errors"
	"regexp"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
)

const (
	LocalMindMCPServerKey          = "localmind"
	LocalMindMCPServerName         = "localmind-ai"
	LocalMindMCPProtocolVersion    = "2025-06-18"
	LocalMindMCPDefaultNamespace   = "localmind"
	LocalMindMCPDefaultMaxResponse = int64(16 << 20)
)

var (
	mcpServerNamePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	environmentNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	webChatProxyTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)
)

type Config struct {
	Gateway       GatewayConfig              `json:"gateway"`
	JingSiLAN     JingSiLANConfig            `json:"jingsi_lan"`
	JingSiRuntime JingSiRuntimeConfig        `json:"jingsi_runtime_v1"`
	Model         ModelConfig                `json:"model"`
	Speech        SpeechConfig               `json:"speech"`
	ISCPPairing   ISCPPairingConfig          `json:"iscp_pairing"`
	MCPAccess     MCPAccessConfig            `json:"mcp_access"`
	MCPServers    map[string]MCPServerConfig `json:"mcp_servers,omitempty"`
	MCDSelection  MCDSelectionConfig         `json:"mcd_selection"`
	Plugins       PluginsConfig              `json:"plugins"`
	Tools         ToolsConfig                `json:"tools"`
	Security      SecurityConfig             `json:"security"`
	Sandbox       SandboxConfig              `json:"sandbox"`
	Adapters      AdapterConfig              `json:"adapters"`
	Memory        MemoryConfig               `json:"memory"`
	// PassiveNotifications bounds the durable ISCP notification inbox.
	PassiveNotifications PassiveNotificationsConfig `json:"passive_notifications"`
	EmailIntake          EmailIntakeConfig          `json:"email_intake"`
	Workspaces           WorkspaceConfig            `json:"workspaces"`
	Storage              StorageConfig              `json:"storage"`
	State                StateConfig                `json:"state"`
	Runtime              RuntimeConfig              `json:"runtime"`
	Logging              LoggingConfig              `json:"logging"`
	// Warnings collects load-time findings that do not block startup, such
	// as a remote model endpoint configured without an API key. Load fills
	// it and the entrypoint logs each entry.
	Warnings []string `json:"-"`
}

type MCDSelectionConfig struct {
	Enabled               bool     `json:"enabled"`
	CartEnabled           bool     `json:"cart_enabled,omitempty"`
	PurchaseEnabled       bool     `json:"purchase_enabled,omitempty"`
	QualifiedEatTypes     []string `json:"qualified_eat_types"`
	HelperPython          string   `json:"helper_python,omitempty"`
	RuntimeManifestSHA256 string   `json:"runtime_manifest_sha256,omitempty"`
}

type JingSiLANConfig struct {
	Enabled         bool   `json:"enabled"`
	SessionID       string `json:"session_id,omitempty"`
	MaxMessageBytes int    `json:"max_message_bytes"`
}

// JingSiRuntimeConfig owns the accepted JingSi→SparkClaw Runtime v1 surface.
// The bearer itself is secret-only and can only enter through the environment
// or an owner-only file; it is never serialized back into public config.
//
// RetentionDays bounds the state directory: terminal execution records and
// negative fences older than this are deleted by an hourly sweep. Zero keeps
// every record forever. The window must exceed the longest reconciliation
// delay JingSi may need, because a forgotten key can be bound again.
type JingSiRuntimeConfig struct {
	Enabled         bool   `json:"enabled"`
	StateDir        string `json:"state_dir"`
	BearerTokenFile string `json:"bearer_token_file,omitempty"`
	MaxConcurrent   int    `json:"max_concurrent"`
	RetentionDays   int    `json:"retention_days"`

	BearerToken string `json:"-"`
}

type GatewayConfig struct {
	Bind            string `json:"bind"`
	Port            int    `json:"port"`
	PairingRequired bool   `json:"pairing_required"`
	RemoteAccess    string `json:"remote_access"`
	APIToken        string `json:"api_token,omitempty"`
	// A complete pair enables native HTTPS, including the workbench WSS host route.
	TLSCertFile string `json:"tls_cert_file,omitempty"`
	TLSKeyFile  string `json:"tls_key_file,omitempty"`
	// DeploymentID binds local workbench clients to one persistent product
	// installation. DesktopClientFile is an installation-only provisioning
	// input and is never exposed through the public configuration projection.
	DeploymentID        string `json:"-"`
	DesktopClientFile   string `json:"-"`
	LocalManagementFile string `json:"-"`
	// WebChatProxyToken authenticates the private WebChat reverse proxy only
	// for the local pairing bootstrap. It is never a client or owner token.
	WebChatProxyToken string `json:"-"`
	// BridgeToken is the dedicated credential for the loopback ISCP bridge
	// dispatch routes. When set, bridge dispatch requires exactly this bearer
	// token; when empty, bridge dispatch requires gateway authentication and
	// fails closed (503) in the no-auth posture.
	BridgeToken string          `json:"bridge_token,omitempty"`
	RateLimit   RateLimitConfig `json:"rate_limit"`
	// Link layer (docs/client-link-layer-design.md). LinkStateDir is shared
	// with the ISCP connector and enables the link entry; LinkLANAddr also
	// enables the LAN connector. Never projected.
	LinkStateDir string `json:"-"`
	LinkLANAddr  string `json:"-"`
	LinkLANHosts string `json:"-"` // comma-separated
	LinkOwnerID  string `json:"-"`
	// APNs token authentication for link device pushes. All three are
	// needed; without them pushes are off and devices are told so.
	// Never projected.
	APNSKeyFile string `json:"-"`
	APNSKeyID   string `json:"-"`
	APNSTeamID  string `json:"-"`
}

type RateLimitConfig struct {
	Enabled           bool `json:"enabled"`
	RequestsPerMinute int  `json:"requests_per_minute"`
	Burst             int  `json:"burst"`
}

type ModelConfig struct {
	CapacityProfile string       `json:"capacity_profile"`
	CapacityCatalog string       `json:"capacity_catalog"`
	Fast            ModelProfile `json:"fast"`
	Deep            ModelProfile `json:"deep"`
	Embedding       ModelProfile `json:"embedding"`
	Guard           ModelProfile `json:"guard"`
	// Mock is resolved from the selected capacity profile; it is not a
	// file or environment knob.
	Mock               bool `json:"-"`
	HTTPTimeoutSeconds int  `json:"http_timeout_seconds"`
	// APIKey is the bearer token sent to every OpenAI-compatible model
	// server. It is secret-only: OPENAI_API_KEY in the environment, never
	// the config file.
	APIKey string `json:"-"`
}

type ModelProfile struct {
	Name                  string                                  `json:"name"`
	BaseURL               string                                  `json:"base_url"`
	Model                 string                                  `json:"model"`
	CapacityPhysicalModel string                                  `json:"-"`
	ContextTokens         int                                     `json:"-"`
	OutputBudgets         map[modelcapacity.OutputBudgetClass]int `json:"-"`
	// Thinking and VisionGridPixels describe the physical model behind the
	// lane; both come from the selected capacity profile.
	Thinking         ThinkingMode `json:"-"`
	VisionGridPixels int          `json:"-"`
}

// ThinkingMode is a physical model's chat-template thinking switch.
type ThinkingMode string

const (
	// ThinkingUnset sends no thinking switch (the model server's default).
	ThinkingUnset ThinkingMode = ""
	ThinkingOff   ThinkingMode = "off"
	ThinkingOn    ThinkingMode = "on"
)

type SpeechConfig struct {
	Enabled         bool     `json:"enabled"`
	Backend         string   `json:"backend"`
	BaseURL         string   `json:"base_url"`
	AllowedHosts    []string `json:"allowed_hosts"`
	Model           string   `json:"model"`
	DefaultLanguage string   `json:"default_language"`
	TimeoutSeconds  int      `json:"timeout_seconds"`
	MaxAudioSeconds int      `json:"max_audio_seconds"`
	MaxUploadBytes  int64    `json:"max_upload_bytes"`
	MaxConcurrency  int      `json:"max_concurrency"`
	MaxPending      int      `json:"max_pending"`
	RetainAudio     bool     `json:"retain_audio"`
}

type ISCPPairingConfig struct {
	Enabled               bool   `json:"enabled"`
	DomainID              string `json:"domain_id,omitempty"`
	AuthorityURL          string `json:"authority_url,omitempty"`
	TokenEnv              string `json:"token_env,omitempty"`
	TokenFile             string `json:"token_file,omitempty"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
	ResponseBodyMaxBytes  int64  `json:"response_body_max_bytes"`
	TicketTTLSeconds      int    `json:"ticket_ttl_seconds"`
	ExpectedTicketType    string `json:"expected_ticket_type"`
}

type MCPAccessConfig struct {
	LocalDomainID string `json:"local_domain_id"`
	// AllowedOrigins lists additional web origins that may reach the /mcp
	// endpoint from a browser context. Loopback and gateway-bind origins are
	// always allowed; an empty list keeps the endpoint loopback/same-origin
	// only. Requests without an Origin header are unaffected.
	AllowedOrigins []string `json:"allowed_origins,omitempty"`
}

type PluginsConfig struct {
	Entries PluginEntriesConfig `json:"entries"`
}

type PluginEntriesConfig struct {
	InfinimeshInfo InfinimeshInfoPluginConfig `json:"infinimeshInfo"`
}

type InfinimeshInfoPluginConfig struct {
	Config InfinimeshInfoConfig `json:"config"`
}

type InfinimeshInfoConfig struct {
	BaseURL               string `json:"baseUrl"`
	TokenBatchSize        int    `json:"tokenBatchSize"`
	MaxAttempts           int    `json:"maxAttempts"`
	RetryBaseDelayMS      int    `json:"retryBaseDelayMs"`
	RequestTimeoutSeconds int    `json:"requestTimeoutSeconds"`
	ResponseBodyMaxBytes  int64  `json:"responseBodyMaxBytes"`
	Language              string `json:"language"`
	MaxSources            int    `json:"maxSources"`
	LicenseID             string `json:"-"`
	LicenseKey            string `json:"-"`
}

func (cfg InfinimeshInfoConfig) Configured() bool {
	return infinimeshinfo.Config{
		LicenseID:  cfg.LicenseID,
		LicenseKey: cfg.LicenseKey,
	}.Configured()
}

type ToolsConfig struct {
	Web               WebToolsConfig              `json:"web"`
	BrowserAutomation BrowserAutomationToolConfig `json:"browserAutomation"`
	Reminders         RemindersToolConfig         `json:"reminders"`
	Notifications     NotificationsToolConfig     `json:"notifications"`
}

type WebToolsConfig struct {
	Search WebSearchToolConfig `json:"search"`
}

type WebSearchToolConfig struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"`
}

// BrowserAutomationProvider is the only browser automation backend; the
// provider field exists for configuration compatibility and must name it.
const BrowserAutomationProvider = "playwright-extension"

type BrowserAutomationToolConfig struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"`
	Profile  string `json:"profile"`
}

type RemindersToolConfig struct {
	Enabled             bool   `json:"enabled"`
	DefaultChannel      string `json:"defaultChannel"`
	MaxDeliveryAttempts int    `json:"maxDeliveryAttempts"`
}

type NotificationsToolConfig struct {
	Channels map[string]NotificationChannelConfig `json:"channels"`
}

type NotificationChannelConfig struct {
	Enabled            bool   `json:"enabled"`
	Provider           string `json:"provider"`
	BaseURL            string `json:"baseUrl"`
	CDNBaseURL         string `json:"cdnBaseUrl,omitempty"`
	Token              string `json:"token,omitempty"`
	Recipient          string `json:"recipient,omitempty"`
	UpdateMode         string `json:"updateMode,omitempty"`
	PollTimeoutSeconds int    `json:"pollTimeoutSeconds,omitempty"`
	PrivateChatsOnly   bool   `json:"privateChatsOnly,omitempty"`
	MaxDownloadBytes   int64  `json:"maxDownloadBytes,omitempty"`
	MaxAttachments     int    `json:"maxAttachments,omitempty"`
	MaxVoiceSeconds    int    `json:"maxVoiceSeconds,omitempty"`
	MaxConcurrency     int    `json:"maxConcurrency,omitempty"`
	MaxPending         int    `json:"maxPending,omitempty"`
}

type MCPServerConfig struct {
	URL                     string   `json:"url,omitempty"`
	TokenEnv                string   `json:"token_env,omitempty"`
	TokenFile               string   `json:"token_file,omitempty"`
	Transport               string   `json:"transport,omitempty"`
	URLEnv                  string   `json:"url_env,omitempty"`
	BearerTokenEnv          string   `json:"bearer_token_env,omitempty"`
	Namespace               string   `json:"namespace,omitempty"`
	ExpectedServerName      string   `json:"expected_server_name,omitempty"`
	ProtocolVersion         string   `json:"protocol_version,omitempty"`
	AllowMutations          bool     `json:"allow_mutations,omitempty"`
	AllowPrivateHTTP        bool     `json:"allow_private_http,omitempty"`
	ToolAllow               []string `json:"tool_allow,omitempty"`
	ToolDeny                []string `json:"tool_deny,omitempty"`
	RequestTimeoutSeconds   int      `json:"request_timeout_seconds,omitempty"`
	LongCallGraceSeconds    int      `json:"long_call_grace_seconds,omitempty"`
	MaxResponseBytes        int64    `json:"max_response_bytes,omitempty"`
	StateOutputMaxBytes     int      `json:"state_output_max_bytes,omitempty"`
	ArchiveOutputMaxBytes   int      `json:"archive_output_max_bytes,omitempty"`
	RefreshIntervalSeconds  int      `json:"refresh_interval_seconds,omitempty"`
	DiscoveryRefreshSeconds int      `json:"discovery_refresh_seconds,omitempty"`
	ResponseBodyMaxBytes    int64    `json:"response_body_max_bytes,omitempty"`
}

type SecurityConfig struct {
	ExternalContentUntrusted              bool                 `json:"external_content_untrusted"`
	ApprovalRequiredForDangerousTools     bool                 `json:"approval_required_for_dangerous_tools"`
	SandboxRequiredForMutatingTools       bool                 `json:"sandbox_required_for_mutating_tools"`
	DangerousToolsRequireDeepVerification bool                 `json:"dangerous_tools_require_deep_verification"`
	DeniedTools                           []string             `json:"denied_tools"`
	ApprovalRequiredTools                 []string             `json:"approval_required_tools"`
	ToolPolicyPath                        string               `json:"tool_policy_path"`
	BrowserReadAllowHosts                 []string             `json:"browser_read_allow_hosts"`
	OperatorControls                      OperatorToolControls `json:"operator_controls"`
}

type OperatorToolControls struct {
	WebAccess       *bool  `json:"web_access,omitempty"`
	WorkspaceFiles  *bool  `json:"workspace_files,omitempty"`
	ShellCommands   *bool  `json:"shell_commands,omitempty"`
	FileChanges     string `json:"file_changes,omitempty"`
	ExternalActions string `json:"external_actions,omitempty"`
}

func (controls OperatorToolControls) Validate() error {
	if controls.FileChanges != "" && controls.FileChanges != "default" && controls.FileChanges != "ask" ||
		controls.ExternalActions != "" && controls.ExternalActions != "current" && controls.ExternalActions != "ask" && controls.ExternalActions != "block" {
		return errors.New("invalid operator tool controls")
	}
	return nil
}

type MemoryConfig struct {
	Enabled              bool     `json:"enabled"`
	WritePolicy          string   `json:"write_policy"`
	AllowSensitiveMemory bool     `json:"allow_sensitive_memory"`
	RetentionDays        int      `json:"retention_days"`
	RedactPatterns       []string `json:"redact_patterns"`
}

// PassiveNotificationsConfig bounds the durable passive-notification inbox
// fed by the ISCP bridge. MaxPerOwner caps stored records per owner (read
// records are evicted oldest-first before unread ones); RetentionDays expires
// records like memory.retention_days does for memories. Zero disables the
// respective bound; replaying an idempotency key whose record was pruned
// re-creates the notification.
type PassiveNotificationsConfig struct {
	MaxPerOwner   int `json:"max_per_owner"`
	RetentionDays int `json:"retention_days"`
}

// EmailIntakeConfig gates the use of provider notification identifiers.
// PushDirectFetch lets a provider whose notification identifiers named the
// list's own row for PushQualificationThreshold consecutive natural arrivals
// pass them to the Reader as exact capture targets; any mismatch or failed
// direct capture returns it to list-only discovery. QualifiedPollIntervalSeconds
// relaxes that provider's periodic sweep only while it stays qualified and
// direct fetch is on; 0 keeps the current cadence.
type EmailIntakeConfig struct {
	PushDirectFetch              bool `json:"push_direct_fetch"`
	PushQualificationThreshold   int  `json:"push_qualification_threshold"`
	QualifiedPollIntervalSeconds int  `json:"qualified_poll_interval_seconds"`
}

type SandboxConfig struct {
	Enabled         bool   `json:"enabled"`
	Backend         string `json:"backend"`
	RunnerURL       string `json:"runner_url"`
	Image           string `json:"image"`
	Network         string `json:"network"`
	WorkspaceAccess string `json:"workspace_access"`
	HostAccess      string `json:"host_access"`
}

type AdapterConfig struct {
	BrowserAutomation BrowserAutomationAdapterConfig `json:"browserAutomation"`
	DocumentOCR       DocumentOCRAdapterConfig       `json:"documentOCR"`
	PPTXVisualQA      PPTXVisualQAAdapterConfig      `json:"pptxVisualQA"`
}

type BrowserAutomationAdapterConfig struct {
	TimeoutMS            int                       `json:"timeoutMs"`
	StartupTimeoutMS     int                       `json:"startupTimeoutMs"`
	SettleTimeoutMS      int                       `json:"settleTimeoutMs"`
	SettleQuietPeriodMS  int                       `json:"settleQuietPeriodMs"`
	SettlePollIntervalMS int                       `json:"settlePollIntervalMs"`
	RouteRebindLimit     int                       `json:"routeRebindLimit"`
	PlaywrightExtension  PlaywrightExtensionConfig `json:"playwrightExtension"`
	MailScripts          MailScriptsConfig         `json:"mailScripts"`
}

// MailScriptsConfig connects Gateway to the Automation Script MCP server
// that runs the mail userscripts (docs/mail-userscripts-contract.md). Mail
// browser automation is available once TokenFile is set.
type MailScriptsConfig struct {
	// Endpoint is the Automation Script MCP server in --http mode on loopback.
	Endpoint string `json:"endpoint"`
	// TokenFile holds its bearer token; it must be private to the service user.
	TokenFile      string `json:"tokenFile"`
	PollIntervalMS int    `json:"pollIntervalMs"`
	// SocketPath, when set, carries the endpoint's HTTP over this Unix socket
	// (a host forwarder for a containerized Gateway).
	SocketPath string `json:"socketPath"`
	// AttachmentSocket makes the send attachment endpoint listen on this Unix
	// socket; AttachmentURL is the loopback base the browser reaches it at.
	AttachmentSocket string `json:"attachmentSocket"`
	AttachmentURL    string `json:"attachmentURL"`
	// DownloadDirectory is the browser download root as Gateway sees it; it
	// is used until the extension confirms one and must then agree with it.
	DownloadDirectory string `json:"downloadDirectory"`
}

type PlaywrightExtensionConfig struct {
	ControllerSocket string `json:"controllerSocket"`
	ProfileID        string `json:"profileID"`
	ConnectTimeoutMS int    `json:"connectTimeoutMs"`
	// MailSendLoginReuseSeconds lets a send reuse a full mail login check made
	// within this many seconds (0 disables; see emailautomation send admission).
	MailSendLoginReuseSeconds int `json:"mailSendLoginReuseSeconds"`
}

type DocumentOCRAdapterConfig struct {
	Enabled        bool     `json:"enabled"`
	Provider       string   `json:"provider"`
	BaseURL        string   `json:"baseUrl"`
	AllowedHosts   []string `json:"allowedHosts"`
	Model          string   `json:"model"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
	MaxUploadBytes int64    `json:"maxUploadBytes"`
	MaxOutputBytes int      `json:"maxOutputBytes"`
	MaxTokens      int      `json:"-"`
	ContextTokens  int      `json:"-"`
	MaxConcurrency int      `json:"maxConcurrency"`
	MaxPending     int      `json:"maxPending"`
}

type PPTXVisualQAAdapterConfig struct {
	Phase                     string   `json:"phase"`
	RepairQualifiedClasses    []string `json:"repairQualifiedClasses"`
	RepairQualifiedOperations []string `json:"repairQualifiedOperations"`
	BlockingQualifiedClasses  []string `json:"blockingQualifiedClasses"`
	MaxRepairAttempts         int      `json:"maxRepairAttempts"`
	BaseURL                   string   `json:"baseUrl"`
	AllowedHosts              []string `json:"allowedHosts"`
	TimeoutSeconds            int      `json:"timeoutSeconds"`
	MaxInputBytes             int64    `json:"maxInputBytes"`
	MaxPDFBytes               int64    `json:"maxPDFBytes"`
	MaxPages                  int      `json:"maxPages"`
	MaxChangedPages           int      `json:"maxChangedPages"`
	RasterScale               float64  `json:"rasterScale"`
	MaxPagePixels             int64    `json:"maxPagePixels"`
	MaxPNGBytes               int      `json:"maxPNGBytes"`
	DiagnosticToleranceMilli  int      `json:"diagnosticToleranceMilli"`
	ReadinessTTLSeconds       int      `json:"readinessTTLSeconds"`
	// GotenbergVersion, LibreOfficeVersion, and PDFiumVersion are the pinned
	// renderer stack the sealed candidate manifest attests to. Gotenberg and
	// pypdfium2 are verified against the running services; LibreOffice is
	// bundled inside the pinned Gotenberg image and is recorded as configured.
	GotenbergVersion   string `json:"gotenbergVersion"`
	LibreOfficeVersion string `json:"libreOfficeVersion"`
	PDFiumVersion      string `json:"pdfiumVersion"`
}

type WorkspaceConfig struct {
	DefaultRoot string   `json:"default_root"`
	Allowlist   []string `json:"allowlist"`
}

type StorageConfig struct {
	ExecutionEvidence ExecutionEvidenceConfig `json:"execution_evidence"`
	TraceDir          string                  `json:"trace_dir"`
	LogDir            string                  `json:"log_dir"`
	ArtifactBackend   string                  `json:"artifact_backend"`
	ArtifactDir       string                  `json:"artifact_dir"`
	ArtifactBucket    string                  `json:"artifact_bucket"`
	S3Endpoint        string                  `json:"s3_endpoint"`
	S3Region          string                  `json:"s3_region"`
	S3AccessKey       string                  `json:"s3_access_key,omitempty"`
	S3SecretKey       string                  `json:"s3_secret_key,omitempty"`
}

type StateConfig struct {
	Backend                   string `json:"backend"`
	Path                      string `json:"path"`
	DSN                       string `json:"dsn"`
	StartupTimeoutSeconds     int    `json:"startup_timeout_seconds"`
	ReadTimeoutSeconds        int    `json:"read_timeout_seconds"`
	WriteTimeoutSeconds       int    `json:"write_timeout_seconds"`
	TransactionTimeoutSeconds int    `json:"transaction_timeout_seconds"`
	EncryptAtRest             bool   `json:"encrypt_at_rest"`
	EncryptionKey             string `json:"encryption_key,omitempty"`
	EncryptionKeyFile         string `json:"encryption_key_file,omitempty"`
	CredentialKey             string `json:"credential_key,omitempty"`
	CredentialKeyFile         string `json:"credential_key_file,omitempty"`
}

type RuntimeConfig struct {
	DocumentStructureSharePercent int `json:"document_structure_share_percent"`
	ObservationSummaryMaxBytes    int `json:"observation_summary_max_bytes"`
	StageEvidenceMaxBytes         int `json:"workflow_stage_evidence_max_bytes"`

	// Stage budgets bound one workflow stage invocation (one model/tool
	// step-loop entry inside a workflow scope revision).
	StageMaxDurationSeconds   int `json:"workflow_stage_max_duration_seconds"`
	StageMaxNoProgressActions int `json:"workflow_stage_max_no_progress_actions"`
	StageMaxObservationReads  int `json:"workflow_stage_max_observation_reads"`

	// Run budgets bound one whole workflow run across all of its stages.
	RunMaxDurationSeconds            int `json:"workflow_run_max_duration_seconds"`
	RunMaxToolCalls                  int `json:"workflow_run_max_tool_calls"`
	RunObservationCompactionBytes    int `json:"workflow_run_observation_compaction_bytes"`
	RunMaxObservationBytes           int `json:"workflow_run_max_observation_bytes"`
	RunMaxRepeatedToolCalls          int `json:"workflow_run_max_repeated_tool_calls"`
	runObservationCompactionExplicit bool
}

// UnmarshalJSON accepts the workflow_stage_max_* / workflow_run_max_* keys
// plus the deprecated workflow_step_max_* and pre-workflow react_max_* names.
// A new-name key always wins; a deprecated key only fills a budget its new
// name did not set (workflow_step_* wins over react_*); unset budgets keep
// the values already present (the defaults pre-filled by Load).
// workflow_run_max_duration_seconds has no deprecated alias: the old step
// duration bounded a single stage and must not shrink the whole run.
func (rt *RuntimeConfig) UnmarshalJSON(raw []byte) error {
	var keys struct {
		DocumentStructureSharePercent *int `json:"document_structure_share_percent"`
		ObservationSummaryMaxBytes    *int `json:"observation_summary_max_bytes"`
		StageEvidenceMaxBytes         *int `json:"workflow_stage_evidence_max_bytes"`

		StageMaxDurationSeconds       *int `json:"workflow_stage_max_duration_seconds"`
		StageMaxNoProgressActions     *int `json:"workflow_stage_max_no_progress_actions"`
		StageMaxObservationReads      *int `json:"workflow_stage_max_observation_reads"`
		RunMaxDurationSeconds         *int `json:"workflow_run_max_duration_seconds"`
		RunMaxToolCalls               *int `json:"workflow_run_max_tool_calls"`
		RunObservationCompactionBytes *int `json:"workflow_run_observation_compaction_bytes"`
		RunMaxObservationBytes        *int `json:"workflow_run_max_observation_bytes"`
		RunMaxRepeatedToolCalls       *int `json:"workflow_run_max_repeated_tool_calls"`

		StepMaxDurationSeconds   *int `json:"workflow_step_max_duration_seconds"`
		StepMaxToolCalls         *int `json:"workflow_step_max_tool_calls"`
		StepMaxObservationBytes  *int `json:"workflow_step_max_observation_bytes"`
		StepMaxNoProgressActions *int `json:"workflow_step_max_no_progress_actions"`
		StepMaxRepeatedToolCalls *int `json:"workflow_step_max_repeated_tool_calls"`

		LegacyMaxDurationSeconds   *int `json:"react_max_duration_seconds"`
		LegacyMaxToolCalls         *int `json:"react_max_tool_calls"`
		LegacyMaxObservationBytes  *int `json:"react_max_observation_bytes"`
		LegacyMaxNoProgressActions *int `json:"react_max_no_progress_actions"`
		LegacyMaxRepeatedToolCalls *int `json:"react_max_repeated_tool_calls"`
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	if keys.DocumentStructureSharePercent != nil {
		rt.DocumentStructureSharePercent = *keys.DocumentStructureSharePercent
	}
	if keys.ObservationSummaryMaxBytes != nil {
		rt.ObservationSummaryMaxBytes = *keys.ObservationSummaryMaxBytes
	}
	if keys.StageEvidenceMaxBytes != nil {
		rt.StageEvidenceMaxBytes = *keys.StageEvidenceMaxBytes
	}
	applyBudget := func(target *int, candidates ...*int) {
		for _, candidate := range candidates {
			if candidate != nil {
				*target = *candidate
				return
			}
		}
	}
	applyBudget(&rt.StageMaxDurationSeconds, keys.StageMaxDurationSeconds, keys.StepMaxDurationSeconds, keys.LegacyMaxDurationSeconds)
	applyBudget(&rt.StageMaxNoProgressActions, keys.StageMaxNoProgressActions, keys.StepMaxNoProgressActions, keys.LegacyMaxNoProgressActions)
	applyBudget(&rt.StageMaxObservationReads, keys.StageMaxObservationReads)
	applyBudget(&rt.RunMaxDurationSeconds, keys.RunMaxDurationSeconds)
	applyBudget(&rt.RunMaxToolCalls, keys.RunMaxToolCalls, keys.StepMaxToolCalls, keys.LegacyMaxToolCalls)
	if keys.RunObservationCompactionBytes != nil {
		rt.RunObservationCompactionBytes = *keys.RunObservationCompactionBytes
		rt.runObservationCompactionExplicit = true
	}
	applyBudget(&rt.RunMaxObservationBytes, keys.RunMaxObservationBytes, keys.StepMaxObservationBytes, keys.LegacyMaxObservationBytes)
	applyBudget(&rt.RunMaxRepeatedToolCalls, keys.RunMaxRepeatedToolCalls, keys.StepMaxRepeatedToolCalls, keys.LegacyMaxRepeatedToolCalls)
	return nil
}

type LoggingConfig struct {
	Level          string   `json:"level"`
	RedactPatterns []string `json:"redact_patterns"`
}

type toolPolicyFile struct {
	Deny             []string              `json:"deny"`
	ApprovalRequired []string              `json:"approval_required"`
	OperatorControls *OperatorToolControls `json:"operator_controls,omitempty"`
}
