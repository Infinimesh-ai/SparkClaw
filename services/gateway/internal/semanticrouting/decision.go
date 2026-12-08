package semanticrouting

import (
	"errors"
	"fmt"
)

// Verdict is the runtime reading of one routing decision.
type Verdict string

const (
	VerdictClear     Verdict = "clear"
	VerdictAmbiguous Verdict = "ambiguous"
	VerdictLow       Verdict = "low"
	VerdictBlocked   Verdict = "blocked"
)

// ModelDecision is the closed set of answers the routing model may give.
type ModelDecision string

const (
	ModelDecisionRoute   ModelDecision = "route"
	ModelDecisionClarify ModelDecision = "clarify"
	ModelDecisionNoRoute ModelDecision = "no_route"
)

// Reason codes produced by the routing decision. Owner-facing replies are
// keyed by these codes, so they are part of the contract.
const (
	ReasonModelRoute       = "model_route"
	ReasonModelClarify     = "top_candidates_compete"
	ReasonModelNoRoute     = "model_no_route"
	ReasonModelUnavailable = "model_unavailable"
)

// Decision carries the candidates a verdict refers to. A clear verdict names
// exactly one candidate, an ambiguous verdict names the two the model could
// not decide between, and low or blocked verdicts name none. Candidates only
// ever come from the eligible set; the model never authors a route.
type Decision struct {
	Verdict    Verdict
	Candidates []Candidate
	ReasonCode string
}

// Unavailable is the decision used when the routing model cannot be asked
// or returns no usable answer. There is no fallback channel.
func Unavailable() Decision {
	return Decision{Verdict: VerdictBlocked, ReasonCode: ReasonModelUnavailable}
}

// DecideFromModel maps the model's answer onto the eligible candidates. Any
// candidate outside the eligible set, a repeated candidate, or a wrong count
// rejects the whole answer.
func DecideFromModel(eligible []Candidate, decision ModelDecision, candidateIDs []string) (Decision, error) {
	byID := make(map[string]Candidate, len(eligible))
	for _, candidate := range eligible {
		byID[candidate.ID] = candidate
	}
	pick := func(want int) ([]Candidate, error) {
		if len(candidateIDs) != want {
			return nil, fmt.Errorf("routing decision %q names %d candidates, want %d", decision, len(candidateIDs), want)
		}
		out := make([]Candidate, 0, want)
		seen := make(map[string]bool, want)
		for _, id := range candidateIDs {
			candidate, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("routing decision names ineligible candidate %q", id)
			}
			if seen[id] {
				return nil, fmt.Errorf("routing decision repeats candidate %q", id)
			}
			seen[id] = true
			out = append(out, cloneCandidate(candidate))
		}
		return out, nil
	}
	switch decision {
	case ModelDecisionRoute:
		candidates, err := pick(1)
		if err != nil {
			return Decision{}, err
		}
		return Decision{Verdict: VerdictClear, Candidates: candidates, ReasonCode: ReasonModelRoute}, nil
	case ModelDecisionClarify:
		candidates, err := pick(2)
		if err != nil {
			return Decision{}, err
		}
		return Decision{Verdict: VerdictAmbiguous, Candidates: candidates, ReasonCode: ReasonModelClarify}, nil
	case ModelDecisionNoRoute:
		if len(candidateIDs) != 0 {
			return Decision{}, errors.New("routing decision no_route names candidates")
		}
		return Decision{Verdict: VerdictLow, ReasonCode: ReasonModelNoRoute}, nil
	default:
		return Decision{}, fmt.Errorf("unsupported routing decision %q", decision)
	}
}
