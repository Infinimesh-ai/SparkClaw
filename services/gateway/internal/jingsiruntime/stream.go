package jingsiruntime

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// StreamUpdate is one piece of live output from the executor.
type StreamUpdate struct {
	// Text extends the answer. Reset first discards the text sent so far,
	// because the model started the answer again.
	Text  string
	Reset bool
	// ToolName and ToolStatus report a tool call.
	ToolName   string
	ToolStatus string
}

// Stream events live in the execution record like every other event, so a
// cursor stays valid across restarts. Text is therefore batched: an event is
// written every streamFlushInterval or streamChunkBytes, whichever is first,
// and after streamFastEvents the interval grows to streamSlowInterval. At
// most maxStreamEvents events and maxResultSummaryBytes of text (less if the
// output budget is smaller) are written. The result summary stays complete.
const (
	streamFlushInterval = 250 * time.Millisecond
	streamSlowInterval  = 2 * time.Second
	streamChunkBytes    = 2048
	streamFastEvents    = 512
	maxStreamEvents     = 1024
)

type eventStream struct {
	provider        *Provider
	executionID     string
	delta, progress bool
	limit           int

	mu       sync.Mutex
	pending  strings.Builder
	reset    bool
	sent     int
	events   int
	lastTool string
	timer    *time.Timer
	closed   bool
}

// newEventStream continues the bounds of the events already recorded, so an
// execution resumed after an approval does not get a fresh allowance. The
// caller holds the store lock.
func newEventStream(p *Provider, value *record) *eventStream {
	s := &eventStream{
		provider: p, executionID: value.ExecutionID,
		delta: value.has(CapabilityDelta), progress: value.has(CapabilityProgress),
		limit: min(value.Submit.Budget.MaxOutputBytes, maxResultSummaryBytes),
	}
	// Every step answers from the start, so text left by an earlier step or
	// by a run interrupted by a restart is discarded with the first new text.
	defer func() { s.reset = s.sent > 0 }()
	for _, event := range value.Events {
		if event.Type == "delta" || event.Type == "progress" {
			s.events++
			s.sent += len(event.Text)
		}
	}
	return s
}

func (s *eventStream) handler() func(StreamUpdate) {
	if !s.delta && !s.progress {
		return nil
	}
	return s.update
}

func (s *eventStream) update(update StreamUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.delta && update.Reset {
		s.pending.Reset()
		// Nothing to discard when no text was sent yet.
		s.reset = s.sent > 0
	}
	if s.delta && update.Text != "" {
		s.pending.WriteString(strings.ToValidUTF8(update.Text, ""))
		if s.pending.Len() >= streamChunkBytes {
			s.flushLocked()
		} else if s.timer == nil {
			interval := streamFlushInterval
			if s.events >= streamFastEvents {
				interval = streamSlowInterval
			}
			s.timer = time.AfterFunc(interval, func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if !s.closed {
					s.flushLocked()
				}
			})
		}
	}
	if s.progress && update.ToolName != "" && validateToken("tool name", update.ToolName, 128) == nil {
		if key := update.ToolName + "\x00" + update.ToolStatus; key != s.lastTool {
			s.lastTool = key
			// Text produced before the tool call stays before it.
			s.flushLocked()
			s.appendLocked(ExecutionEvent{Type: "progress", ToolName: update.ToolName, ToolStatus: update.ToolStatus})
		}
	}
}

func (s *eventStream) flushLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	text := s.pending.String()
	s.pending.Reset()
	if text != "" && s.reset && s.sent >= s.limit {
		// No room for the new answer, but the old text is still wrong.
		s.reset = !s.appendLocked(ExecutionEvent{Type: "delta", Reset: true})
		return
	}
	for text != "" && s.sent < s.limit {
		size := min(len(text), streamChunkBytes, s.limit-s.sent)
		for size > 0 && size < len(text) && !utf8.RuneStart(text[size]) {
			size--
		}
		if size == 0 || !s.appendLocked(ExecutionEvent{Type: "delta", Text: text[:size], Reset: s.reset}) {
			// The limit is reached; a later piece must not leave a gap.
			s.sent = s.limit
			return
		}
		s.reset = false
		s.sent += size
		text = text[size:]
	}
	if text != "" {
		s.sent = s.limit
	}
}

func (s *eventStream) appendLocked(event ExecutionEvent) bool {
	if s.events >= maxStreamEvents || !s.provider.appendStreamEvent(s.executionID, event) {
		return false
	}
	s.events++
	return true
}

func (s *eventStream) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushLocked()
	s.closed = true
}

// appendStreamEvent makes one event durable before any reader can see it, so
// a sequence number never changes meaning after a crash.
func (p *Provider) appendStreamEvent(executionID string, event ExecutionEvent) bool {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	value := p.store.byExecution[executionID]
	if value == nil || value.State != "running" || value.CancelRequested {
		return false
	}
	previous := value.UpdatedAt
	value.UpdatedAt = p.tick(previous)
	base := nextEventLocked(value, event.Type)
	event.Sequence, event.EventID, event.At = base.Sequence, base.EventID, base.At
	value.Events = append(value.Events, event)
	if err := p.store.persistLocked(value); err != nil {
		value.Events = value.Events[:len(value.Events)-1]
		value.UpdatedAt = previous
		p.logPersistFailure("stream", executionID, err)
		return false
	}
	return true
}
