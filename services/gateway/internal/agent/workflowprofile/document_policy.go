package workflowprofile

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// Document format policies: what the stage loop does differently per
// document format. The core looks a policy up by the run's route or by a
// tool result and calls its optional parts; the documents domain supplies
// the policies of the canonical formats.

// DocumentPolicyHost is the part of the agent Runtime a document format
// policy uses. The agent Runtime implements it; a policy never holds the
// concrete Runtime.
type DocumentPolicyHost interface {
	// Store reads run records.
	Store() StageStore
	// Tools is the tool hub the run executes against.
	Tools() StageTools
	// Audit records one audit event.
	Audit(ctx context.Context, event app.AuditEvent)
	// ExecuteTool runs one tool outside a workflow stage and returns its
	// output.
	ExecuteTool(ctx context.Context, name string, args map[string]any, sessionID, runID string) (any, error)
	// PreflightDocumentPath resolves a requested document path inside the
	// workspace root and returns its workspace reference and format.
	PreflightDocumentPath(workspaceRoot, requestedPath string, edit bool) (inputRef, format string, err error)
	// WorkflowEvidenceSource is the persisted tool call that holds the
	// evidence of a source node of the run, with its source reference.
	WorkflowEvidenceSource(ctx context.Context, run app.AgentRun, sourceNodeID app.WorkflowNodeID) (app.ToolCall, string, error)
	// ReadArchivedToolObservation reads the archived output of a tool call
	// and its archived size.
	ReadArchivedToolObservation(ctx context.Context, run app.AgentRun, call app.ToolCall) (any, int, error)
	// SliceStructuredDocumentEvidence is the generic structured evidence
	// slice of a document read result.
	SliceStructuredDocumentEvidence(output map[string]any, maxBytes int) string
}

// DocumentRouteGrounding is a format's verdict on a routed document request.
type DocumentRouteGrounding struct {
	Status app.RouteStatus
	Reason string
}

// OrderedDocumentDecisionRule is one operation-decision prompt rule; rules
// render in Order across all formats.
type OrderedDocumentDecisionRule struct {
	Order int
	Text  string
}

// CanonicalDocumentKey is the registry key of a format or operation name.
func CanonicalDocumentKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// DocumentReadCoverage is the read coverage a format reports for a read
// result.
type DocumentReadCoverage struct {
	Applies            bool
	ReadComplete       bool
	CoverageStatus     string
	TotalPages         int
	MissingPageIndexes []int
	PageStatusCounts   map[string]int
}

func (coverage DocumentReadCoverage) Attributes() map[string]string {
	if !coverage.Applies {
		return nil
	}
	attributes := map[string]string{
		"read_complete":   strconv.FormatBool(coverage.ReadComplete),
		"coverage_status": coverage.CoverageStatus,
		"total_pages":     strconv.Itoa(coverage.TotalPages),
	}
	if raw, err := json.Marshal(coverage.MissingPageIndexes); err == nil {
		attributes["missing_page_indexes"] = string(raw)
	}
	if raw, err := json.Marshal(coverage.PageStatusCounts); err == nil {
		attributes["page_status_counts"] = string(raw)
	}
	return attributes
}

func (coverage DocumentReadCoverage) Manifest() string {
	if !coverage.Applies {
		return ""
	}
	parts := []string{
		"read_complete=" + strconv.FormatBool(coverage.ReadComplete),
		"coverage_status=" + coverage.CoverageStatus,
		"total_pages=" + strconv.Itoa(coverage.TotalPages),
		fmt.Sprintf("missing_page_indexes=%v", coverage.MissingPageIndexes),
	}
	keys := make([]string, 0, len(coverage.PageStatusCounts))
	for key := range coverage.PageStatusCounts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	counts := make([]string, 0, len(keys))
	for _, key := range keys {
		counts = append(counts, fmt.Sprintf("%s:%d", key, coverage.PageStatusCounts[key]))
	}
	parts = append(parts, "page_status_counts={"+strings.Join(counts, ",")+"}")
	return strings.Join(parts, " ")
}

