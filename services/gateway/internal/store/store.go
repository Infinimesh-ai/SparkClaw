package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
)

var ErrReminderConflict = errors.New("pending reminder changed or is no longer available")
var ErrBrowserHandoffConflict = errors.New("browser handoff changed or is no longer available")
var ErrConnectorSettingConflict = errors.New("connector setting changed")
var ErrEmailProviderSettingConflict = errors.New("email provider setting changed")

func connectorSettingAuditType(exists, currentEnabled, currentISCPEnabled, currentLANAccessEnabled bool, setting app.ConnectorSetting) string {
	if !exists || currentEnabled != setting.Enabled {
		if setting.Enabled {
			return "connector.enabled"
		}
		return "connector.disabled"
	}
	if currentISCPEnabled != setting.ISCPEnabled || currentLANAccessEnabled != setting.LANAccessEnabled {
		return "connector.transport_updated"
	}
	return "connector.updated"
}

var ErrPassiveNotificationConflict = errors.New("notification idempotency key was reused with a different payload")
var ErrPassiveNotificationNotFound = errors.New("notification not found")
var ErrMessageReceiveConflict = errors.New("message receive identity conflicts with the persisted record")
var ErrMessageDeliveryConflict = errors.New("delivery idempotency key was reused with a different request")
var ErrChannelInboxUpdateConflict = errors.New("channel inbox identity conflicts with the persisted update")
var ErrApprovalConflict = errors.New("approval changed or was already resolved")
var ErrApprovalNotFound = errors.New("approval not found")
var ErrMCPAccessTicketInvalid = errors.New("MCP access ticket is invalid or unavailable")
var ErrISCPOnboardingConflict = errors.New("ISCP onboarding already exists")
var ErrMCPBindingUnavailable = errors.New("MCP binding is unavailable")
var ErrMCPOperationConflict = errors.New("MCP operation idempotency key was reused with a different request")
var ErrMCPOperationVersionConflict = errors.New("MCP operation changed")
var ErrMessageEventCursorInvalid = errors.New("message event cursor is not valid for this session")

const MessageEventPageLimit = 100

type MessageEventPage struct {
	Events     []app.Event
	NextCursor string
	HasMore    bool
}

// GoalRepository persists 目标 documents (JingSi docs/goals-design.md 5.6).
// Goals belong to an owner; every read and write names that owner.
type GoalRepository interface {
	// ListGoals returns the owner's live goals, each with its latest record
	// and its conversation links.
	ListGoals(ctx context.Context, ownerID string) ([]goal.Doc, error)
	// GetGoal returns one live goal with its notes, objects, links, live
	// watch items, open and recently closed questions, its latest digest
	// and the newest recordLimit records.
	GetGoal(ctx context.Context, ownerID, goalID string, recordLimit int) (goal.Doc, bool, error)
	// ListGoalRecords returns up to limit records older than beforeSeq (0:
	// from the newest), newest first.
	ListGoalRecords(ctx context.Context, ownerID, goalID string, beforeSeq int64, limit int) ([]goal.Record, error)
	// ListGoalDigests returns up to limit digests whose to_seq is below
	// beforeSeq (0: from the newest), newest first.
	ListGoalDigests(ctx context.Context, ownerID, goalID string, beforeSeq int64, limit int) ([]goal.Digest, error)
	// ApplyGoalChange writes one change atomically and returns the goal.
	ApplyGoalChange(ctx context.Context, ownerID string, change goal.Change) (goal.Doc, error)
	// ListGoalSessions returns every conversation link of the owner's goals,
	// deleted goals included, so their conversations stay goal conversations.
	ListGoalSessions(ctx context.Context, ownerID string) ([]goal.SessionLink, error)
	// ListExpiredGoals returns goals of any owner soft-deleted before the
	// cutoff, whole (all records, objects and conversations), oldest first.
	ListExpiredGoals(ctx context.Context, before time.Time, limit int) ([]goal.Doc, error)
	// PurgeGoal removes a soft-deleted goal with its records, notes, objects
	// and conversation links.
	PurgeGoal(ctx context.Context, owner, id string) error
}

// MedicineRepository is mandatory on every authoritative backend. Its typed
// methods preserve owner isolation and atomic inventory/receipt commits.
type MedicineRepository interface {
	ReadMedicineBox(context.Context, string) (medicine.Box, error)
	ApplyMedicineBatch(context.Context, string, medicine.Batch) (medicine.Receipt, error)
	ImportMedicines(context.Context, string, medicine.ImportRequest) (medicine.ImportResult, error)
	GetMedicineOperation(context.Context, string, string) (medicine.OperationResult, bool, error)
}

