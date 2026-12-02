package gateway

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// linkSessionSearch finds the calling device's own conversations whose
// title or message content contains the query (case-insensitive). Results
// are newest first: one per matching message, plus a title-only entry for
// a conversation whose title matches and none of whose messages do.
func (s *Server) linkSessionSearch(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.SessionSearchParams](req)
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(p.Query)
	if n := utf8.RuneCountInString(query); n == 0 || n > contract.SessionSearchQueryMaxRunes {
		return nil, link.Errorf(contract.CodeInvalidRequest, "query must hold 1 to %d characters", contract.SessionSearchQueryMaxRunes)
	}
	limit := p.Limit
	if limit <= 0 {
		limit = contract.SessionSearchDefaultLimit
	}
	if limit > contract.SessionSearchMaxLimit {
		limit = contract.SessionSearchMaxLimit
	}
	if req.Principal.DeviceID == "" || req.Principal.DeviceID == "*" {
		return nil, link.Errorf(contract.CodeUnauthorized, "a device identity is required")
	}
	found, err := s.store.SearchConversations(ctx, req.Principal.OwnerID, req.Principal.DeviceID, query, limit)
	if err != nil {
		return nil, linkStoreError(err)
	}
	type candidate struct {
		at      time.Time
		session app.Session
		message *app.Message
	}
	withMessage := map[string]bool{}
	candidates := make([]candidate, 0, len(found.Messages)+len(found.Titles))
	for i := range found.Messages {
		hit := found.Messages[i]
		withMessage[hit.Session.ID] = true
		candidates = append(candidates, candidate{at: hit.Message.CreatedAt, session: hit.Session, message: &hit.Message})
	}
	for _, session := range found.Titles {
		if !withMessage[session.ID] {
			candidates = append(candidates, candidate{at: session.UpdatedAt, session: session})
		}
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return b.at.Compare(a.at) })
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := contract.SessionSearchResult{Results: make([]contract.SessionSearchHit, 0, len(candidates))}
	goals := s.goalSessionIndex(ctx, req.Principal.OwnerID)
	for _, c := range candidates {
		header := linkHeader(c.session, s.link.runs.running(c.session.ID))
		header.GoalID = goals[c.session.ID]
		if header.GoalID != "" && req.Principal.Class == contract.ClassDesktop {
			continue
		}
		if req.Principal.Class == contract.ClassWatch {
			header.Preview = trimForWatch(header.Preview, 120)
		}
		hit := contract.SessionSearchHit{Session: header}
		if c.message != nil {
			m := projectMessage(req.Principal.Class, linkMessage(*c.message))
			hit.Message = &m
			hit.Snippet = linkSearchSnippet(c.message.Content, query, contract.SessionSearchSnippetRunes)
		} else {
			hit.Snippet = linkSearchSnippet(c.session.Title, query, contract.SessionSearchSnippetRunes)
		}
		out.Results = append(out.Results, hit)
	}
	return out, nil
}

// linkSearchSnippet returns about width runes of text around the first
// case-insensitive occurrence of query, whitespace collapsed, with "…"
// where the text was cut.
func linkSearchSnippet(text, query string, width int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) <= width {
		return collapsed
	}
	needle := lowerRunes([]rune(strings.Join(strings.Fields(query), " ")))
	at := runeIndex(lowerRunes(runes), needle)
	if at < 0 {
		at = 0
	}
	lead := (width - len(needle)) / 2
	if lead < 0 {
		lead = 0
	}
	start := at - lead
	if start > len(runes)-width {
		start = len(runes) - width
	}
	if start < 0 {
		start = 0
	}
	end := start + width
	snippet := strings.TrimSpace(string(runes[start:end]))
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet += "…"
	}
	return snippet
}

func lowerRunes(r []rune) []rune {
	out := make([]rune, len(r))
	for i, c := range r {
		out[i] = unicode.ToLower(c)
	}
	return out
}

func runeIndex(haystack, needle []rune) int {
	if len(needle) == 0 {
		return 0
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if slices.Equal(haystack[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}
