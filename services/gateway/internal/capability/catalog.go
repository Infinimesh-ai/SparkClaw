package capability

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

const (
	DefaultCatalogRevision = "2026-12-07.v37"
	RootID                 = app.CapabilityID("capability")
)

type NodeKind string

const (
	NodeBranch NodeKind = "branch"
	NodeLeaf   NodeKind = "leaf"
)

type Node struct {
	ID          app.CapabilityID         `json:"id"`
	ParentID    app.CapabilityID         `json:"parent_id,omitempty"`
	Kind        NodeKind                 `json:"kind"`
	Description string                   `json:"description"`
	Workflow    *app.WorkflowContractRef `json:"workflow,omitempty"`
	Route       *RouteContract           `json:"route,omitempty"`
}

type RouteContract struct {
	Operations              []app.RouteOperation                           `json:"operations"`
	OperationSourceKinds    map[app.RouteOperation][]app.MessageSourceKind `json:"operation_source_kinds,omitempty"`
	FactScopes              []app.RouteFactScope                           `json:"fact_scopes,omitempty"`
	TargetKinds             []string                                       `json:"target_kinds,omitempty"`
	RequireQuery            bool                                           `json:"require_query,omitempty"`
	QueryOptionalOperations []app.RouteOperation                           `json:"query_optional_operations,omitempty"`
	RequireLocation         bool                                           `json:"require_location,omitempty"`
	RequireTarget           bool                                           `json:"require_target,omitempty"`
	// MaxTargets above one lets grounding bind several targets of the same
	// kind; the workflow then runs once per target.
	MaxTargets    int               `json:"max_targets,omitempty"`
	TargetPolicy  RouteTargetPolicy `json:"target_policy,omitempty"`
	RequiredFacts []string          `json:"required_facts,omitempty"`
}

type RouteTargetPolicy string

const (
	RouteTargetRouteBound                 RouteTargetPolicy = "route_bound"
	RouteTargetRouteOrWorkflowPublicHTTPS RouteTargetPolicy = "route_or_workflow_public_https"
)

func (c RouteContract) AllowsWorkflowTargetResolution() bool {
	return c.TargetPolicy == RouteTargetRouteOrWorkflowPublicHTTPS
}

// SupportsSource keeps operation eligibility in the registered contract,
// including operations deliberately excluded from semantic scoring.
func (c RouteContract) SupportsSource(operation app.RouteOperation, source app.MessageSourceKind) bool {
	if !slices.Contains(c.Operations, operation) {
		return false
	}
	kinds, restricted := c.OperationSourceKinds[operation]
	return !restricted || slices.Contains(kinds, source)
}

type RouteOption struct {
	Path        []app.CapabilityID `json:"path"`
	Description string             `json:"description"`
	Contract    RouteContract      `json:"contract"`
}

type Catalog struct {
	revision string
	nodes    map[app.CapabilityID]Node
	children map[app.CapabilityID][]app.CapabilityID
}

func NewCatalog(revision string, nodes []Node) (Catalog, error) {
	revision = strings.TrimSpace(revision)
	if revision == "" {
		return Catalog{}, errors.New("capability catalog revision is required")
	}
	catalog := Catalog{
		revision: revision,
		nodes:    make(map[app.CapabilityID]Node, len(nodes)),
		children: make(map[app.CapabilityID][]app.CapabilityID),
	}
	for _, node := range nodes {
		if err := validateNodeShape(node); err != nil {
			return Catalog{}, err
		}
		if _, exists := catalog.nodes[node.ID]; exists {
			return Catalog{}, fmt.Errorf("capability %q is registered more than once", node.ID)
		}
		catalog.nodes[node.ID] = cloneNode(node)
	}
	root, ok := catalog.nodes[RootID]
	if !ok {
		return Catalog{}, fmt.Errorf("capability catalog root %q is missing", RootID)
	}
	if root.ParentID != "" || root.Kind != NodeBranch {
		return Catalog{}, errors.New("capability catalog root must be a parentless branch")
	}
	for _, node := range catalog.nodes {
		if node.ID == RootID {
			continue
		}
		parent, ok := catalog.nodes[node.ParentID]
		if !ok {
			return Catalog{}, fmt.Errorf("capability %q references unknown parent %q", node.ID, node.ParentID)
		}
		if parent.Kind != NodeBranch {
			return Catalog{}, fmt.Errorf("capability %q cannot use leaf %q as its parent", node.ID, node.ParentID)
		}
		catalog.children[node.ParentID] = append(catalog.children[node.ParentID], node.ID)
	}
	for parentID := range catalog.children {
		slices.Sort(catalog.children[parentID])
	}
	for _, node := range catalog.nodes {
		if node.Kind == NodeBranch && len(catalog.children[node.ID]) == 0 {
			return Catalog{}, fmt.Errorf("capability branch %q has no children", node.ID)
		}
		if err := catalog.validateConnected(node.ID); err != nil {
			return Catalog{}, err
		}
	}
	return catalog, nil
}