type ISCPOnboardingRepository interface {
	SaveISCPOnboarding(context.Context, app.ISCPOnboarding) (app.ISCPOnboarding, error)
	GetISCPOnboarding(context.Context, string) (app.ISCPOnboarding, bool, error)
	ListISCPOnboardings(context.Context, string) ([]app.ISCPOnboarding, error)
}

type OwnerRepository interface {
	GetOwnerProfile(context.Context) (app.OwnerProfile, error)
	UpdateOwnerProfile(context.Context, app.OwnerProfile) (app.OwnerProfile, error)
	GetOwnerProfileByID(context.Context, string) (app.OwnerProfile, bool, error)
	SaveOwnerProfile(context.Context, app.OwnerProfile) (app.OwnerProfile, error)
	ListOwnerProfiles(context.Context) ([]app.OwnerProfile, error)
	FindOwnerProfileByExternalRef(context.Context, string, string) (app.OwnerProfile, bool, error)
}

type ClientRepository interface {
	GetClient(context.Context, string) (app.Client, bool, error)
	ListClients(context.Context) ([]app.Client, error)
	RegisterClient(context.Context, app.Client) (app.Client, error)
	RevokeClient(context.Context, string) (app.Client, error)
	DeleteClient(context.Context, string) (app.Client, error)
	FindClientByTokenHash(context.Context, string) (app.Client, bool, error)
	TouchClient(context.Context, string) (app.Client, bool, error)
	SavePairingCode(context.Context, app.PairingCode) (app.PairingCode, error)
	GetPairingCode(context.Context, string) (app.PairingCode, bool, error)
	ClaimPairingCode(context.Context, string, app.Client) (app.PairingCode, app.Client, error)
}

type CredentialRepository interface {
	SaveCredentialSecret(context.Context, CredentialSaveCommand) (app.CredentialSecret, error)
	GetCredentialSecret(context.Context, string) (app.CredentialSecret, bool, error)
	ListCredentialSecrets(context.Context) ([]app.CredentialSecret, error)
	DeleteCredentialSecret(context.Context, CredentialDeleteCondition) (app.CredentialSecret, error)
}

type ConnectorRepository interface {
	GetConnectorSetting(context.Context, string, string) (app.ConnectorSetting, bool, error)
	ListConnectorSettings(context.Context, string) ([]app.ConnectorSetting, error)
	ListAllConnectorSettings(context.Context) ([]app.ConnectorSetting, error)
	UpdateConnectorSetting(context.Context, app.ConnectorSetting, int64) (app.ConnectorSetting, error)
	GetEmailProviderSetting(context.Context, string, string) (app.EmailProviderSetting, bool, error)
	ListEmailProviderSettings(context.Context, string) ([]app.EmailProviderSetting, error)
	UpdateEmailProviderSetting(context.Context, app.EmailProviderSetting, int64) (app.EmailProviderSetting, error)
	CreateNotificationBinding(context.Context, app.NotificationBinding) (app.NotificationBinding, error)
	GetNotificationBinding(context.Context, string) (app.NotificationBinding, bool, error)
	ListNotificationBindings(context.Context, string, string) ([]app.NotificationBinding, error)
	UpdateNotificationBinding(context.Context, NotificationBindingUpdateCommand) (app.NotificationBinding, error)
}

type SessionRepository interface {
	GetWorkbenchDraft(context.Context, string, string) (app.WorkbenchDraft, error)
	SaveWorkbenchDraft(context.Context, string, string, app.WorkbenchDraft) (app.WorkbenchDraft, error)
	CreateSession(context.Context, string) (app.Session, error)
	CreateSessionWithScope(context.Context, string, string, string, string, bool) (app.Session, error)
	ListSessions(context.Context) ([]app.Session, error)
	GetSession(context.Context, string) (app.Session, bool, error)
	UpdateSessionTitle(context.Context, string, string) (app.Session, error)
	DeleteSession(context.Context, string) (app.Session, error)
}

// ConversationSyncRepository serves the link layer's backend-authoritative
// conversation sync (docs/client-link-layer-design.md section 4): a change
// feed by session revision, paging by message sequence and archive state.
// AllDevices selects the conversations of every origin in SessionChanges.
// Device IDs are never "*".
const AllDevices = "*"

