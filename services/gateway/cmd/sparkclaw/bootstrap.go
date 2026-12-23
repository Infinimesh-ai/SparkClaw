package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"path/filepath"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/aichatexport"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/credential"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailmanagement"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/gateway"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/happyapproval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationconfig"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationrun"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mailzone"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcdintegration"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpintegration"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/reminder"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/speech"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

type gatewayServices struct {
	server            *gateway.Server
	emailManagement   *emailmanagement.Service
	mailMirror        *mailzone.Mirror
	jingSiMail        *emailmanagement.JingSiMail
	connectors        *connectorAssembly
	reminderScheduler *reminder.Scheduler
	mcpManager        *mcpintegration.Manager
	mcdSelection      *mcdintegration.Manager
	happyApprovals    *happyapproval.Service
	integrations      *integrationconfig.Controller
	browserControl    *browsercontrol.Service
	browserClient     *browsercontrol.HTTPControllerClient
	mailRunner        *emailautomation.MCPRunner
}

func newGatewayServices(
	cfg config.Config,
	st backend,
	tools *toolhub.ToolHub,
	runtime agent.Runtime,
	traces *trace.Writer,
	transcriber speech.Transcriber,
	storeRuntime *store.Runtime,
	models modelrouter.Router,
) (*gatewayServices, error) {
	if err := gateway.PrepareRuntimeDirectories(cfg); err != nil {
		return nil, fmt.Errorf("prepare runtime directories: %w", err)
	}
	integrationRuns := integrationrun.New()
	tools.WithIntegrationRuns(integrationRuns)
	runtime = runtime.WithIntegrationRuns(integrationRuns)
	// 目标: goal documents, their daily Info searches and main-chat goal
	// creation (goals design 5). The goals service is bound once the Server exists.
	goalBackend := goals.NewAgentBackend(st.GoalRepository, tools.SearchInfo)
	runtime = runtime.WithGoals(goalBackend)
	vault := credential.New(st, credential.Options{
		Key:        cfg.State.CredentialKey,
		KeyFile:    cfg.State.CredentialKeyFile,
		AutoCreate: true,
	})
	// Runtime connector control can enable a credential-backed channel after
	// startup, so the shared vault is checked even when all channels start off.
	if err := vault.Ready(); err != nil {
		return nil, fmt.Errorf("credential vault readiness failed (%s): %w", credential.ErrorCode(err), err)
	}
	if err := vault.ValidateExisting(context.Background()); err != nil {
		return nil, fmt.Errorf("credential vault consistency check failed (%s): %w", credential.ErrorCode(err), err)
	}
	extensionConfig := cfg.Adapters.BrowserAutomation.PlaywrightExtension
	browserClient, err := browsercontrol.NewHTTPControllerClient(
		extensionConfig.ControllerSocket,
		time.Duration(extensionConfig.ConnectTimeoutMS)*time.Millisecond,
	)
	if err != nil {
		return nil, fmt.Errorf("assemble browser extension controller: %w", err)
	}
	browserControl := browsercontrol.New(vault, browserClient, extensionConfig.ProfileID)
	emailRegistry := emailautomation.DefaultRegistry()
	emailRunner, observerTransport, mailRunner, err := newEmailRunner(cfg, st, browserControl)
	if err != nil {
		return nil, err
	}
	emailController := emailautomation.NewController(
		st,
		emailRegistry,
		emailRunner,
		emailRunner,
	)
	emailController.WithCaptureWorkspaceRoot(cfg.Workspaces.DefaultRoot)
	emailController.WithSendAdmissionReuse(time.Duration(extensionConfig.MailSendLoginReuseSeconds) * time.Second)
	warnDivergentEmailWorkspace(cfg.Workspaces.DefaultRoot)
	var mailRepository emailmanagement.Repository = st
	var mailMirror *mailzone.Mirror
	if file, zoneRoot := cfg.JingSiRuntime.MailZoneFile, cfg.JingSiRuntime.DataZoneRoot; file != "" || zoneRoot != "" {
		if mailMirror, err = mailzone.NewMirror(st, file, cfg.Workspaces.DefaultRoot); err != nil {
			return nil, fmt.Errorf("assemble mail zone copy: %w", err)
		}
		if zoneRoot != "" {
			if err := mailMirror.AcceptAssignments(zoneRoot); err != nil {
				return nil, fmt.Errorf("assemble mail registration: %w", err)
			}
		}
		mailRepository = mailMirror
	}
	emailManagement, err := emailmanagement.New(mailRepository, emailController, emailRegistry, emailmanagement.NewModelAnalyzer(models).WithInputBytes(cfg.EmailAnalysisInputBytes()), tools, emailmanagement.Options{AnalysisInputBytes: cfg.EmailAnalysisInputBytes(), WorkspaceRoot: cfg.Workspaces.DefaultRoot, QualifiedProviderModes: qualifiedEmailTimelineModes(), ObserverTransport: observerTransport, PushDirectFetch: emailPushDirectFetch(cfg.EmailIntake), AnalysisOff: !cfg.EmailIntake.Analysis})
	if err != nil {
		return nil, fmt.Errorf("assemble email management: %w", err)
	}
	tools.WithEmailSender(emailController)
	tools.WithEmailReader(emailController)
	tools.WithEmailLister(emailManagement)
	// Goal watch items can also be fed from the owner's synchronized mail
	// and, through the JD/Taobao product search scripts in the backend
	// browser, from product prices (agent/goals sources).
	goalBackend.WithMail(emailManagement)
	if shops := newProductSearch(cfg); shops != nil {
		goalBackend.WithShopping(shops)
	}
	tools.WithAIChatExporter(&aichatexport.Exporter{Controller: browserControl})
	runtime = runtime.WithEmailAdmission(emailController)
	endpoints := messagecontrol.NewEndpointRegistry(st)
	runtime = runtime.WithMessageControlRouter(endpointMessageControlRouter{endpoints: endpoints})
	transcriber = speech.WithModelCallRecording(transcriber, st, cfg.Speech)
	approvals := approval.NewService(st, runtime)
	connectors, err := newConnectorAssembly(cfg, st, runtime, approvals, transcriber, endpoints, vault)
	if err != nil {
		return nil, err
	}
	providers, err := connectors.registry.ProviderRegistry()
	if err != nil {
		return nil, err
	}
	// Schedule admission through reminder tools must honor the owner's
	// connector opt-out; without this gate third-party routes fail closed.
	tools.WithConnectorGate(connectors.registry.Enabled)
	tools.WithBrowserAutomationAdapter(browserhost.NewAcquisitionAdapter(browserautomation.NewPlaywrightExtensionAdapter(cfg, browserControl)))

	var reminderScheduler *reminder.Scheduler
	var scheduledPublisher *scheduledRequestPublisher
	if cfg.Tools.Reminders.Enabled {
		schedules := messagecontrol.NewScheduleRegistry(st).WithEndpoints(connectors.endpoints)
		routes := messagecontrol.NewReturnRouteResolver(connectors.endpoints)
		scheduledPublisher = newScheduledRequestPublisher(runtime, routes, connectors.delivery)
		reminderScheduler = reminder.NewMessageScheduler(st, schedules, scheduledPublisher, cfg.Tools.Reminders.MaxDeliveryAttempts)
	}
	mcpManager := mcpintegration.New(withoutLocalMindMCPServer(cfg.MCPServers), tools, nil)
	localMindManager, err := newLocalMindManager(cfg, mcpManager, nil)
	if err != nil {
		return nil, err
	}
	if localMindManager != nil {
		localMindManager.WithIntegrationRuns(integrationRuns)
	}
	var mcdSelection *mcdintegration.Manager
	if cfg.MCDSelection.Enabled {
		if !filepath.IsAbs(cfg.MCDSelection.HelperPython) {
			return nil, fmt.Errorf("mcd_selection requires an absolute installed helper path")
		}
		if mcdintegration.VerifyRuntime(cfg.MCDSelection.HelperPython, cfg.MCDSelection.RuntimeManifestSHA256) != nil {
			return nil, fmt.Errorf("mcd_selection requires a verified matching runtime bundle and pinned manifest")
		}
		mcdSelection, err = mcdintegration.NewManager(vault, mcdintegration.Helper{Python: cfg.MCDSelection.HelperPython, ManifestSHA256: cfg.MCDSelection.RuntimeManifestSHA256}, cfg.Gateway.DeploymentID)
		if err != nil {
			return nil, err
		}
	}
	integrations := integrationconfig.New(cfg, connectors.credentials, st, tools, localMindManager)
	var happyApprovals *happyapproval.Service
	if _, configured := cfg.MCPServers[happyapproval.ServerName]; configured {
		happyApprovals = happyapproval.New(st, mcpManager, 0)
	}
	jingsiRuntime, err := gateway.NewJingSiRuntimeProvider(cfg, runtime, st, approvals)
	if err != nil {
		return nil, err
	}

	var jingSiMail *emailmanagement.JingSiMail
	if jingsiRuntime != nil && cfg.JingSiRuntime.DataZoneRoot != "" {
		jingSiMail = emailmanagement.NewJingSiMail(emailManagement, mailMirror, app.DefaultOwnerID)
		jingsiRuntime.BindMail(jingSiMail)
	}

	server := gateway.NewWithTrace(
		cfg,
		st,
		tools,
		runtime,
		traces,
		gateway.WithApprovals(approvals),
		gateway.WithSpeechTranscriber(transcriber),
		gateway.WithConnectorController(connectors.registry),
		gateway.WithMCPController(mcpManager),
		gateway.WithIntegrationController(integrations),
		gateway.WithEmailController(emailController),
		gateway.WithEmailManagement(emailManagement),
		gateway.WithBrowserControlController(browserControl),
		gateway.WithAIPlatformLogin(aichatexport.NewLoginManager(browserControl)),
		gateway.WithExternalApprovalResolver(happyApprovals),
		gateway.WithManagedBrowserWindows(tools.ManagedBrowserWindows()),
		gateway.WithMessageDelivery(connectors.endpoints, providers, connectors.delivery),
		gateway.WithStoreRuntime(storeRuntime),
		gateway.WithCredentialVault(vault),
		gateway.WithMCDSelection(mcdSelection),
		gateway.WithJingSiRuntime(jingsiRuntime),
	)
	goalBackend.Bind(server.GoalService())
	if scheduledPublisher != nil {
		scheduledPublisher.goals = server
	}
	return &gatewayServices{
		server:            server,
		connectors:        connectors,
		emailManagement:   emailManagement,
		mailMirror:        mailMirror,
		jingSiMail:        jingSiMail,
		reminderScheduler: reminderScheduler,
		mcpManager:        mcpManager,
		mcdSelection:      mcdSelection,
		happyApprovals:    happyApprovals,
		integrations:      integrations,
		browserControl:    browserControl,
		browserClient:     browserClient,
		mailRunner:        mailRunner,
	}, nil
}