func DefaultCatalog() (Catalog, error) {
	branch := func(id, parent, description string) Node {
		return Node{ID: app.CapabilityID(id), ParentID: app.CapabilityID(parent), Kind: NodeBranch, Description: description}
	}
	leafRevision := func(id, parent, description string, revision int, route RouteContract) Node {
		workflow := app.WorkflowContractRef{ID: app.WorkflowID(id), Revision: revision}
		return Node{ID: app.CapabilityID(id), ParentID: app.CapabilityID(parent), Kind: NodeLeaf, Description: description, Workflow: &workflow, Route: &route}
	}
	leaf := func(id, parent, description string, route RouteContract) Node {
		return leafRevision(id, parent, description, 1, route)
	}
	return NewCatalog(DefaultCatalogRevision, []Node{
		branch(string(RootID), "", "Registered user-visible product capabilities."),
		branch("conversation", string(RootID), "Handle ordinary conversation answers and owner-authored multipart messages."),
		leafRevision(string(app.CapabilityConversationAnswer), "conversation", "Handle ordinary conversation answers and publish owner-authored multipart messages.", 3, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationAnswer, app.RouteOperationPublish}, RequireQuery: true,
			QueryOptionalOperations: []app.RouteOperation{app.RouteOperationPublish},
			OperationSourceKinds: map[app.RouteOperation][]app.MessageSourceKind{
				app.RouteOperationPublish: {app.MessageSourceWeb, app.MessageSourceThirdPartyDevice},
			},
		}),
		branch("dining", string(RootID), "Browse connected dining services with exact owner context."),
		leaf(string(app.CapabilityMCDOrder), "dining", "Order McDonald's in one continuous flow with confirmed store and immutable wallet payment approval.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationDraft}, RequireQuery: true}),
		branch("browser", string(RootID), "Use current Internet facts, weather cards for named locations, or a managed browser session."),
		leafRevision(string(app.CapabilityBrowserInternetSearch), "browser", "Retrieve read-only public facts that need current or authoritative external evidence, such as gold prices, exchange rates, stock or index quotes, news, and current sports results.", 2, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationSearch}, FactScopes: []app.RouteFactScope{app.RouteFactScopeCurrentInternet}, RequireQuery: true,
		}),
		leafRevision(string(app.CapabilityBrowserWeather), "browser", "Query current weather through Info and render one card per explicit location (up to five places named in the request) for current conditions or a short forecast.", 4, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationRead}, FactScopes: []app.RouteFactScope{app.RouteFactScopeWeatherSnapshot}, TargetKinds: []string{string(app.TargetKindLocation)},
			RequireQuery: true, RequireLocation: true, RequireTarget: true, RequiredFacts: []string{"location_source"}, MaxTargets: 5,
		}),
		leafRevision(string(app.CapabilityBrowserAutomation), "browser", "Open or focus one explicit URL, registered destination, or named public website in the managed browser.", app.BrowserWorkflowRevision3, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationOpen}, TargetKinds: []string{"url", string(app.TargetKindPublicNamedTarget)}, RequireTarget: true, TargetPolicy: RouteTargetRouteOrWorkflowPublicHTTPS,
		}),
		leaf(string(app.CapabilityBrowserPageRead), "browser", "Read and return bounded content from one explicit URL or named public page through managed headless Chromium.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{"url", string(app.TargetKindPublicNamedTarget)}, RequireQuery: true, RequireTarget: true, TargetPolicy: RouteTargetRouteOrWorkflowPublicHTTPS,
		}),
		leafRevision(string(app.CapabilityBrowserInteraction), "browser", "Inspect a managed Chromium page and perform up to three verified clicks for one frozen interaction goal.", app.BrowserWorkflowRevision3, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationInteract}, TargetKinds: []string{"url", string(app.TargetKindBrowserCurrentTab), string(app.TargetKindPublicNamedTarget)}, RequireQuery: true, RequireTarget: true, TargetPolicy: RouteTargetRouteOrWorkflowPublicHTTPS,
		}),
		leafRevision(string(app.CapabilityBrowserFormDraft), "browser", "Fill or select reversible form draft values without clicking, submitting, sending, uploading, or entering credentials.", 2, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationDraft}, TargetKinds: []string{"url", string(app.TargetKindBrowserCurrentTab), string(app.TargetKindPublicNamedTarget)}, RequireQuery: true, RequireTarget: true, TargetPolicy: RouteTargetRouteOrWorkflowPublicHTTPS,
		}),
		leafRevision(string(app.CapabilityBrowserEmail), "browser", "Capture one email from the current synchronization interval and its attachments into the local workspace, or send one new plain-text email through a freshly validated configured QQ Mail, Outlook, or Gmail browser account.", 2, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationSend, app.RouteOperationRead}, RequireQuery: true,
		}),
		branch("email", string(RootID), "Find or count mail already synchronized to this device."),
		leaf(string(app.CapabilityEmailQuery), "email", "Find, list or count synchronized emails by sender, recipient or subject keyword from stored mail headers; Runtime reads every page and counts the matches.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationSearch}, RequireQuery: true,
		}),
		branch("ai_chat", string(RootID), "Export existing ChatGPT, Claude, Gemini, or Grok conversations as original JSON into the workspace."),
		leaf("ai_chat.chatgpt", "ai_chat", "Export one existing chatgpt conversation through RevivalStack and save original JSON into workspace. Do not send prompts or generate summaries.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{"url"}, RequireTarget: true}),
		leaf("ai_chat.claude", "ai_chat", "Export one existing claude conversation through RevivalStack and save original JSON into workspace. Do not send prompts or generate summaries.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{"url"}, RequireTarget: true}),
		leaf("ai_chat.gemini", "ai_chat", "Export one existing gemini conversation through RevivalStack and save original JSON into workspace. Do not send prompts or generate summaries.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{"url"}, RequireTarget: true}),
		leaf("ai_chat.grok", "ai_chat", "Export one existing grok conversation through RevivalStack and save original JSON into workspace. Do not send prompts or generate summaries.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{"url"}, RequireTarget: true}),
		branch("document", string(RootID), "Read one or several, or edit one, explicitly identified governed documents."),
		leafRevision(string(app.CapabilityDocumentRead), "document", "Read one explicitly identified governed file, including an attached image, photo, or screenshot, through its structure and task-scoped ranges, with explicit coverage and optional OCR; several identified files (up to eight) are read one after another.", 12, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{"workspace_path"}, RequireQuery: true, RequireTarget: true, RequiredFacts: []string{"path"}, MaxTargets: 8,
		}),
		leafRevision(string(app.CapabilityDocumentEdit), "document", "Edit a copy of one explicitly identified governed document.", 7, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationEdit, app.RouteOperationTransform}, TargetKinds: []string{"workspace_path"}, RequireQuery: true, RequireTarget: true, RequiredFacts: []string{"path"},
		}),
		branch("localmind", string(RootID), "Explicitly delegate text tasks to LocalMind or manage a referenced LocalMind task."),
		leaf(string(app.CapabilityLocalMindRead), "localmind", "Explicitly delegate a non-mutating answer, reading, research, comparison, or summary task to LocalMind.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationRead}, RequireQuery: true,
		}),
		leaf(string(app.CapabilityLocalMindWrite), "localmind", "Explicitly delegate creation, update, rename, conversion, or other mutating work to LocalMind.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationEdit}, RequireQuery: true,
		}),
		leaf(string(app.CapabilityLocalMindQuery), "localmind", "Read the current state or result of one explicitly referenced or same-session recent LocalMind task.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationRead}, TargetKinds: []string{string(app.TargetKindLocalMindTask)}, RequireTarget: true,
		}),
		leaf(string(app.CapabilityLocalMindCancel), "localmind", "Request cancellation of one explicitly referenced or same-session recent LocalMind task.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationDelete}, TargetKinds: []string{string(app.TargetKindLocalMindTask)}, RequireTarget: true,
		}),
		branch("medicine", string(RootID), "Read, advise from, or edit the owner's medicine box, or answer medicine questions."),
		leaf(string(app.CapabilityMedicineBoxQuery), "medicine", "Read the owner's medicine records or give symptom-based advice using their box.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationRead, app.RouteOperationAnswer}, FactScopes: []app.RouteFactScope{app.RouteFactScopeMedicineBox}, RequireQuery: true}),
		leaf(string(app.CapabilityMedicineBoxEdit), "medicine", "Add or change one or several medicines in the owner's box, or delete one; collect unclear fields before writing.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationCreate, app.RouteOperationEdit, app.RouteOperationDelete}, RequireQuery: true}),
		leaf(string(app.CapabilityMedicineDrugInfo), "medicine", "Answer named medicine information, interactions, price, availability, recalls, and precautions; does not read private inventory.", RouteContract{Operations: []app.RouteOperation{app.RouteOperationAnswer}, RequireQuery: true}),
		branch("goal", string(RootID), "Look after the owner's long-running goals: their goal documents, daily checks and notes."),
		leaf(string(app.CapabilityGoalManage), "goal", "Create, view, edit, update or discuss one of the owner's long-running goals (a goal tracked daily, such as following stocks or news, or a plan like running 3 times a week). Not one-off reminders.", RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationCreate, app.RouteOperationRead, app.RouteOperationEdit, app.RouteOperationTransform, app.RouteOperationAnswer}, RequireQuery: true,
		}),
		branch("schedule", string(RootID), "Manage scheduled tasks through the existing Schedule Registry and timer delivery architecture."),
		leafRevision(string(app.CapabilityScheduleManage), "schedule", "Create, list, update, or cancel scheduled tasks through the registered schedule management workflow.", 3, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationCreate, app.RouteOperationRead, app.RouteOperationEdit, app.RouteOperationDelete}, RequireQuery: true,
		}),
		branch("coding", string(RootID), "Inspect and manage coding-agent tasks and sessions through configured MCP servers."),
		leafRevision(string(app.CapabilityCodingAgentManage), "coding", "Inspect or manage the owner's coding-agent tasks, sessions, machines, and transcripts through configured MCP servers. Plan approval decisions belong only to the approval inbox.", 2, RouteContract{
			Operations: []app.RouteOperation{app.RouteOperationRead, app.RouteOperationInteract}, RequireQuery: true,
		}),
	})
}