type ConversationSyncRepository interface {
	// SessionChanges returns the owner's sessions (and deletion tombstones)
	// created by deviceID whose revision is greater than cursor, ordered by
	// revision. AllDevices returns those of every origin (design 4.4).
	SessionChanges(ctx context.Context, ownerID, deviceID string, cursor int64, limit int) ([]app.SessionChange, error)
	// CreateDeviceSession creates a conversation owned by the link device
	// deviceID. Ownership never changes afterwards.
	CreateDeviceSession(ctx context.Context, title, ownerID, workspaceRoot, deviceID string) (app.Session, error)
	// SessionHeader returns a session with its sync fields.
	SessionHeader(ctx context.Context, id string) (app.Session, bool, error)
	// ListMessagePage returns up to limit messages, oldest first, with
	// seq < beforeSeq (0 = latest) or seq > afterSeq when afterSeq > 0.
	// more reports whether older messages exist before the page.
	ListMessagePage(ctx context.Context, sessionID string, beforeSeq, afterSeq int64, limit int) ([]app.Message, bool, error)
	SetSessionArchived(ctx context.Context, id string, archived bool) (app.Session, error)
	FindMessageByClientID(ctx context.Context, sessionID, clientMessageID string) (app.Message, bool, error)
	// SearchConversations finds the owner's visible conversations created
	// by deviceID (AllDevices: every origin) whose title or message content
	// contains query, case-insensitively. It returns at most limit
	// title-only hits (title matches, no message does) and at most limit
	// message hits, each newest first.
	SearchConversations(ctx context.Context, ownerID, deviceID, query string, limit int) (ConversationSearch, error)
}

// ConversationSearch is the bounded result of SearchConversations.
type ConversationSearch struct {
	// Titles are the sessions whose title matched while none of their
	// messages did, most recently updated first.
	Titles []app.Session
	// Messages are the matching messages with their sessions, newest
	// first.
	Messages []ConversationMessageHit
}

// ConversationMessageHit is one matching message and its session.
type ConversationMessageHit struct {
	Session app.Session
	Message app.Message
}

// ConversationSearchMaxLimit bounds each list of a ConversationSearch.
const ConversationSearchMaxLimit = 200

type ConversationRepository interface {
	AddMessage(context.Context, app.Message) (app.Message, error)
	ListMessages(context.Context, string) ([]app.Message, error)
	ListRecentMessages(context.Context, string, time.Time, string, int) ([]app.Message, error)
	MessageEventHead(context.Context, string) (string, error)
	MessageEventsAfter(context.Context, string, string, int) (MessageEventPage, error)
	// CountVisibleMessages counts the messages of every session that
	// ListSessions returns (hidden sessions excluded) without loading them.
	CountVisibleMessages(context.Context) (int, error)
}

type RunRepository interface {
	SaveRunFeedback(context.Context, app.RunFeedback) (app.RunFeedback, error)
	ListRunFeedback(context.Context, string) ([]app.RunFeedback, error)
	SaveRun(context.Context, app.AgentRun) (app.AgentRun, error)
	GetRun(context.Context, string) (app.AgentRun, bool, error)
	ListRuns(context.Context, string) ([]app.AgentRun, error)
	// CountVisibleRuns counts the runs of every session that ListSessions
	// returns (hidden sessions excluded) without loading them.
	CountVisibleRuns(context.Context) (int, error)
	SaveModelCall(context.Context, app.ModelCall) (app.ModelCall, error)
	ListModelCalls(context.Context, string, string) ([]app.ModelCall, error)
	LatestModelCallsByLane(context.Context) (map[string]app.ModelCall, error)
	// ModelCallStats aggregates every persisted model call without loading it.
	ModelCallStats(context.Context) (app.ModelCallStats, error)
	SaveToolCall(context.Context, app.ToolCall) (app.ToolCall, error)
	GetToolCall(context.Context, string) (app.ToolCall, bool, error)
	ListToolCalls(context.Context, string) ([]app.ToolCall, error)
	ListRecentToolCalls(context.Context, string, time.Time, string, int) ([]app.ToolCall, error)
	// CountToolCalls counts every persisted tool call without loading it.
	CountToolCalls(context.Context) (int, error)
	SaveEpisodeSummary(context.Context, app.EpisodeSummary) (app.EpisodeSummary, error)
	ListEpisodeSummaries(context.Context, string) ([]app.EpisodeSummary, error)
	ListRecentEpisodeSummaries(context.Context, string, time.Time, int) ([]app.EpisodeSummary, error)
	// CountEpisodeSummaries counts every persisted episode summary without
	// loading it.
	CountEpisodeSummaries(context.Context) (int, error)
}