// DocumentOperationPolicy is what one executable operation of a format adds
// to the stage loop: the arguments Runtime binds from evidence and the
// evidence checks before execution and after approval.
type DocumentOperationPolicy struct {
	RuntimeBoundArguments  []string
	ModelRequiredArguments []string
	BindArguments          func(context.Context, DocumentPolicyHost, app.AgentRun, map[string]any) (map[string]any, error)
	ValidateEvidence       func(context.Context, DocumentPolicyHost, app.AgentRun, string, map[string]any) error
	RevalidateApproved     func(context.Context, DocumentPolicyHost, app.ToolCall) error
	// CheckSemanticOutput returns the deterministic error codes of a
	// model-generated action; none admits it.
	CheckSemanticOutput func(app.AgentRun, map[string]any) []string
	// NormalizeSemanticOutput drops the non-mutating items of a
	// model-generated action and reports its invalid items.
	NormalizeSemanticOutput func(map[string]any) DocumentSemanticNormalization
}

// DocumentSemanticNormalization is a model-generated action after semantic
// normalization. Codes and ItemIndexes report invalid items; no codes
// admits the action. InputItems and EffectiveItems count its mutation items
// before and after normalization.
type DocumentSemanticNormalization struct {
	Args                       map[string]any
	Codes                      []string
	ItemIndexes                []int
	InputItems, EffectiveItems int
}

// DocumentFormatPolicy is the policy of one document format. Every function
// is optional.
type DocumentFormatPolicy struct {
	Format           string
	RouteOperations  []app.RouteOperation
	GroundRoute      func(string, app.RouteOperation, map[string]string) DocumentRouteGrounding
	ScopeDirectory   func(app.RouteDecision, []app.ToolDirectoryEntry) []app.ToolDirectoryEntry
	DecisionEvidence func(context.Context, DocumentPolicyHost, app.AgentRun, app.WorkflowNode, []app.ToolDirectoryEntry, int) (string, error)
	// SliceWorkflowEvidence slices one evidence source of a run's stage;
	// handled false leaves the source to the generic slicer.
	SliceWorkflowEvidence   func(run app.AgentRun, tool string, output any, mode EvidenceSliceMode, maxBytes int, ownerRequest string) (text string, handled bool, err error)
	ValidateEvidenceSlice   func(string) error
	ProjectEvidenceAudit    func(string) map[string]any
	MaterializeSchemas      func([]app.ToolDefinition, app.DirectoryView, []app.ToolDirectoryEntryID) []app.ToolDefinition
	ProjectReadCoverage     func(app.ToolCall, map[string]any) DocumentReadCoverage
	SliceStructuredEvidence func(map[string]any, int, string) string
	BuildReadEvidence       func(map[string]any, string, int) []ToolEvidence
	DecisionRules           []OrderedDocumentDecisionRule
	Operations              map[string]DocumentOperationPolicy
}

// DocumentFormatPolicyRegistry holds the format policies by canonical
// format, in registration order.
type DocumentFormatPolicyRegistry struct {
	formats map[string]DocumentFormatPolicy
	order   []string
	common  []OrderedDocumentDecisionRule
}

// NewDocumentFormatPolicyRegistry registers policies; common are the
// decision rules shared by every format.
func NewDocumentFormatPolicyRegistry(common []OrderedDocumentDecisionRule, policies ...DocumentFormatPolicy) DocumentFormatPolicyRegistry {
	registry := DocumentFormatPolicyRegistry{formats: make(map[string]DocumentFormatPolicy, len(policies)), common: common}
	for _, policy := range policies {
		format := CanonicalDocumentKey(policy.Format)
		if format == "" {
			panic("agent: document format policy has an empty format")
		}
		if _, exists := registry.formats[format]; exists {
			panic(fmt.Sprintf("agent: duplicate document format policy %q", format))
		}
		policy.Format = format
		operations := make(map[string]DocumentOperationPolicy, len(policy.Operations))
		for operation, operationPolicy := range policy.Operations {
			operation = CanonicalDocumentKey(operation)
			if operation == "" {
				panic(fmt.Sprintf("agent: %s document policy has an empty operation", format))
			}
			if _, exists := operations[operation]; exists {
				panic(fmt.Sprintf("agent: duplicate document operation policy %s:%s", format, operation))
			}
			operations[operation] = operationPolicy
		}
		policy.Operations = operations
		registry.formats[format] = policy
		registry.order = append(registry.order, format)
	}
	return registry
}

