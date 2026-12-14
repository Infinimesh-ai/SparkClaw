package app

import "time"

const (
	BrowserWorkflowStateSchemaVersion = 2
	BrowserHandoffSchemaVersion       = 2
	BrowserGoalContractSchemaVersion  = 1
	BrowserWorkflowRevision2          = 2
	BrowserWorkflowRevision3          = 3
	BrowserWorkflowRevision4          = 4
	// BrowserWorkflowRevision5 is the browser.interaction step loop: one
	// model step per page action on the latest complete snapshot, with the
	// owner asked through the approval box whenever a step needs a person.
	BrowserWorkflowRevision5   = 5
	BrowserFormDraftMaxActions = 5
	// BrowserInteractionActionCeiling is the hard ceiling of the merged
	// browser interaction action cap; the effective cap is derived from the
	// model context capacity when the plan is frozen.
	BrowserInteractionActionCeiling = 16
	// BrowserInteractionActionBytes is the declared observation size of one
	// browser action (act, settle, snapshot, validate, assess).
	BrowserInteractionActionBytes = 10000
)

type BrowserPresentation string

const (
	BrowserPresentationHidden  BrowserPresentation = "hidden"
	BrowserPresentationVisible BrowserPresentation = "visible"
)

type BrowserTargetKind string

const (
	BrowserTargetExplicitURL           BrowserTargetKind = "explicit_url"
	BrowserTargetRegisteredDestination BrowserTargetKind = "registered_destination"
	BrowserTargetInfoSearch            BrowserTargetKind = "info_search"
	BrowserTargetInfoResolved          BrowserTargetKind = "info_resolved"
	BrowserTargetCurrentTab            BrowserTargetKind = "current_tab"
)

type BrowserQueryProvenance string

const (
	BrowserQueryOwnerSupplied     BrowserQueryProvenance = "owner_supplied"
	BrowserQueryDestinationStatic BrowserQueryProvenance = "destination_static"
	BrowserQueryProviderVolatile  BrowserQueryProvenance = "provider_volatile"
)

type BrowserSessionRef struct {
	OwnerID            string              `json:"owner_id"`
	ProfileID          string              `json:"profile_id"`
	Presentation       BrowserPresentation `json:"presentation"`
	Generation         uint64              `json:"generation"`
	ProviderSessionRef string              `json:"provider_session_ref,omitempty"`
	AcquiredAt         time.Time           `json:"acquired_at,omitempty"`
	LastSeenAt         time.Time           `json:"last_seen_at,omitempty"`
}

type BrowserTargetDescriptor struct {
	TargetKind      BrowserTargetKind      `json:"target_kind"`
	TargetPhrase    string                 `json:"target_phrase,omitempty"`
	CanonicalURL    string                 `json:"canonical_url,omitempty"`
	DestinationID   string                 `json:"destination_id,omitempty"`
	RoutePath       string                 `json:"route_path,omitempty"`
	RouteFragment   string                 `json:"route_fragment,omitempty"`
	QueryProvenance BrowserQueryProvenance `json:"query_provenance,omitempty"`
	RedactedURL     string                 `json:"redacted_url,omitempty"`
}

type BrowserGoalContract struct {
	GoalID           string                  `json:"goal_id"`
	SchemaVersion    int                     `json:"schema_version"`
	OwnerGoal        string                  `json:"owner_goal"`
	RequiredCriteria []string                `json:"required_criteria"`
	ForbiddenEffects []string                `json:"forbidden_effects"`
	Target           BrowserTargetDescriptor `json:"target"`
	MaxClicks        int                     `json:"max_clicks"`
	// MaxActions bounds clicks, typing and selection together (revision 4).
	MaxActions            int       `json:"max_actions,omitempty"`
	CreatedFromSnapshotID string    `json:"created_from_snapshot_id"`
	CreatedAt             time.Time `json:"created_at"`
}