type DocumentRepository interface {
	SaveDocumentRecord(context.Context, app.DocumentRecord) (app.DocumentRecord, error)
	GetDocumentRecord(context.Context, string) (app.DocumentRecord, bool, error)
	ListDocumentRecords(context.Context, string, string, int) ([]app.DocumentRecord, error)
}

type ApprovalRepository interface {
	SaveApproval(context.Context, app.Approval) (app.Approval, error)
	GetApproval(context.Context, string) (app.Approval, bool, error)
	FindApprovalByExternalRef(context.Context, app.ApprovalSource, string) (app.Approval, bool, error)
	UpdatePendingApproval(context.Context, ApprovalUpdateCommand) (app.Approval, error)
	ResolveApproval(context.Context, string, app.ApprovalStatus, string) (app.Approval, error)
	ResolveApprovalWithInputs(context.Context, string, app.ApprovalStatus, string, app.ApprovalInputSubmission) (app.Approval, error)
	ListApprovals(context.Context, app.ApprovalStatus) ([]app.Approval, error)
}

type AuditRepository interface {
	AddAudit(context.Context, app.AuditEvent) error
	ListAudit(context.Context, string) ([]app.AuditEvent, error)
	EventsAfter(context.Context, string, string) ([]app.Event, error)
	ReadEventWindow(context.Context, string, int, bool) (EventWindow, error)
}

type EvaluationRepository interface {
	SaveEvalRun(context.Context, app.EvalRun) (app.EvalRun, error)
	GetEvalRun(context.Context, string) (app.EvalRun, bool, error)
	ListEvalRuns(context.Context) ([]app.EvalRun, error)
}

type ArtifactMetadataRepository interface {
	SaveArtifactObject(context.Context, app.ArtifactObject) (app.ArtifactObject, error)
	ListArtifactObjects(context.Context, int) ([]app.ArtifactObject, error)
	// FindArtifactObjectByURI returns the newest artifact object with the
	// given URI. An empty sessionID or runID matches any session or run.
	FindArtifactObjectByURI(context.Context, string, string, string) (app.ArtifactObject, bool, error)
}

type BrowserStateRepository interface {
	SaveBrowserAuthRecord(context.Context, app.BrowserAuthRecord) (app.BrowserAuthRecord, error)
	GetBrowserAuthRecord(context.Context, string) (app.BrowserAuthRecord, bool, error)
	FindBrowserAuthRecord(context.Context, string, string, string, string, string) (app.BrowserAuthRecord, bool, error)
	ListBrowserAuthRecords(context.Context, string, string) ([]app.BrowserAuthRecord, error)
	RevokeBrowserAuthRecord(context.Context, string, string) (app.BrowserAuthRecord, error)
	SaveBrowserLoginBlock(context.Context, app.BrowserLoginBlock) (app.BrowserLoginBlock, error)
	UpdateBrowserLoginBlock(context.Context, app.BrowserLoginBlock, int64) (app.BrowserLoginBlock, error)
	GetBrowserLoginBlock(context.Context, string) (app.BrowserLoginBlock, bool, error)
	FindActiveBrowserLoginBlock(context.Context, string) (app.BrowserLoginBlock, bool, error)
	ListBrowserLoginBlocks(context.Context, string, string) ([]app.BrowserLoginBlock, error)
}

type MemoryRepository interface {
	AddMemoryCandidate(context.Context, app.MemoryCandidate) (app.MemoryCandidate, error)
	ResolveMemoryCandidate(context.Context, string, string) (app.MemoryCandidate, *app.Memory, error)
	ListMemoryCandidates(context.Context, string) ([]app.MemoryCandidate, error)
	SearchMemories(context.Context, string) ([]app.Memory, error)
	UpdateMemory(context.Context, string, string, string) (app.Memory, error)
	DeleteMemory(context.Context, string) (app.Memory, error)
	PruneMemories(context.Context, time.Time) ([]app.Memory, error)
}

type ScheduleRepository interface {
	AdvanceWorkbenchSchedule(context.Context, string, time.Time, time.Time, app.ReminderDelivery) (app.Reminder, error)
	SaveReminder(context.Context, app.Reminder) (app.Reminder, error)
	UpdatePendingReminder(context.Context, app.Reminder, time.Time) (app.Reminder, error)
	GetReminder(context.Context, string) (app.Reminder, bool, error)
	ListReminders(context.Context, app.ReminderFilter) ([]app.Reminder, error)
	ClaimDueReminders(context.Context, time.Time, time.Time, int) ([]app.Reminder, error)
	SaveReminderDelivery(context.Context, app.ReminderDelivery) (app.ReminderDelivery, error)
	ListReminderDeliveries(context.Context, string) ([]app.ReminderDelivery, error)
}