func (s *gatewayServices) Start(ctx context.Context) error {
	s.server.BindLifecycleContext(ctx)
	s.server.StartRetentionSweeps(ctx)
	s.server.StartBrowserControlReturnWatch(ctx)
	if s.mcdSelection != nil {
		go s.mcdSelection.Run(ctx)
	}
	s.connectors.credentials.BindLifecycle(ctx)
	s.integrations.Initialize(ctx)
	s.browserControl.Initialize(ctx)
	if err := s.connectors.registry.Start(ctx); err != nil {
		return err
	}
	if s.emailManagement != nil {
		s.emailManagement.Start(ctx)
	}
	if s.mailMirror != nil {
		go s.mailMirror.Run(ctx)
	}
	if s.jingSiMail != nil {
		go s.jingSiMail.Run(ctx)
	}
	if s.reminderScheduler != nil {
		go s.reminderScheduler.Run(ctx)
	}
	if s.mcpManager != nil {
		s.mcpManager.Run(ctx)
	}
	if s.happyApprovals != nil {
		s.happyApprovals.Run(ctx)
	}
	return nil
}

func (s *gatewayServices) Close() {
	if s.emailManagement != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := s.emailManagement.Close(ctx); err != nil {
			slog.Warn("email management shutdown timed out")
		}
		cancel()
	}
	if s.mailRunner != nil {
		_ = s.mailRunner.Close()
	}
	if s.browserControl != nil {
		if err := s.browserControl.Close(); err != nil {
			slog.Warn("browser control shutdown failed", "error", err)
		}
	}
	if s.browserClient != nil {
		s.browserClient.Close()
	}
}