type BrowserResultEvidence struct {
	ID                      string                  `json:"id"`
	SchemaVersion           int                     `json:"schema_version"`
	Target                  BrowserTargetDescriptor `json:"target"`
	HiddenSession           BrowserSessionRef       `json:"hidden_session"`
	HiddenPageID            string                  `json:"hidden_page_id"`
	HiddenSnapshotID        string                  `json:"hidden_snapshot_id"`
	HiddenSnapshotDigest    string                  `json:"hidden_snapshot_digest"`
	HiddenContentDigest     string                  `json:"hidden_content_digest,omitempty"`
	GoalAssessmentCallID    string                  `json:"goal_assessment_call_id,omitempty"`
	GoalEvidenceRefs        []string                `json:"goal_evidence_refs,omitempty"`
	VisibleSession          BrowserSessionRef       `json:"visible_session,omitempty"`
	VisiblePageID           string                  `json:"visible_page_id,omitempty"`
	VisibleSnapshotID       string                  `json:"visible_snapshot_id,omitempty"`
	VisibleSnapshotDigest   string                  `json:"visible_snapshot_digest,omitempty"`
	VisibleContentDigest    string                  `json:"visible_content_digest,omitempty"`
	PresentationEquivalent  bool                    `json:"presentation_equivalent,omitempty"`
	PresentationAssertionID string                  `json:"presentation_assertion_id,omitempty"`
	// ActionLimitReached marks a result presented at the action cap: the last
	// validated state, not a verified goal.
	ActionLimitReached bool      `json:"action_limit_reached,omitempty"`
	SourceToolCallIDs  []string  `json:"source_tool_call_ids"`
	VerifiedAt         time.Time `json:"verified_at,omitempty"`
}

type BrowserPublicTargetEvidence struct {
	EvidenceID         string    `json:"evidence_id"`
	ResolutionSource   string    `json:"resolution_source"`
	OwnerTargetPhrase  string    `json:"owner_target_phrase"`
	RequestedSurface   string    `json:"requested_surface_kind"`
	InfoRequestID      string    `json:"info_request_id,omitempty"`
	InfoResultIndex    *int      `json:"info_result_index,omitempty"`
	SourceResultRef    string    `json:"source_result_ref,omitempty"`
	CanonicalEntryURL  string    `json:"canonical_entry_url"`
	NormalizedFinalURL string    `json:"normalized_final_url"`
	ObservedRedirects  []string  `json:"observed_redirect_chain,omitempty"`
	SafetyGateStatus   string    `json:"safety_gate_status"`
	CreatedAt          time.Time `json:"created_at"`
}

type BrowserDraftAction struct {
	ActionID          string `json:"action_id"`
	SessionGeneration uint64 `json:"session_generation"`
	PageGeneration    uint64 `json:"page_generation"`
	PageID            string `json:"page_id"`
	SnapshotID        string `json:"snapshot_id"`
	SnapshotDigest    string `json:"snapshot_digest"`
	ElementRef        string `json:"element_ref"`
	Role              string `json:"role,omitempty"`
	AccessibleName    string `json:"accessible_name,omitempty"`
	FormContext       string `json:"form_context,omitempty"`
	Operation         string `json:"operation"`
	ValueSource       string `json:"value_source"`
	ValueDigest       string `json:"value_digest"`
	Completed         bool   `json:"completed"`
}

// BrowserActionRecord is one validated-or-pending action of the merged
// browser interaction, in execution order. Filled values are never stored;
// ValueDigest identifies them.
type BrowserActionRecord struct {
	ToolCallID     string `json:"tool_call_id"`
	Operation      string `json:"operation"`
	PageID         string `json:"page_id"`
	SnapshotID     string `json:"snapshot_id"`
	ElementRef     string `json:"element_ref"`
	Role           string `json:"role,omitempty"`
	AccessibleName string `json:"accessible_name,omitempty"`
	FormContext    string `json:"form_context,omitempty"`
	ValueDigest    string `json:"value_digest,omitempty"`
	Validated      bool   `json:"validated,omitempty"`
	// RouteOrigin is the scheme://host[:port] of the page the action
	// reached, recorded from the fresh snapshot after it. Only the origin is
	// kept: a path or query may carry the value the owner typed. Once the
	// action is validated, this origin counts as the run's current route.
	RouteOrigin string `json:"route_origin,omitempty"`
	// Effect is what the fresh snapshot after the action showed in the
	// step loop: changed or unchanged rendered content.
	Effect string `json:"effect,omitempty"`
}