func MustDefaultCatalog() Catalog {
	catalog, err := DefaultCatalog()
	if err != nil {
		panic(err)
	}
	return catalog
}

func (c Catalog) Revision() string {
	return c.revision
}

func (c Catalog) Node(id app.CapabilityID) (Node, bool) {
	node, ok := c.nodes[id]
	return cloneNode(node), ok
}

func (c Catalog) Children(id app.CapabilityID) []Node {
	ids := c.children[id]
	children := make([]Node, 0, len(ids))
	for _, childID := range ids {
		children = append(children, cloneNode(c.nodes[childID]))
	}
	return children
}

func (c Catalog) RouteOptions() []RouteOption {
	options := make([]RouteOption, 0)
	for _, node := range c.nodes {
		if node.Kind != NodeLeaf || node.Route == nil {
			continue
		}
		path, err := c.PathTo(node.ID)
		if err != nil {
			continue
		}
		options = append(options, RouteOption{Path: path, Description: node.Description, Contract: cloneRouteContract(*node.Route)})
	}
	slices.SortFunc(options, func(left, right RouteOption) int {
		return strings.Compare(pathKey(left.Path), pathKey(right.Path))
	})
	return options
}

func (c Catalog) PathTo(id app.CapabilityID) ([]app.CapabilityID, error) {
	node, ok := c.nodes[id]
	if !ok {
		return nil, fmt.Errorf("capability %q is not registered", id)
	}
	path := []app.CapabilityID{}
	for node.ID != RootID {
		path = append(path, node.ID)
		parent, ok := c.nodes[node.ParentID]
		if !ok {
			return nil, fmt.Errorf("capability %q is not connected to root %q", id, RootID)
		}
		node = parent
	}
	slices.Reverse(path)
	return path, nil
}

