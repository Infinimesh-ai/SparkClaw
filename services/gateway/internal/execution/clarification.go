package execution

import (
	"errors"
	"time"
)

// clarificationClaim is a retired claim ledger entry. Control files still
// carry the map until the ledger migration drops it.
type clarificationClaim struct {
	ScopeDigest        string    `json:"scope_digest"`
	ClarificationID    string    `json:"clarification_id"`
	SuccessorRequestID string    `json:"successor_request_id"`
	OptionNumber       int       `json:"option_number"`
	RecordDigest       string    `json:"record_digest"`
	ExpiresAt          time.Time `json:"expires_at"`
	CreatedAt          time.Time `json:"created_at"`
}

func (s *Service) validateClarificationClaims() error {
	if s.control.ClarificationClaims == nil || len(s.control.ClarificationClaims)+len(s.control.Fences)+len(s.control.WorkbenchFences) > MaxFences {
		return errors.New("invalid clarification control ledger")
	}
	for key, c := range s.control.ClarificationClaims {
		if !digestPattern.MatchString(c.ScopeDigest) || !identityPattern.MatchString(c.ClarificationID) || key != Digest([]byte(c.ScopeDigest+"\x00"+c.ClarificationID)) || !UUID(c.SuccessorRequestID) || c.OptionNumber < 1 || c.OptionNumber > 2 || !digestPattern.MatchString(c.RecordDigest) || c.CreatedAt.IsZero() || c.ExpiresAt.IsZero() || !c.ExpiresAt.After(c.CreatedAt) {
			return errors.New("invalid clarification claim")
		}
	}
	return nil
}