// BrowserActionRejection is the last action Runtime refused before dispatch
// because its target does not fit the operation, for example typing into an
// option list or clicking a text field again after its click was validated.
// The model may correct it within the frozen correction bound.
type BrowserActionRejection struct {
	Operation      string `json:"operation"`
	ElementRef     string `json:"element_ref"`
	Role           string `json:"role,omitempty"`
	AccessibleName string `json:"accessible_name,omitempty"`
	Accepts        string `json:"accepts,omitempty"`
	Reason         string `json:"reason"`
}

type BrowserVisualEvidence struct {
	EvidenceID        string    `json:"evidence_id"`
	Reason            string    `json:"reason"`
	SessionGeneration uint64    `json:"session_generation"`
	PageGeneration    uint64    `json:"page_generation"`
	PageID            string    `json:"page_id"`
	SnapshotID        string    `json:"snapshot_id"`
	SnapshotDigest    string    `json:"snapshot_digest"`
	ScreenshotRef     string    `json:"screenshot_ref"`
	ScreenshotDigest  string    `json:"screenshot_digest"`
	NormalizedURL     string    `json:"normalized_url"`
	Summary           string    `json:"summary"`
	Model             string    `json:"model"`
	Stale             bool      `json:"stale"`
	CreatedAt         time.Time `json:"created_at"`
}

type BrowserWorkflowState struct {
	SchemaVersion   int                          `json:"schema_version"`
	Target          BrowserTargetDescriptor      `json:"target"`
	Goal            *BrowserGoalContract         `json:"goal,omitempty"`
	Result          *BrowserResultEvidence       `json:"result,omitempty"`
	PublicTarget    *BrowserPublicTargetEvidence `json:"public_target,omitempty"`
	DraftActions    []BrowserDraftAction         `json:"draft_actions,omitempty"`
	VisualEvidence  []BrowserVisualEvidence      `json:"visual_evidence,omitempty"`
	CompletedClicks int                          `json:"completed_clicks,omitempty"`
	Actions         []BrowserActionRecord        `json:"actions,omitempty"`
	// LastRejection explains the most recent corrected action to the next
	// action step; it is cleared when an action is dispatched.
	LastRejection *BrowserActionRejection `json:"last_rejection,omitempty"`
	// OwnerSteps are the steps the owner did in the browser after a handoff
	// (never a login), so later steps do not repeat them.
	OwnerSteps []BrowserOwnerStep `json:"owner_steps,omitempty"`
	// VisualLocates are the screenshot lookups of targets a snapshot did
	// not list: at most one per snapshot, and a missed target is told to
	// the next step.
	VisualLocates []BrowserVisualLocate `json:"visual_locates,omitempty"`
}

// BrowserVisualLocate is one screenshot lookup: the snapshot it was bound
// to, the target the step described, what the screenshot showed there and
// whether a snapshot control covers the point.
type BrowserVisualLocate struct {
	ToolCallID string `json:"tool_call_id"`
	SnapshotID string `json:"snapshot_id"`
	Target     string `json:"target"`
	Status     string `json:"status"`
	Label      string `json:"label,omitempty"`
	HitRef     string `json:"hit_ref,omitempty"`
}

// BrowserOwnerStep is one step a handoff gave the owner: its reason and the
// control or question it named.
type BrowserOwnerStep struct {
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}