// NewRegisteredDocumentFormatPolicyRegistry registers policies and checks
// them against the canonical document format catalog.
func NewRegisteredDocumentFormatPolicyRegistry(common []OrderedDocumentDecisionRule, policies ...DocumentFormatPolicy) DocumentFormatPolicyRegistry {
	registry := NewDocumentFormatPolicyRegistry(common, policies...)
	specs := app.DocumentFormatOperationSpecs()
	canonicalFormats := make(map[string]bool, len(specs)+1)
	for _, spec := range specs {
		canonicalFormats[spec.Format] = true
		policy, ok := registry.formats[spec.Format]
		if !ok {
			panic(fmt.Sprintf("agent: canonical document policy %q is missing", spec.Format))
		}
		for _, operation := range spec.Operations {
			if _, ok := policy.Operations[operation.Name]; !ok {
				panic(fmt.Sprintf("agent: canonical document operation policy %s:%s is missing", spec.Format, operation.Name))
			}
		}
		for operation := range policy.Operations {
			if _, ok := app.DocumentOperationFor(spec.Format, operation); !ok {
				panic(fmt.Sprintf("agent: document operation policy %s:%s is absent from the canonical catalog", spec.Format, operation))
			}
		}
	}
	image, ok := registry.formats[app.DocumentFormatImage]
	if !ok || len(image.Operations) != 0 {
		panic("agent: image routing policy must exist without executable document operations")
	}
	canonicalFormats[app.DocumentFormatImage] = true
	for format := range registry.formats {
		if !canonicalFormats[format] {
			panic(fmt.Sprintf("agent: document policy %q is absent from the canonical catalog", format))
		}
	}
	return registry
}

func (r DocumentFormatPolicyRegistry) Format(format string) (DocumentFormatPolicy, bool) {
	policy, ok := r.formats[CanonicalDocumentKey(format)]
	return policy, ok
}

func (r DocumentFormatPolicyRegistry) Operation(format, operation string) (DocumentOperationPolicy, bool) {
	formatPolicy, ok := r.Format(format)
	if !ok {
		return DocumentOperationPolicy{}, false
	}
	policy, ok := formatPolicy.Operations[CanonicalDocumentKey(operation)]
	return policy, ok
}

func (r DocumentFormatPolicyRegistry) AllowsRouteOperation(format string, operation app.RouteOperation) bool {
	policy, ok := r.Format(format)
	return ok && slices.Contains(policy.RouteOperations, operation)
}

func (r DocumentFormatPolicyRegistry) PolicyForRoute(route app.RouteDecision) (DocumentFormatPolicy, bool) {
	format := FirstNonEmptyString(route.Facts["document_format"], route.Slots.Format)
	return r.Format(format)
}

func (r DocumentFormatPolicyRegistry) PolicyForResult(call app.ToolCall, output map[string]any) (DocumentFormatPolicy, bool) {
	document, _ := AnyMap(output["document"])
	format := CanonicalDocumentKey(FirstNonEmptyString(document["format"], output["kind"]))
	if policy, ok := r.Format(format); ok {
		return policy, true
	}
	if call.Tool == toolspec.PDFExtractText {
		return r.Format(app.DocumentFormatPDF)
	}
	return DocumentFormatPolicy{}, false
}

// DecisionRules are the common and per-format decision rules in prompt
// order.
func (r DocumentFormatPolicyRegistry) DecisionRules() []string {
	rules := append([]OrderedDocumentDecisionRule(nil), r.common...)
	for _, format := range r.order {
		rules = append(rules, r.formats[format].DecisionRules...)
	}
	sort.SliceStable(rules, func(left, right int) bool { return rules[left].Order < rules[right].Order })
	out := make([]string, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.Text)
	}
	return out
}
