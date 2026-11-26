package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// conversationSearchQuery normalizes the arguments every backend accepts:
// a trimmed, non-empty query of bounded length and a bounded limit.
func conversationSearchQuery(query string, limit int) (string, int, error) {
	query = strings.TrimSpace(query)
	if query == "" || utf8.RuneCountInString(query) > 1000 {
		return "", 0, errors.New("search query must hold 1 to 1000 characters")
	}
	if limit <= 0 || limit > ConversationSearchMaxLimit {
		limit = ConversationSearchMaxLimit
	}
	return query, limit, nil
}

func (s *MemoryStore) SearchConversations(ctx context.Context, ownerID, deviceID, query string, limit int) (ConversationSearch, error) {
	if err := ctx.Err(); err != nil {
		return ConversationSearch{}, err
	}
	query, limit, err := conversationSearchQuery(query, limit)
	if err != nil {
		return ConversationSearch{}, storeError(ctx, OperationConversationSyncSearch, StoreErrorInvalid, err)
	}
	needle := strings.ToLower(query)
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := ConversationSearch{Titles: []app.Session{}, Messages: []ConversationMessageHit{}}
	for id, session := range s.sessions {
		if session.Hidden || session.OwnerID != ownerID || !deviceSelected(deviceID, session.OriginDeviceID) {
			continue
		}
		matched := false
		for _, message := range s.messages[id] {
			if strings.Contains(strings.ToLower(message.Content), needle) {
				matched = true
				out.Messages = append(out.Messages, ConversationMessageHit{Session: session, Message: cloneMessage(message)})
			}
		}
		if !matched && strings.Contains(strings.ToLower(session.Title), needle) {
			out.Titles = append(out.Titles, session)
		}
	}
	slices.SortFunc(out.Titles, func(a, b app.Session) int {
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortFunc(out.Messages, func(a, b ConversationMessageHit) int {
		if c := b.Message.CreatedAt.Compare(a.Message.CreatedAt); c != 0 {
			return c
		}
		switch {
		case a.Message.Seq > b.Message.Seq:
			return -1
		case a.Message.Seq < b.Message.Seq:
			return 1
		}
		return strings.Compare(a.Message.ID, b.Message.ID)
	})
	if len(out.Titles) > limit {
		out.Titles = out.Titles[:limit]
	}
	if len(out.Messages) > limit {
		out.Messages = out.Messages[:limit]
	}
	return out, nil
}

func (s *FileStore) SearchConversations(ctx context.Context, ownerID, deviceID, query string, limit int) (ConversationSearch, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationConversationSyncSearch, 1)
	if err != nil {
		return ConversationSearch{}, err
	}
	defer release()
	return s.inner.SearchConversations(ctx, ownerID, deviceID, query, limit)
}

// likeContainsPattern escapes query for LIKE/ILIKE ... ESCAPE '\' and wraps
// it so it matches as a substring.
func likeContainsPattern(query string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	return "%" + escaped + "%"
}

const searchSessionColumns = `s.id, s.owner_id, s.workspace_root, s.title, s.source, s.hidden, s.created_at, s.updated_at, s.revision, s.last_seq, s.preview, s.archived, s.origin_device_id`

const searchMessageColumns = `m.id, m.session_id, coalesce(m.run_id, ''), m.role, m.content, m.attachments, m.requested_media, m.created_at, m.clarification, m.files_unavailable, m.seq, coalesce(m.client_message_id, '')`

// sessionThenMessage scans one row holding the session columns followed by
// the sync message columns.
type sessionThenMessage struct {
	row     scanner
	session *app.Session
	seq     *int64
	client  *string
}

func (r sessionThenMessage) Scan(dest ...any) error {
	sc := r.session
	all := []any{&sc.ID, &sc.OwnerID, &sc.WorkspaceRoot, &sc.Title, &sc.Source, &sc.Hidden, &sc.CreatedAt, &sc.UpdatedAt, &sc.Revision, &sc.LastSeq, &sc.Preview, &sc.Archived, &sc.OriginDeviceID}
	all = append(all, dest...)
	all = append(all, r.seq, r.client)
	return r.row.Scan(all...)
}

func (s *PostgresStore) SearchConversations(ctx context.Context, ownerID, deviceID, query string, limit int) (ConversationSearch, error) {
	ctx, cancel := operationContext(ctx, OperationConversationSyncSearch, s.operationTimeouts)
	defer cancel()
	query, limit, err := conversationSearchQuery(query, limit)
	if err != nil {
		return ConversationSearch{}, storeError(ctx, OperationConversationSyncSearch, StoreErrorInvalid, err)
	}
	pattern := likeContainsPattern(query)
	out := ConversationSearch{Titles: []app.Session{}, Messages: []ConversationMessageHit{}}
	titles, err := s.conversationPostgres.Query(ctx, `
		SELECT `+searchSessionColumns+` FROM sessions s
		 WHERE s.owner_id = $1 AND ($2 = '*' OR s.origin_device_id = $2) AND s.hidden = false
		   AND s.title ILIKE $3 ESCAPE '\'
		   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.session_id = s.id AND m.content ILIKE $3 ESCAPE '\')
		 ORDER BY s.updated_at DESC, s.id
		 LIMIT $4`, ownerID, deviceID, pattern, limit)
	if err != nil {
		return ConversationSearch{}, classifyConversationPostgresError(OperationConversationSyncSearch, ctx, err)
	}
	for titles.Next() {
		session, err := scanSyncSession(titles)
		if err != nil {
			titles.Close()
			return ConversationSearch{}, classifyConversationPostgresError(OperationConversationSyncSearch, ctx, err)
		}
		out.Titles = append(out.Titles, session)
	}
	titles.Close()
	if err := titles.Err(); err != nil {
		return ConversationSearch{}, classifyConversationPostgresError(OperationConversationSyncSearch, ctx, err)
	}
	messages, err := s.conversationPostgres.Query(ctx, `
		SELECT `+searchSessionColumns+`, `+searchMessageColumns+`
		  FROM messages m JOIN sessions s ON s.id = m.session_id
		 WHERE s.owner_id = $1 AND ($2 = '*' OR s.origin_device_id = $2) AND s.hidden = false
		   AND m.content ILIKE $3 ESCAPE '\'
		 ORDER BY m.created_at DESC, m.seq DESC, m.id
		 LIMIT $4`, ownerID, deviceID, pattern, limit)
	if err != nil {
		return ConversationSearch{}, classifyConversationPostgresError(OperationConversationSyncSearch, ctx, err)
	}
	defer messages.Close()
	for messages.Next() {
		var hit ConversationMessageHit
		var seq int64
		var client string
		message, err := scanMessage(sessionThenMessage{row: messages, session: &hit.Session, seq: &seq, client: &client})
		if err != nil {
			return ConversationSearch{}, classifyConversationPostgresError(OperationConversationSyncSearch, ctx, err)
		}
		message.Seq = seq
		message.ClientMessageID = client
		message.CreatedAt = message.CreatedAt.UTC()
		hit.Session.CreatedAt = hit.Session.CreatedAt.UTC()
		hit.Session.UpdatedAt = hit.Session.UpdatedAt.UTC()
		hit.Message = message
		out.Messages = append(out.Messages, hit)
	}
	if err := messages.Err(); err != nil {
		return ConversationSearch{}, classifyConversationPostgresError(OperationConversationSyncSearch, ctx, err)
	}
	return out, nil
}