func (c Catalog) ResolveLeaf(path []app.CapabilityID) (Node, error) {
	node, err := c.resolvePath(path)
	if err != nil {
		return Node{}, err
	}
	if node.Kind != NodeLeaf {
		return Node{}, fmt.Errorf("capability path ends at branch %q", node.ID)
	}
	return cloneNode(node), nil
}

func (c Catalog) ValidateDecision(decision app.RouteDecision) error {
	if decision.SchemaVersion != app.RouteDecisionSchemaVersion {
		return fmt.Errorf("unsupported route decision schema version %d", decision.SchemaVersion)
	}
	if decision.CatalogRevision != c.revision {
		return fmt.Errorf("route decision catalog revision %q does not match %q", decision.CatalogRevision, c.revision)
	}
	if decision.Confidence < 0 || decision.Confidence > 1 {
		return fmt.Errorf("route confidence %.4f is outside [0,1]", decision.Confidence)
	}
	switch decision.Status {
	case app.RouteMatched:
		leaf, err := c.ResolveLeaf(decision.CapabilityPath)
		if err != nil {
			return err
		}
		return validateMatchedSlots(leaf, decision)
	case app.RouteClarify, app.RouteBlocked:
		if len(decision.CapabilityPath) == 0 {
			return nil
		}
		_, err := c.resolvePath(decision.CapabilityPath)
		return err
	case app.RouteUnmatched:
		if len(decision.CapabilityPath) != 0 {
			return errors.New("unmatched route decision cannot contain a capability path")
		}
		if !decision.Slots.Empty() || len(decision.Facts) != 0 {
			return errors.New("unmatched route decision cannot contain semantic slots or facts")
		}
		return nil
	default:
		return fmt.Errorf("unsupported route status %q", decision.Status)
	}
}

