package semanticrouting

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
)

var variantKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

type RouteTemplate struct {
	Operation app.RouteOperation `json:"operation"`
	FactScope app.RouteFactScope `json:"fact_scope,omitempty"`
}

type ClarifyLabel struct {
	ZH string `json:"zh-CN"`
	EN string `json:"en"`
}

func (label ClarifyLabel) Valid() bool {
	for _, value := range []string{label.ZH, label.EN} {
		if strings.TrimSpace(value) == "" || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 160 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

// Boundary names one neighbouring candidate this variant is easily confused
// with and states, in one sentence, which requests belong to that neighbour
// instead. Boundaries are the only place a variant may name another candidate:
// Compile rejects unknown or one-sided references, so renaming or removing a
// candidate cannot leave a stale rule behind in free text.
type Boundary struct {
	To   string `json:"to"`
	Rule string `json:"rule"`
}

type IntentVariant struct {
	ClarifyLabel    ClarifyLabel            `json:"clarify_label"`
	Key             string                  `json:"key"`
	Route           RouteTemplate           `json:"route"`
	EmbedTexts      []string                `json:"embed_texts"`
	TreeDescription string                  `json:"tree_description"`
	HardNegatives   []string                `json:"hard_negatives,omitempty"`
	Boundaries      []Boundary              `json:"boundaries,omitempty"`
	SourceKinds     []app.MessageSourceKind `json:"source_kinds,omitempty"`
}

type WorkflowSemantics struct {
	Variants []IntentVariant `json:"variants"`
}

type Registration struct {
	Capability app.CapabilityID
	Workflow   app.WorkflowContractRef
	Semantics  WorkflowSemantics
}

type Candidate struct {
	ClarifyLabel    ClarifyLabel            `json:"clarify_label"`
	ID              string                  `json:"candidate_id"`
	Key             string                  `json:"key"`
	Capability      app.CapabilityID        `json:"capability"`
	CapabilityPath  []app.CapabilityID      `json:"capability_path"`
	Workflow        app.WorkflowContractRef `json:"workflow"`
	Route           RouteTemplate           `json:"route"`
	LeafDescription string                  `json:"leaf_description"`
	EmbedTexts      []string                `json:"embed_texts"`
	TreeDescription string                  `json:"tree_description"`
	HardNegatives   []string                `json:"hard_negatives,omitempty"`
	Boundaries      []Boundary              `json:"boundaries,omitempty"`
	SourceKinds     []app.MessageSourceKind `json:"source_kinds,omitempty"`
}

func (c Candidate) SupportsSource(kind app.MessageSourceKind) bool {
	return len(c.SourceKinds) == 0 || slices.Contains(c.SourceKinds, kind)
}

type Graph struct {
	revision        string
	catalogRevision string
	candidates      []Candidate
	byID            map[string]Candidate
}

func Compile(catalog capability.Catalog, registrations []Registration) (*Graph, error) {
	candidates := make([]Candidate, 0)
	seenCapabilities := make(map[app.CapabilityID]bool, len(registrations))
	seenIDs := make(map[string]bool)
	for _, registration := range registrations {
		if registration.Capability == "" || registration.Workflow.ID == "" || registration.Workflow.Revision < 1 {
			return nil, errors.New("semantic routing registration is incomplete")
		}
		if seenCapabilities[registration.Capability] {
			return nil, fmt.Errorf("semantic routing capability %q is registered more than once", registration.Capability)
		}
		seenCapabilities[registration.Capability] = true
		node, ok := catalog.Node(registration.Capability)
		if !ok || node.Kind != capability.NodeLeaf || node.Route == nil || node.Workflow == nil {
			return nil, fmt.Errorf("semantic routing capability %q is not a registered Catalog leaf", registration.Capability)
		}
		if *node.Workflow != registration.Workflow {
			return nil, fmt.Errorf("semantic routing capability %q workflow contract does not match the Catalog", registration.Capability)
		}
		if len(registration.Semantics.Variants) == 0 {
			return nil, fmt.Errorf("semantic routing capability %q has no variants", registration.Capability)
		}
		path, err := catalog.PathTo(registration.Capability)
		if err != nil {
			return nil, err
		}
		for _, variant := range registration.Semantics.Variants {
			candidate, err := compileCandidate(node, path, registration, variant)
			if err != nil {
				return nil, err
			}
			if seenIDs[candidate.ID] {
				return nil, fmt.Errorf("semantic routing candidate %q is registered more than once", candidate.ID)
			}
			seenIDs[candidate.ID] = true
			candidates = append(candidates, candidate)
		}
	}
	if len(candidates) == 0 {
		return nil, errors.New("semantic routing graph has no candidates")
	}
	if err := validateBoundaries(candidates, seenCapabilities); err != nil {
		return nil, err
	}
	slices.SortFunc(candidates, func(left, right Candidate) int { return strings.Compare(left.ID, right.ID) })
	payload, err := json.Marshal(struct {
		CatalogRevision string      `json:"catalog_revision"`
		Candidates      []Candidate `json:"candidates"`
	}{CatalogRevision: catalog.Revision(), Candidates: candidates})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	revision := catalog.Revision() + "." + hex.EncodeToString(digest[:8])
	byID := make(map[string]Candidate, len(candidates))
	for _, candidate := range candidates {
		byID[candidate.ID] = cloneCandidate(candidate)
	}
	return &Graph{revision: revision, catalogRevision: catalog.Revision(), candidates: candidates, byID: byID}, nil
}

func compileCandidate(node capability.Node, path []app.CapabilityID, registration Registration, variant IntentVariant) (Candidate, error) {
	if !variant.ClarifyLabel.Valid() {
		return Candidate{}, fmt.Errorf("semantic routing capability %q requires bounded Chinese and English clarification labels", registration.Capability)
	}
	variant.Key = strings.TrimSpace(variant.Key)
	if !variantKeyPattern.MatchString(variant.Key) {
		return Candidate{}, fmt.Errorf("semantic routing capability %q has invalid variant key %q", registration.Capability, variant.Key)
	}
	if !slices.Contains(node.Route.Operations, variant.Route.Operation) {
		return Candidate{}, fmt.Errorf("semantic routing candidate %q#%s uses operation %q outside its Catalog contract", registration.Capability, variant.Key, variant.Route.Operation)
	}
	if variant.Route.FactScope != "" && !slices.Contains(node.Route.FactScopes, variant.Route.FactScope) {
		return Candidate{}, fmt.Errorf("semantic routing candidate %q#%s uses fact scope %q outside its Catalog contract", registration.Capability, variant.Key, variant.Route.FactScope)
	}
	if len(node.Route.FactScopes) != 0 && variant.Route.FactScope == "" {
		return Candidate{}, fmt.Errorf("semantic routing candidate %q#%s omits its required fact scope", registration.Capability, variant.Key)
	}
	variant.EmbedTexts = cleanUniqueText(variant.EmbedTexts)
	variant.HardNegatives = cleanUniqueText(variant.HardNegatives)
	variant.TreeDescription = strings.TrimSpace(variant.TreeDescription)
	if len(variant.EmbedTexts) == 0 || variant.TreeDescription == "" {
		return Candidate{}, fmt.Errorf("semantic routing candidate %q#%s requires embedding texts and a Tree description", registration.Capability, variant.Key)
	}
	boundaries := make([]Boundary, 0, len(variant.Boundaries))
	for _, boundary := range variant.Boundaries {
		boundary.To, boundary.Rule = strings.TrimSpace(boundary.To), strings.TrimSpace(boundary.Rule)
		if boundary.To == "" || boundary.Rule == "" || !utf8.ValidString(boundary.Rule) || utf8.RuneCountInString(boundary.Rule) > MaxBoundaryRuleRunes || strings.IndexFunc(boundary.Rule, unicode.IsControl) >= 0 {
			return Candidate{}, fmt.Errorf("semantic routing candidate %q#%s has an incomplete or unbounded boundary", registration.Capability, variant.Key)
		}
		boundaries = append(boundaries, boundary)
	}
	for _, kind := range variant.SourceKinds {
		switch kind {
		case app.MessageSourceWeb, app.MessageSourceThirdPartyDevice, app.MessageSourceTimer:
		default:
			return Candidate{}, fmt.Errorf("semantic routing candidate %q#%s has unsupported source kind %q", registration.Capability, variant.Key, kind)
		}
	}
	return Candidate{
		ID: string(registration.Capability) + "#" + variant.Key, Key: variant.Key,
		Capability: registration.Capability, CapabilityPath: append([]app.CapabilityID(nil), path...), Workflow: registration.Workflow,
		Route: variant.Route, LeafDescription: node.Description, ClarifyLabel: variant.ClarifyLabel,
		EmbedTexts: variant.EmbedTexts, TreeDescription: variant.TreeDescription,
		HardNegatives: variant.HardNegatives, Boundaries: boundaries, SourceKinds: append([]app.MessageSourceKind(nil), variant.SourceKinds...),
	}, nil
}

func (g *Graph) Revision() string { return g.revision }

func (g *Graph) CatalogRevision() string { return g.catalogRevision }

func (g *Graph) Candidates() []Candidate {
	out := make([]Candidate, 0, len(g.candidates))
	for _, candidate := range g.candidates {
		out = append(out, cloneCandidate(candidate))
	}
	return out
}

func (g *Graph) EligibleCandidates(kind app.MessageSourceKind) []Candidate {
	out := make([]Candidate, 0, len(g.candidates))
	for _, candidate := range g.candidates {
		if candidate.SupportsSource(kind) {
			out = append(out, cloneCandidate(candidate))
		}
	}
	return out
}

func (g *Graph) Candidate(id string) (Candidate, bool) {
	candidate, ok := g.byID[id]
	return cloneCandidate(candidate), ok
}

func cleanUniqueText(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		key := strings.ToLower(strings.Join(strings.Fields(value), " "))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	return out
}

func cloneCandidate(candidate Candidate) Candidate {
	candidate.CapabilityPath = append([]app.CapabilityID(nil), candidate.CapabilityPath...)
	candidate.EmbedTexts = append([]string(nil), candidate.EmbedTexts...)
	candidate.HardNegatives = append([]string(nil), candidate.HardNegatives...)
	candidate.Boundaries = append([]Boundary(nil), candidate.Boundaries...)
	candidate.SourceKinds = append([]app.MessageSourceKind(nil), candidate.SourceKinds...)
	return candidate
}

// MaxBoundaryRuleRunes bounds one boundary rule so the Tree prompt stays a
// list of short distinctions rather than a second description.
const MaxBoundaryRuleRunes = 240

// validateBoundaries checks the cross-candidate references after every
// candidate is compiled. A boundary must name another registered candidate,
// at most once, and the neighbour must name this candidate back, so every
// confusion pair is described from both sides. Free-text descriptions may
// not name registered capabilities; such rules belong in boundaries.
func validateBoundaries(candidates []Candidate, capabilities map[app.CapabilityID]bool) error {
	ids := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		ids[candidate.ID] = true
	}
	edges := make(map[[2]string]bool)
	for _, candidate := range candidates {
		seen := make(map[string]bool, len(candidate.Boundaries))
		for _, boundary := range candidate.Boundaries {
			if boundary.To == candidate.ID {
				return fmt.Errorf("semantic routing candidate %q names itself as a boundary", candidate.ID)
			}
			if !ids[boundary.To] {
				return fmt.Errorf("semantic routing candidate %q names unknown boundary candidate %q", candidate.ID, boundary.To)
			}
			if seen[boundary.To] {
				return fmt.Errorf("semantic routing candidate %q names boundary %q more than once", candidate.ID, boundary.To)
			}
			seen[boundary.To] = true
			edges[[2]string{candidate.ID, boundary.To}] = true
		}
		for capability := range capabilities {
			if strings.Contains(candidate.TreeDescription, string(capability)) {
				return fmt.Errorf("semantic routing candidate %q names capability %q in its Tree description; use a boundary", candidate.ID, capability)
			}
		}
	}
	for edge := range edges {
		if !edges[[2]string{edge[1], edge[0]}] {
			return fmt.Errorf("semantic routing boundary %q -> %q has no reverse boundary", edge[0], edge[1])
		}
	}
	return nil
}
