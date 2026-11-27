package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
)

type emailScriptRunner interface {
	emailautomation.ScriptRunner
	emailautomation.LoginBrowser
}

// newEmailRunner keeps the App-CLI runner unless configuration selects the
// Automation Script MCP runner for an operation. Switching back is a
// configuration change until App-CLI is removed.
func newEmailRunner(cfg config.Config, st backend, browserControl *browsercontrol.Service) (emailScriptRunner, browsercontrol.MailObserverTransport, *emailautomation.MCPRunner, error) {
	appCLI := emailautomation.NewPlaywrightRunner(browserControl)
	scripts := cfg.Adapters.BrowserAutomation.MailScripts
	if !scripts.UsesMCP() {
		return appCLI, browserControl, nil, nil
	}
	contract, err := emailautomation.LoadMailScriptContract()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load mail userscript contract: %w", err)
	}
	host, err := emailautomation.NewMailScriptHost(emailautomation.MailScriptHostConfig{Endpoint: scripts.Endpoint, TokenFile: scripts.TokenFile,
		PollInterval: time.Duration(scripts.PollIntervalMS) * time.Millisecond, SocketPath: scripts.SocketPath, DownloadDirectory: scripts.DownloadDirectory}, contract)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("assemble mail script host: %w", err)
	}
	var attachments *emailautomation.AttachmentServer
	if scripts.AttachmentSocket != "" {
		attachments = emailautomation.NewSocketAttachmentServer(scripts.AttachmentSocket, scripts.AttachmentURL)
	}
	mcp := emailautomation.NewMCPRunner(emailautomation.MCPRunnerOptions{Host: host, Browser: browserControl,
		WorkspaceRoot: cfg.Workspaces.DefaultRoot, Ledger: st.EmailSendLedgerRepository, Attachments: attachments})
	selecting, err := emailautomation.NewSelectingRunner(appCLI, mcp, scripts.MailScriptRunner)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := recoverSendLedger(context.Background(), st, mcp); err != nil {
		return nil, nil, nil, fmt.Errorf("recover email send ledger: %w", err)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := mcp.SweepSaveRoot(ctx, time.Hour); err != nil {
			slog.Warn("mail save directory sweep skipped", "error", err)
		}
	}()
	var observer browsercontrol.MailObserverTransport = browserControl
	if scripts.MailScriptRunner("observe") == emailautomation.RunnerMCP {
		observer = emailautomation.NewMCPObserverTransport(mcp)
	}
	slog.Info("email runners selected", "send", scripts.MailScriptRunner("send"), "read", scripts.MailScriptRunner("read"),
		"collect_page", scripts.MailScriptRunner("collect_page"), "observe", scripts.MailScriptRunner("observe"))
	return selecting, observer, mcp, nil
}

// recoverSendLedger applies the restart rule before any send can start:
// reserved becomes not_sent and dispatched becomes unknown.
func recoverSendLedger(ctx context.Context, st backend, mcp *emailautomation.MCPRunner) error {
	owners, err := st.ListOwnerProfiles(ctx)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		changed, err := mcp.Ledger().Recover(ctx, owner.ID)
		if err != nil {
			return err
		}
		if changed > 0 {
			slog.Warn("email send ledger recovered interrupted sends", "count", changed)
		}
	}
	return nil
}