func validateMatchedSlots(leaf Node, decision app.RouteDecision) error {
	if leaf.Route == nil {
		return fmt.Errorf("capability %q has no typed slot contract", leaf.ID)
	}
	contract := leaf.Route
	slots := decision.Slots
	if !slices.Contains(contract.Operations, slots.Operation) {
		return fmt.Errorf("operation %q is not valid for capability %q", slots.Operation, leaf.ID)
	}
	if (slots.FactScope != "" || len(contract.FactScopes) > 0) && !slices.Contains(contract.FactScopes, slots.FactScope) {
		return fmt.Errorf("fact scope %q is not valid for capability %q", slots.FactScope, leaf.ID)
	}
	if slots.Location != "" && !contract.RequireLocation {
		return fmt.Errorf("location is not valid for capability %q", leaf.ID)
	}
	if slots.TargetKind != "" && !slices.Contains(contract.TargetKinds, slots.TargetKind) {
		return fmt.Errorf("target kind %q is not valid for capability %q", slots.TargetKind, leaf.ID)
	}
	if contract.RequireQuery && !slices.Contains(contract.QueryOptionalOperations, slots.Operation) && strings.TrimSpace(slots.Query) == "" {
		return fmt.Errorf("capability %q requires a query", leaf.ID)
	}
	if contract.RequireLocation && strings.TrimSpace(slots.Location) == "" {
		return fmt.Errorf("capability %q requires a location", leaf.ID)
	}
	if contract.RequireTarget && (strings.TrimSpace(slots.TargetKind) == "" || strings.TrimSpace(slots.TargetRef) == "") {
		return fmt.Errorf("capability %q requires a deterministic target", leaf.ID)
	}
	if len(slots.TargetRefs) > 0 {
		if len(slots.TargetRefs) < 2 || len(slots.TargetRefs) > contract.MaxTargets {
			return fmt.Errorf("capability %q accepts at most %d grounded targets", leaf.ID, max(contract.MaxTargets, 1))
		}
		seen := map[string]bool{}
		for _, ref := range slots.TargetRefs {
			ref = strings.TrimSpace(ref)
			if ref == "" || seen[ref] {
				return fmt.Errorf("capability %q has an empty or repeated grounded target", leaf.ID)
			}
			seen[ref] = true
		}
		if strings.TrimSpace(slots.TargetRefs[0]) != strings.TrimSpace(slots.TargetRef) {
			return fmt.Errorf("capability %q target_ref must be the first grounded target", leaf.ID)
		}
	}
	for _, fact := range contract.RequiredFacts {
		if strings.TrimSpace(decision.Facts[fact]) == "" {
			return fmt.Errorf("capability %q requires deterministic fact %q", leaf.ID, fact)
		}
	}
	return nil
}

func (c Catalog) resolvePath(path []app.CapabilityID) (Node, error) {
	if len(path) == 0 {
		return Node{}, errors.New("capability path is empty")
	}
	parentID := RootID
	for index, id := range path {
		node, ok := c.nodes[id]
		if !ok {
			return Node{}, fmt.Errorf("capability path contains unknown node %q", id)
		}
		if node.ParentID != parentID {
			return Node{}, fmt.Errorf("capability path edge %q -> %q is not registered", parentID, id)
		}
		if index < len(path)-1 && node.Kind != NodeBranch {
			return Node{}, fmt.Errorf("capability path continues after leaf %q", id)
		}
		parentID = id
	}
	return cloneNode(c.nodes[parentID]), nil
}

