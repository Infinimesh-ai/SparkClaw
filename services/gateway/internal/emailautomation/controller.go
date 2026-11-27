package emailautomation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type LoginBrowser interface {
	OpenLogin(context.Context, Provider) error
}

type Repository interface {
	store.ConnectorRepository
}

type ProviderStatus struct {
	Provider      string     `json:"provider"`
	DisplayName   string     `json:"display_name"`
	Enabled       bool       `json:"enabled"`
	Default       bool       `json:"default"`
	Account       string     `json:"account"`
	AccountHint   string     `json:"account_hint,omitempty"`
	State         string     `json:"state"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	ErrorCode     string     `json:"error_code,omitempty"`
	Version       int64      `json:"version"`
	UpdatedAt     time.Time  `json:"updated_at,omitempty"`
}

type UpdateProviderInput struct {
	Enabled         *bool
	Default         *bool
	ExpectedVersion int64
}

type AdmissionResult = app.EmailAdmissionBinding

type Controller struct {
	store                Repository
	registry             Registry
	browser              LoginBrowser
	runner               ScriptRunner
	now                  func() time.Time
	providerLocksMu      sync.Mutex
	providerLocks        map[string]chan struct{}
	intakeProbesMu       sync.Mutex
	captureWorkspaceRoot string
	intakeProbes         map[intakeProbeKey]intakeProbeEntry
	sendAdmissionsMu     sync.Mutex
	sendAdmissionWindow  time.Duration
	sendAdmissions       map[intakeProbeKey]sendAdmissionEntry
}

func (c *Controller) WithCaptureWorkspaceRoot(root string) *Controller {
	c.captureWorkspaceRoot = strings.TrimSpace(root)
	return c
}

func NewController(st Repository, registry Registry, browser LoginBrowser, runner ScriptRunner) *Controller {
	return &Controller{
		store: st, registry: registry, browser: browser, runner: runner,
		now: func() time.Time { return time.Now().UTC() },
	}
}

func (c *Controller) List(ctx context.Context, ownerID string) ([]ProviderStatus, error) {
	settings, err := c.store.ListEmailProviderSettings(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	byProvider := make(map[string]app.EmailProviderSetting, len(settings))
	for _, setting := range settings {
		byProvider[setting.Provider] = setting
	}
	statuses := make([]ProviderStatus, 0, len(c.registry.List()))
	for _, provider := range c.registry.List() {
		setting, ok := byProvider[provider.ID]
		if !ok {
			setting = emptySetting(ownerID, provider.ID)
		}
		statuses = append(statuses, providerStatus(provider, setting))
	}
	return statuses, nil
}

func (c *Controller) Update(ctx context.Context, ownerID, actorID, providerID string, input UpdateProviderInput) (ProviderStatus, error) {
	provider, ok := c.registry.Get(providerID)
	if !ok {
		return ProviderStatus{}, codedError(app.ToolErrorEmailInvalidInput, "Email provider is not registered")
	}
	setting, exists, err := c.store.GetEmailProviderSetting(ctx, ownerID, provider.ID)
	if err != nil {
		return ProviderStatus{}, err
	}
	if !exists {
		setting = emptySetting(ownerID, provider.ID)
	}
	if input.ExpectedVersion < 0 || input.ExpectedVersion != setting.Version {
		return ProviderStatus{}, store.ErrEmailProviderSettingConflict
	}
	if input.Enabled != nil {
		setting.Enabled = *input.Enabled
	}
	if input.Default != nil {
		setting.Default = *input.Default
	}
	if !setting.Enabled {
		setting.Default = false
	}
	setting.UpdatedBy = strings.TrimSpace(actorID)
	updated, err := c.store.UpdateEmailProviderSetting(ctx, setting, input.ExpectedVersion)
	if err != nil {
		return ProviderStatus{}, err
	}
	return providerStatus(provider, updated), nil
}

func (c *Controller) OpenLoginBrowser(ctx context.Context, ownerID, actorID, providerID string) (ProviderStatus, error) {
	provider, ok := c.registry.Get(providerID)
	if !ok {
		return ProviderStatus{}, codedError(app.ToolErrorEmailInvalidInput, "Email provider is not registered")
	}
	release, lockErr := c.lockProvider(ctx, provider.ID)
	if lockErr != nil {
		return ProviderStatus{}, lockErr
	}
	defer release()
	if c.browser == nil {
		return ProviderStatus{}, codedError(app.ToolErrorEmailProviderUnavailable, "SparkClaw browser is unavailable")
	}
	// Enabling a provider is the owner's explicit decision (the enable toggle);
	// opening its login page must not flip that switch for a provider the owner
	// never enabled or deliberately disabled.
	setting, exists, err := c.store.GetEmailProviderSetting(ctx, ownerID, provider.ID)
	if err != nil {
		return ProviderStatus{}, err
	}
	if !exists || !setting.Enabled {
		return ProviderStatus{}, codedError(app.ToolErrorEmailNotConfigured, "Enable the email provider before opening its login")
	}
	// The owner is re-authenticating; no earlier login proof may admit a send.
	c.forgetSendAdmission(intakeProbeKey{ownerID: ownerID, providerID: provider.ID})
	if err := c.browser.OpenLogin(ctx, provider); err != nil {
		return ProviderStatus{}, err
	}
	setting.State = app.EmailStateLoginRequired
	setting.AccountHint = ""
	setting.LastCheckedAt = nil
	setting.ErrorCode = ""
	setting.UpdatedBy = strings.TrimSpace(actorID)
	updated, err := c.store.UpdateEmailProviderSetting(ctx, setting, setting.Version)
	if err != nil {
		return ProviderStatus{}, err
	}
	return providerStatus(provider, updated), nil
}

func (c *Controller) Check(ctx context.Context, ownerID, actorID, providerID string) (ProviderStatus, error) {
	provider, ok := c.registry.Get(providerID)
	if !ok {
		return ProviderStatus{}, codedError(app.ToolErrorEmailInvalidInput, "Email provider is not registered")
	}
	release, lockErr := c.lockProvider(ctx, provider.ID)
	if lockErr != nil {
		return ProviderStatus{}, lockErr
	}
	defer release()
	setting, exists, err := c.store.GetEmailProviderSetting(ctx, ownerID, provider.ID)
	if err != nil {
		return ProviderStatus{}, err
	}
	if !exists || !setting.Enabled {
		return providerStatus(provider, settingOrEmpty(setting, exists, ownerID, provider.ID)), codedError(app.ToolErrorEmailNotConfigured, "Email provider is not enabled")
	}
	key := intakeProbeKey{ownerID: ownerID, providerID: provider.ID}
	result, probeErr := c.probe(ctx, provider, app.NewID("email_probe"))
	updated, persistErr := c.persistProbe(ctx, setting, actorID, result, probeErr)
	if persistErr != nil || probeErr != nil {
		c.forgetSendAdmission(key)
	} else {
		c.rememberSendAdmission(ctx, key, updated, result)
	}
	if persistErr != nil {
		return ProviderStatus{}, persistErr
	}
	return providerStatus(provider, updated), probeErr
}

func (c *Controller) Admit(ctx context.Context, ownerID, request string) (AdmissionResult, error) {
	provider, setting, err := c.resolveProvider(ctx, ownerID, request)
	if err != nil {
		return AdmissionResult{}, err
	}
	release, lockErr := c.lockProvider(ctx, provider.ID)
	if lockErr != nil {
		return AdmissionResult{}, lockErr
	}
	defer release()
	key := intakeProbeKey{ownerID: ownerID, providerID: provider.ID}
	if admitted, ok := c.inPageSendAdmission(ctx, key, provider); ok {
		return admitted, nil
	}
	if reused, ok := c.reuseSendAdmission(ctx, key, provider); ok {
		return reused, nil
	}
	result, probeErr := c.probe(ctx, provider, app.NewID("email_admit"))
	updated, persistErr := c.persistProbe(ctx, setting, "email_admission", result, probeErr)
	if persistErr != nil || probeErr != nil {
		c.forgetSendAdmission(key)
	}
	if persistErr != nil {
		return AdmissionResult{}, persistErr
	}
	if probeErr != nil {
		return AdmissionResult{}, probeErr
	}
	c.rememberSendAdmission(ctx, key, updated, result)
	return AdmissionResult{
		Provider: provider.ID, Account: app.EmailAccountDefault, AccountHint: updated.AccountHint,
		SettingVersion: updated.Version, BrowserCredentialGeneration: result.Generation,
		ProbeRevision: provider.Probe.Revision, SendScriptRevision: provider.Send.Revision, ReadScriptRevision: provider.Read.Revision, ValidatedAt: result.CheckedAt,
	}, nil
}

func (c *Controller) SendForOwner(ctx context.Context, ownerID string, request SendRequest) (SendResult, error) {
	provider, ok := c.registry.Get(request.Provider)
	if !ok {
		return SendResult{}, codedError(app.ToolErrorEmailInvalidInput, "Email provider is not registered")
	}
	release, lockErr := c.lockProviderLane(ctx, provider.ID, providerLaneMutation)
	if lockErr != nil {
		return SendResult{}, lockErr
	}
	defer release()
	setting, exists, err := c.store.GetEmailProviderSetting(ctx, ownerID, provider.ID)
	if err != nil {
		return SendResult{}, err
	}
	if !exists || !setting.Enabled || setting.State != app.EmailStateReady || setting.Version != request.SettingVersion || setting.Account != request.Account {
		return SendResult{}, codedError(app.ToolErrorEmailAdmissionStale, "Email provider configuration changed after approval was prepared")
	}
	if c.runner == nil {
		return SendResult{}, codedError(app.ToolErrorEmailProviderUnavailable, "Email provider scripts are unavailable")
	}
	legacyAddress := ""
	if ledger, ok := c.runner.(sendLedgerRunner); ok && ledger.UsesSendLedger() && request.Mode == "" {
		// The managed handler binds every send to the verified mailbox address.
		if mailbox, err := c.sentReadMailbox(ctx, ownerID, provider.ID); err == nil {
			legacyAddress = mailbox.Address
		}
	}
	result, err := c.runner.Send(withMailSend(ctx, ownerID, legacyAddress), provider, request)
	if err != nil || result.Status != "sent" {
		// Whatever stopped this send (lost login, page change, unknown
		// outcome), the next admission checks the login page again.
		c.forgetSendAdmission(intakeProbeKey{ownerID: ownerID, providerID: provider.ID})
	}
	if category, ok := result.NotSent.RejectionCategory(provider.ID); err == nil && result.Status == "not_sent" && ok && category == app.EmailRejectionLogin {
		// The provider refused the session: the existing setting entry asks
		// the user to sign in again. The send result stands either way; if
		// this update fails, the next admission probes and records it.
		_ = c.markLoginRequired(ctx, setting)
	}
	return result, err
}

func (c *Controller) markLoginRequired(ctx context.Context, setting app.EmailProviderSetting) error {
	now := c.now()
	setting.UpdatedBy = "email_send"
	setting.LastCheckedAt = &now
	setting.State = app.EmailStateLoginRequired
	setting.ErrorCode = string(app.ToolErrorEmailLoginRequired)
	setting.AccountHint = ""
	if _, err := c.store.UpdateEmailProviderSetting(context.WithoutCancel(ctx), setting, setting.Version); err != nil {
		return err
	}
	return nil
}

func (c *Controller) probe(ctx context.Context, provider Provider, invocationID string) (ProbeResult, error) {
	if c.runner == nil {
		return ProbeResult{}, codedError(app.ToolErrorEmailProviderUnavailable, "Email provider scripts are unavailable")
	}
	result, err := c.runner.Probe(ctx, provider, invocationID, 0)
	if err != nil {
		return ProbeResult{}, err
	}
	if result.Provider != provider.ID || result.Generation == 0 || result.Revision != provider.Probe.Revision ||
		result.CheckedAt.IsZero() || !validAccountHint(result.AccountHint) {
		return ProbeResult{}, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email login probe returned an invalid result")
	}
	return result, nil
}

func (c *Controller) resolveProvider(ctx context.Context, ownerID, request string) (Provider, app.EmailProviderSetting, error) {
	matches := c.registry.MatchRequest(request)
	if len(matches) > 1 {
		return Provider{}, app.EmailProviderSetting{}, codedError(app.ToolErrorEmailAccountAmbiguous, "More than one email provider was named")
	}
	if len(matches) == 1 {
		setting, ok, err := c.store.GetEmailProviderSetting(ctx, ownerID, matches[0].ID)
		if err != nil {
			return Provider{}, app.EmailProviderSetting{}, err
		}
		if !ok || !setting.Enabled {
			return Provider{}, app.EmailProviderSetting{}, codedError(app.ToolErrorEmailNotConfigured, "Requested email provider is not enabled")
		}
		return matches[0], setting, nil
	}
	settings, err := c.store.ListEmailProviderSettings(ctx, ownerID)
	if err != nil {
		return Provider{}, app.EmailProviderSetting{}, err
	}
	var selected *app.EmailProviderSetting
	for index := range settings {
		if !settings[index].Enabled || !settings[index].Default {
			continue
		}
		if selected != nil {
			return Provider{}, app.EmailProviderSetting{}, codedError(app.ToolErrorEmailAccountAmbiguous, "Default email provider is ambiguous")
		}
		copy := settings[index]
		selected = &copy
	}
	if selected == nil {
		return Provider{}, app.EmailProviderSetting{}, codedError(app.ToolErrorEmailNotConfigured, "No default email provider is configured")
	}
	provider, ok := c.registry.Get(selected.Provider)
	if !ok {
		return Provider{}, app.EmailProviderSetting{}, codedError(app.ToolErrorEmailNotConfigured, "Default email provider is not registered")
	}
	return provider, *selected, nil
}

func (c *Controller) persistProbe(ctx context.Context, setting app.EmailProviderSetting, actorID string, result ProbeResult, probeErr error) (app.EmailProviderSetting, error) {
	// Contention says nothing about the mailbox/login health.
	if ErrorCode(probeErr) == app.ToolErrorEmailBrowserBusy {
		return setting, nil
	}
	now := c.now()
	setting.UpdatedBy = strings.TrimSpace(actorID)
	setting.LastCheckedAt = &now
	setting.ErrorCode = ""
	if probeErr == nil {
		setting.State = app.EmailStateReady
		setting.AccountHint = result.AccountHint
	} else {
		code := ErrorCode(probeErr)
		setting.ErrorCode = string(code)
		switch code {
		case app.ToolErrorEmailLoginRequired, app.ToolErrorEmailNotConfigured:
			setting.State = app.EmailStateLoginRequired
			setting.AccountHint = ""
		case app.ToolErrorEmailProviderUnavailable, app.ToolErrorEmailScriptTimeout, app.ToolErrorEmailBrowserCleanupPending:
			setting.State = app.EmailStateTemporarilyUnavailable
		default:
			setting.State = app.EmailStateNeedsAttention
		}
	}
	updated, err := c.store.UpdateEmailProviderSetting(ctx, setting, setting.Version)
	if errors.Is(err, store.ErrEmailProviderSettingConflict) {
		return app.EmailProviderSetting{}, codedError(app.ToolErrorEmailAdmissionStale, "Email provider setting changed during login validation")
	}
	return updated, err
}

func emptySetting(ownerID, provider string) app.EmailProviderSetting {
	return app.EmailProviderSetting{
		OwnerID: strings.TrimSpace(ownerID), Provider: provider, Account: app.EmailAccountDefault,
		State: app.EmailStateNotConfigured,
	}
}

func settingOrEmpty(setting app.EmailProviderSetting, exists bool, ownerID, provider string) app.EmailProviderSetting {
	if exists {
		return setting
	}
	return emptySetting(ownerID, provider)
}

func providerStatus(provider Provider, setting app.EmailProviderSetting) ProviderStatus {
	return ProviderStatus{
		Provider: provider.ID, DisplayName: provider.DisplayName, Enabled: setting.Enabled, Default: setting.Default,
		Account: firstNonEmpty(setting.Account, app.EmailAccountDefault), AccountHint: setting.AccountHint,
		State: firstNonEmpty(setting.State, app.EmailStateNotConfigured), LastCheckedAt: setting.LastCheckedAt,
		ErrorCode: setting.ErrorCode, Version: setting.Version, UpdatedAt: setting.UpdatedAt,
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// ReconcileSendForOwner only invokes the managed script's read-only receipt path.
func (c *Controller) ReconcileSendForOwner(ctx context.Context, owner string, request SendRequest) (SendResult, error) {
	request.Mode = "reconcile"
	return c.SendForOwner(ctx, owner, request)
}

// sendLedgerRunner is implemented by runners that record sends in the
// Gateway send ledger instead of the App-CLI lifecycle.
type sendLedgerRunner interface {
	UsesSendLedger() bool
	MCP() *MCPRunner
}

type legacyLifecycleRunner interface {
	LegacyApplicationLifecycle(context.Context, browsercontrol.LifecycleRequest) (browsercontrol.LifecycleResult, error)
}

// ResolveSendForOwner records the owner's conclusion for an unknown send.
// Gateway-ledger operations resolve locally; an operation App-CLI issued
// before the cut-over resolves through App-CLI. Neither dispatches.
func (c *Controller) ResolveSendForOwner(ctx context.Context, owner, provider, invocationID, resolution string) (string, error) {
	if runner, ok := c.runner.(sendLedgerRunner); ok && runner.MCP() != nil && runner.MCP().Ledger() != nil {
		ledger := runner.MCP().Ledger()
		_, found, err := ledger.Get(ctx, owner, invocationID)
		if err != nil {
			return "", err
		}
		if !found && runner.UsesSendLedger() {
			// App-CLI is retired once sends use the ledger: an identity it
			// issued is adopted as unknown so the owner's conclusion is kept
			// by the only remaining owner of send state.
			if _, _, err := ledger.Adopt(ctx, owner, invocationID, provider); err != nil {
				return "", err
			}
			found = true
		}
		if found {
			if _, err := ledger.Resolve(ctx, owner, invocationID, resolution); err != nil {
				return "", err
			}
			return "resolved", nil
		}
	}
	if legacy, ok := c.runner.(legacyLifecycleRunner); ok {
		if _, registered := c.registry.Get(provider); !registered {
			return "", codedError(app.ToolErrorEmailInvalidInput, "Email provider is not registered")
		}
		result, err := legacy.LegacyApplicationLifecycle(ctx, browsercontrol.LifecycleRequest{Action: "resolve", Provider: provider, Operation: "send", TaskID: invocationID, Resolution: resolution})
		if err != nil {
			return "", err
		}
		return result.Task.Status, nil
	}
	return c.ResolveSend(ctx, provider, invocationID, resolution)
}