type PassiveNotificationRepository interface {
	CreatePassiveNotification(context.Context, app.PassiveNotification) (app.PassiveNotification, bool, error)
	GetPassiveNotification(context.Context, string, string) (app.PassiveNotification, bool, error)
	ListPassiveNotifications(context.Context, string, string, int) ([]app.PassiveNotification, error)
	CountUnreadPassiveNotifications(context.Context, string) (int, error)
	MarkPassiveNotificationRead(context.Context, string, string, time.Time) (app.PassiveNotification, error)
	MarkAllPassiveNotificationsRead(context.Context, string, time.Time) (int, error)
	// PrunePassiveNotifications bounds the durable inbox: notifications created
	// before cutoff are removed (a zero cutoff disables the retention sweep),
	// and each owner is trimmed to maxPerOwner records (zero or negative
	// disables the cap), evicting read notifications oldest-first before
	// touching unread ones. Pruned idempotency keys become replayable; the
	// dedup window intentionally equals the retention window.
	PrunePassiveNotifications(context.Context, time.Time, int) (int, error)
	// PassiveNotificationRevision reports a counter that increases whenever the
	// owner's inbox changes (create, mark-read, prune). It is process-local and
	// resets on restart; callers may only compare values for equality.
	PassiveNotificationRevision(context.Context, string) (uint64, error)
}

type DeliveryRecordRepository interface {
	SaveMessageReceive(context.Context, app.MessageReceiveRecord) (app.MessageReceiveRecord, error)
	GetMessageReceive(context.Context, string) (app.MessageReceiveRecord, bool, error)
	FindMessageReceive(context.Context, app.EndpointID, string) (app.MessageReceiveRecord, bool, error)
	ListMessageReceives(context.Context, string, string, int) ([]app.MessageReceiveRecord, error)
	SaveMessageDelivery(context.Context, app.MessageDeliveryRecord) (app.MessageDeliveryRecord, error)
	GetMessageDelivery(context.Context, app.DeliveryID) (app.MessageDeliveryRecord, bool, error)
	FindMessageDeliveryByIdempotency(context.Context, string, string, string) (app.MessageDeliveryRecord, bool, error)
	ListMessageDeliveries(context.Context, string, string, int) ([]app.MessageDeliveryRecord, error)
	SaveChannelInboxUpdate(context.Context, app.ChannelInboxUpdate) (app.ChannelInboxUpdate, error)
	GetChannelInboxUpdate(context.Context, string) (app.ChannelInboxUpdate, bool, error)
	FindChannelInboxUpdate(context.Context, string, string) (app.ChannelInboxUpdate, bool, error)
	ListChannelInboxUpdates(context.Context, string, string, time.Time, int) ([]app.ChannelInboxUpdate, error)
}

type ExternalChatRepository interface {
	SaveExternalChatSession(context.Context, app.ExternalChatSession) (app.ExternalChatSession, error)
	GetExternalChatSession(context.Context, string) (app.ExternalChatSession, bool, error)
	ListExternalChatSessions(context.Context, string, string) ([]app.ExternalChatSession, error)
	FindExternalChatSession(context.Context, string, string, string) (app.ExternalChatSession, bool, error)
	FindExternalChatSessionByLinkedSessionID(context.Context, string) (app.ExternalChatSession, bool, error)
	SaveExternalChatMessage(context.Context, app.ExternalChatMessage) (app.ExternalChatMessage, error)
	GetExternalChatMessage(context.Context, string) (app.ExternalChatMessage, bool, error)
	FindExternalChatMessageByExternalID(context.Context, string, string) (app.ExternalChatMessage, bool, error)
	ListExternalChatMessages(context.Context, string, int) ([]app.ExternalChatMessage, error)
}

