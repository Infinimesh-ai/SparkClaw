package store

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func cloneMap[T any](in map[string]T) map[string]T {
	out := map[string]T{}
	for key, value := range in {
		out[key] = value
	}
	return out
}

func filterAuditEvents(events []app.AuditEvent, sessionID string) []app.AuditEvent {
	out := events[:0]
	for _, event := range events {
		if event.SessionID != sessionID {
			out = append(out, event)
		}
	}
	return out
}

func filterEvents(events []app.Event, sessionID string) []app.Event {
	out := events[:0]
	for _, event := range events {
		if event.SessionID != sessionID {
			out = append(out, event)
		}
	}
	return out
}

func ensureMap[T any](in map[string]T) map[string]T {
	if in == nil {
		return map[string]T{}
	}
	return in
}