func validateNodeShape(node Node) error {
	if strings.TrimSpace(string(node.ID)) == "" {
		return errors.New("capability id is required")
	}
	if strings.TrimSpace(node.Description) == "" {
		return fmt.Errorf("capability %q description is required", node.ID)
	}
	switch node.Kind {
	case NodeBranch:
		if node.Workflow != nil || node.Route != nil {
			return fmt.Errorf("capability branch %q cannot select a workflow", node.ID)
		}
	case NodeLeaf:
		if node.ParentID == "" {
			return fmt.Errorf("capability leaf %q requires a parent", node.ID)
		}
		if node.Workflow == nil || strings.TrimSpace(string(node.Workflow.ID)) == "" || node.Workflow.Revision < 1 {
			return fmt.Errorf("capability leaf %q requires a versioned workflow contract", node.ID)
		}
		if node.Route == nil || len(node.Route.Operations) == 0 {
			return fmt.Errorf("capability leaf %q requires a typed route contract", node.ID)
		}
		if node.Route.RequireTarget && len(node.Route.TargetKinds) == 0 {
			return fmt.Errorf("capability leaf %q requires registered target kinds", node.ID)
		}
		if node.Route.TargetPolicy != "" && node.Route.TargetPolicy != RouteTargetRouteBound && node.Route.TargetPolicy != RouteTargetRouteOrWorkflowPublicHTTPS {
			return fmt.Errorf("capability leaf %q has invalid target policy %q", node.ID, node.Route.TargetPolicy)
		}
		for _, operation := range node.Route.QueryOptionalOperations {
			if !node.Route.RequireQuery || !slices.Contains(node.Route.Operations, operation) {
				return fmt.Errorf("capability leaf %q has invalid query-optional operation %q", node.ID, operation)
			}
		}
		for operation, kinds := range node.Route.OperationSourceKinds {
			if !slices.Contains(node.Route.Operations, operation) || len(kinds) == 0 {
				return fmt.Errorf("capability leaf %q has invalid source restriction for operation %q", node.ID, operation)
			}
			seen := make(map[app.MessageSourceKind]bool, len(kinds))
			for _, kind := range kinds {
				if (kind != app.MessageSourceWeb && kind != app.MessageSourceThirdPartyDevice && kind != app.MessageSourceTimer) || seen[kind] {
					return fmt.Errorf("capability leaf %q has invalid source kind %q", node.ID, kind)
				}
				seen[kind] = true
			}
		}
	default:
		return fmt.Errorf("capability %q has invalid kind %q", node.ID, node.Kind)
	}
	return nil
}

func (c Catalog) validateConnected(id app.CapabilityID) error {
	seen := map[app.CapabilityID]bool{}
	current := id
	for current != RootID {
		if seen[current] {
			return fmt.Errorf("capability catalog contains a cycle at %q", current)
		}
		seen[current] = true
		node, ok := c.nodes[current]
		if !ok || node.ParentID == "" {
			return fmt.Errorf("capability %q is not connected to root %q", id, RootID)
		}
		current = node.ParentID
	}
	return nil
}

func cloneNode(node Node) Node {
	if node.Workflow != nil {
		workflow := *node.Workflow
		node.Workflow = &workflow
	}
	if node.Route != nil {
		route := cloneRouteContract(*node.Route)
		node.Route = &route
	}
	return node
}

func cloneRouteContract(route RouteContract) RouteContract {
	route.Operations = append([]app.RouteOperation(nil), route.Operations...)
	if route.OperationSourceKinds != nil {
		kinds := make(map[app.RouteOperation][]app.MessageSourceKind, len(route.OperationSourceKinds))
		for operation, sources := range route.OperationSourceKinds {
			kinds[operation] = append([]app.MessageSourceKind(nil), sources...)
		}
		route.OperationSourceKinds = kinds
	}
	route.FactScopes = append([]app.RouteFactScope(nil), route.FactScopes...)
	route.TargetKinds = append([]string(nil), route.TargetKinds...)
	route.QueryOptionalOperations = append([]app.RouteOperation(nil), route.QueryOptionalOperations...)
	route.RequiredFacts = append([]string(nil), route.RequiredFacts...)
	return route
}

func pathKey(path []app.CapabilityID) string {
	parts := make([]string, len(path))
	for index, id := range path {
		parts[index] = string(id)
	}
	return strings.Join(parts, "/")
}