type MCPRepository interface {
	DeleteMCPInvocationSession(context.Context, string) (app.Session, error)
	SaveMCPAccessTicket(context.Context, app.MCPAccessTicket) (app.MCPAccessTicket, error)
	GetMCPAccessTicket(context.Context, string) (app.MCPAccessTicket, bool, error)
	FindMCPAccessTicketBySecretHash(context.Context, string) (app.MCPAccessTicket, bool, error)
	ListMCPAccessTickets(context.Context, string) ([]app.MCPAccessTicket, error)
	RedeemMCPAccessTicket(context.Context, string, app.MCPPeerIdentity, time.Time) (app.MCPBinding, error)
	RevokeMCPAccessTicket(context.Context, string, time.Time) (app.MCPAccessTicket, error)
	DeleteMCPAccessTicket(context.Context, string, string) (app.MCPAccessTicket, error)
	GetMCPBinding(context.Context, string) (app.MCPBinding, bool, error)
	FindMCPBindingForPeer(context.Context, string, string, string) (app.MCPBinding, bool, error)
	ListMCPBindings(context.Context, string) ([]app.MCPBinding, error)
	RevokeMCPBinding(context.Context, string, time.Time) (app.MCPBinding, error)
	DeleteMCPBinding(context.Context, string, string) (app.MCPBinding, error)
	DeleteMCPAccessRecords(context.Context, string) (MCPAccessRecordDeletion, error)
	TouchMCPBinding(context.Context, string, string, time.Time) error
	CreateMCPOperation(context.Context, app.MCPOperation) (app.MCPOperation, bool, error)
	GetMCPOperation(context.Context, string) (app.MCPOperation, bool, error)
	FindMCPOperationByIdempotency(context.Context, string, string) (app.MCPOperation, bool, error)
	ListMCPOperations(context.Context, string) ([]app.MCPOperation, error)
	UpdateMCPOperation(context.Context, app.MCPOperation, int64) (app.MCPOperation, error)
}

func ReconcileOwnerProfileWrite(ctx context.Context, repository OwnerRepository, candidate app.OwnerProfile, writeErr error) (app.OwnerProfile, error) {
	if writeErr == nil {
		return candidate, nil
	}
	if StoreErrorCodeOf(writeErr) != StoreErrorUnknownOutcome || strings.TrimSpace(candidate.ID) == "" {
		return app.OwnerProfile{}, writeErr
	}
	profile, found, err := repository.GetOwnerProfileByID(ctx, candidate.ID)
	if err != nil {
		return app.OwnerProfile{}, errors.Join(writeErr, err)
	}
	if found && OwnerProfilesEqual(profile, candidate) {
		return profile, nil
	}
	return app.OwnerProfile{}, writeErr
}

// Compile-time checks keep every repository available on all three backends.
var (
	_ ISCPOnboardingRepository   = (*MemoryStore)(nil)
	_ ISCPOnboardingRepository   = (*FileStore)(nil)
	_ ISCPOnboardingRepository   = (*PostgresStore)(nil)
	_ OwnerRepository            = (*MemoryStore)(nil)
	_ OwnerRepository            = (*FileStore)(nil)
	_ OwnerRepository            = (*PostgresStore)(nil)
	_ ClientRepository           = (*MemoryStore)(nil)
	_ ClientRepository           = (*FileStore)(nil)
	_ ClientRepository           = (*PostgresStore)(nil)
	_ CredentialRepository       = (*MemoryStore)(nil)
	_ CredentialRepository       = (*FileStore)(nil)
	_ CredentialRepository       = (*PostgresStore)(nil)
	_ ConnectorRepository        = (*MemoryStore)(nil)
	_ ConnectorRepository        = (*FileStore)(nil)
	_ ConnectorRepository        = (*PostgresStore)(nil)
	_ SessionRepository          = (*MemoryStore)(nil)
	_ SessionRepository          = (*FileStore)(nil)
	_ SessionRepository          = (*PostgresStore)(nil)
	_ ConversationRepository     = (*MemoryStore)(nil)
	_ ConversationRepository     = (*FileStore)(nil)
	_ ConversationRepository     = (*PostgresStore)(nil)
	_ RunRepository              = (*MemoryStore)(nil)
	_ RunRepository              = (*FileStore)(nil)
	_ RunRepository              = (*PostgresStore)(nil)
	_ DocumentRepository         = (*MemoryStore)(nil)
	_ DocumentRepository         = (*FileStore)(nil)
	_ DocumentRepository         = (*PostgresStore)(nil)
	_ ApprovalRepository         = (*MemoryStore)(nil)
	_ ApprovalRepository         = (*FileStore)(nil)
	_ ApprovalRepository         = (*PostgresStore)(nil)
	_ AuditRepository            = (*MemoryStore)(nil)
	_ AuditRepository            = (*FileStore)(nil)
	_ AuditRepository            = (*PostgresStore)(nil)
	_ EvaluationRepository       = (*MemoryStore)(nil)
	_ EvaluationRepository       = (*FileStore)(nil)
	_ EvaluationRepository       = (*PostgresStore)(nil)
	_ ArtifactMetadataRepository = (*MemoryStore)(nil)
	_ ArtifactMetadataRepository = (*FileStore)(nil)
	_ ArtifactMetadataRepository = (*PostgresStore)(nil)
	_ BrowserStateRepository     = (*MemoryStore)(nil)
	_ BrowserStateRepository     = (*FileStore)(nil)
	_ BrowserStateRepository     = (*PostgresStore)(nil)
	_ MemoryRepository           = (*MemoryStore)(nil)
	_ MemoryRepository           = (*FileStore)(nil)
	_ MemoryRepository           = (*PostgresStore)(nil)
	_ ScheduleRepository         = (*MemoryStore)(nil)
	_ ScheduleRepository         = (*FileStore)(nil)
	_ ScheduleRepository         = (*PostgresStore)(nil)
	_ DeliveryRecordRepository   = (*MemoryStore)(nil)
	_ DeliveryRecordRepository   = (*FileStore)(nil)
	_ DeliveryRecordRepository   = (*PostgresStore)(nil)
	_ ExternalChatRepository     = (*MemoryStore)(nil)
	_ ExternalChatRepository     = (*FileStore)(nil)
	_ ExternalChatRepository     = (*PostgresStore)(nil)
	_ MCPRepository              = (*MemoryStore)(nil)
	_ MCPRepository              = (*FileStore)(nil)
	_ MCPRepository              = (*PostgresStore)(nil)
)

var _ PassiveNotificationRepository = (*MemoryStore)(nil)
var _ PassiveNotificationRepository = (*FileStore)(nil)
var _ PassiveNotificationRepository = (*PostgresStore)(nil)

// EmailSendLedgerRepository holds the Gateway-owned email send ledger
// (docs/app-cli-retirement-automation-script-migration.md §7).
type EmailSendLedgerRepository interface {
	ChangeEmailSendOperation(context.Context, EmailSendOperationCommand) (EmailSendOperationResult, error)
	ListEmailSendOperations(context.Context, string, []string) ([]EmailSendOperation, error)
	GetEmailSendOperation(context.Context, string, string) (EmailSendOperation, bool, error)
}

// EmailRepository is the durable email-management aggregate, independent of
// Agent conversations and provider send settings.
type EmailRepository interface {
	GetEmailProviderVersions(context.Context, string) (map[string]int64, error)
	ResolveEmailIntake(context.Context, string, EmailIntakeOperation) (EmailIntakeResolution, error)
	ActivateEmailEventPolicy(context.Context, EmailCommand) (EmailEventPolicy, error)
	ActivateEmailTimelinePolicy(context.Context, EmailCommand) (EmailTimelinePolicy, error)
	ChangeEmailAssignment(context.Context, EmailManualAssignment) (app.EmailMail, error)
	RenameEmailConversation(context.Context, EmailConversationRename) (app.EmailConversation, error)
	DeleteEmailConversation(context.Context, EmailConversationDelete) (EmailConversationDeleteResult, error)

	ListEmailDraftPage(context.Context, EmailQuery) (EmailDraftPage, error)
	ChangeEmailDraft(context.Context, EmailDraftCommand) (EmailDraftResult, error)
	ListEmailDrafts(context.Context, string, string) ([]EmailDraft, error)
	PublishEmailClassification(context.Context, EmailClassificationCommand) (app.EmailMail, error)
	OverrideEmailClassification(context.Context, EmailClassificationOverride) (app.EmailMail, error)
	PurgeEmailCaptures(context.Context, EmailCapturePurgeCommand) (EmailCapturePurgeResult, error)
	ScanEmailCaptures(context.Context, EmailCaptureScan) ([]app.EmailCaptureVersion, error)
	AdoptEmailCapture(context.Context, EmailCaptureAdoption) (app.EmailMail, error)
	UpdateEmailSenderRule(context.Context, EmailSenderRuleCommand) (app.EmailSenderRule, error)
	ListEmailSenderRules(context.Context, EmailQuery) ([]app.EmailSenderRule, error)
	GetEmailThread(context.Context, string, string) (app.EmailProviderThread, bool, error)
	BindEmailMailbox(context.Context, EmailBindCommand) (app.EmailMailbox, error)
	PauseEmailMailbox(context.Context, EmailPauseCommand) (app.EmailMailbox, error)
	GetEmailOwnerStatus(context.Context, string) (app.EmailOwnerStatus, error)
	ListEmailMailboxes(context.Context, string) ([]app.EmailMailbox, error)
	GetEmailMailbox(context.Context, string, string) (app.EmailMailbox, bool, error)
	BeginEmailSync(context.Context, EmailSyncBeginCommand) (EmailSyncCheckpoint, error)
	CommitEmailSync(context.Context, EmailSyncCommitCommand) (EmailSyncCommitResult, error)
	ReportEmailSourceFailure(context.Context, EmailSourceFailureCommand) (app.EmailMail, error)
	ListEmailSyncWarnings(context.Context, EmailQuery) (EmailSyncWarningPage, error)
	AcknowledgeEmailSyncWarning(context.Context, EmailSyncWarningAck) (app.EmailSyncWarning, error)
	AdmitEmailDiscovery(context.Context, EmailDiscoveryCommand) (EmailDiscoveryAdmission, error)
	RequestEmailJob(context.Context, EmailJobRequest) (app.EmailJob, error)
	ApplyEmailObserver(context.Context, EmailObserverCommand) (EmailObserverResult, error)
	ClaimEmailJob(context.Context, EmailJobClaim) (app.EmailJob, bool, error)
	RenewEmailJob(context.Context, EmailJobRenew) (app.EmailJob, error)
	FinishEmailJob(context.Context, EmailJobFinish) (app.EmailJob, error)
	PublishEmailCapture(context.Context, EmailCaptureCommand) (app.EmailMail, error)
	PublishEmailRepresentation(context.Context, EmailRepresentationCommand) (app.EmailMail, error)
	PublishEmailRenderPreview(context.Context, EmailRenderPreviewCommand) (app.EmailRenderPreview, error)
	PublishEmailContext(context.Context, EmailContextCommand) (app.EmailMail, error)
	ExpandEmailRefresh(context.Context, EmailRefreshCommand) (EmailRefreshResult, error)
	CommitEmailAssignment(context.Context, EmailAssignmentCommand) (app.EmailMail, error)
	PublishEmailConcern(context.Context, EmailConcernCommand) (app.EmailAssignmentConcern, error)
	PublishEmailSummary(context.Context, EmailSummaryCommand) (app.EmailSummary, error)
	MarkEmailMailsViewed(context.Context, EmailViewedCommand) ([]app.EmailViewReceipt, error)
	ListEmailMails(context.Context, EmailQuery) (EmailMailPage, error)
	GetEmailMail(context.Context, string, string) (app.EmailMail, bool, error)
	GetEmailCapture(context.Context, string, string) (app.EmailCaptureVersion, bool, error)
	GetEmailRepresentation(context.Context, string, string) (app.EmailRepresentation, bool, error)
	GetEmailRenderPreview(context.Context, string, string, string) (app.EmailRenderPreview, bool, error)
	GetEmailContext(context.Context, string, string) (app.EmailContextVersion, bool, error)
	ListEmailConversations(context.Context, EmailQuery) (EmailConversationPage, error)
	GetEmailConversation(context.Context, string, string) (app.EmailConversation, bool, error)
	FindEmailCandidates(context.Context, EmailCandidateQuery) (EmailCandidateSet, error)
	GetEmailAnalysisTarget(context.Context, string, string, string) (app.EmailAnalysisTarget, bool, error)
	ListEmailConcerns(context.Context, EmailQuery) ([]app.EmailAssignmentConcern, error)
	ListEmailJobs(context.Context, EmailQuery) ([]app.EmailJob, error)
	ListEmailThreads(context.Context, EmailQuery) ([]app.EmailProviderThread, error)
	ListEmailSyncRuns(context.Context, EmailQuery) ([]app.EmailSyncRun, error)
	ReconcileEmailCommand(context.Context, string, string) (EmailCommandReceipt, bool, error)
}

type EmailPresentationRepository interface {
	ReadEmailPresentations(context.Context, EmailPresentationQuery) ([]app.EmailLocalizedPresentation, error)
	EnsureEmailPresentations(context.Context, EmailPresentationCommand) ([]app.EmailLocalizedPresentation, error)
	GetEmailPresentation(context.Context, string, string) (app.EmailLocalizedPresentation, bool, error)
	PublishEmailPresentation(context.Context, EmailPresentationPublish) (app.EmailLocalizedPresentation, error)
}
