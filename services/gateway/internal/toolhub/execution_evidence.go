package toolhub

import (
	"context"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/executionevidence"
)

func recordToolAuditEvidence(ctx context.Context, event app.AuditEvent) {
	if _, enabled := executionevidence.ScopeFromContext(ctx); !enabled {
		return
	}
	payload, err := executionevidence.CaptureJSON(context.WithoutCancel(ctx), "audit", event.Type, event)
	if err != nil {
		_ = executionevidence.MarkGap(ctx, "audit_capture_failed", event.Type)
		return
	}
	if err := executionevidence.Record(ctx, executionevidence.Event{Kind: "audit", Status: "observed", PayloadIDs: []string{payload.ID}, Data: map[string]any{"audit_type": event.Type}}); err != nil {
		_ = executionevidence.MarkGap(ctx, "audit_event_failed", event.Type)
	}
}

func beginToolEvidence(ctx context.Context, name string, args map[string]any) (context.Context, func(Result, error)) {
	if _, enabled := executionevidence.ScopeFromContext(ctx); !enabled {
		return ctx, nil
	}
	id := app.NewID("tool_dispatch")
	started := time.Now()
	record := func(event executionevidence.Event, value any) {
		persist := context.WithoutCancel(ctx)
		payload, err := executionevidence.CaptureJSON(persist, "tool", name, value)
		if err != nil {
			_ = executionevidence.MarkGap(persist, "tool_capture_failed", name)
			return
		}
		event.PayloadIDs = []string{payload.ID}
		if err := executionevidence.Record(persist, event); err != nil {
			_ = executionevidence.MarkGap(persist, "tool_event_failed", name)
		}
	}
	record(executionevidence.Event{ID: id, Kind: "tool.dispatch", SpanID: id, Status: "started"}, map[string]any{"tool": name, "arguments": args})
	child := executionevidence.WithParent(ctx, id)
	return child, func(result Result, err error) {
		status, code := "completed", ""
		if err != nil {
			status, code = "failed", string(app.ToolErrorCodeFrom(err))
		}
		record(executionevidence.Event{Kind: "tool.observation", ParentID: id, SpanID: id, Status: status, ErrorCode: code, DurationMS: time.Since(started).Milliseconds()},
			map[string]any{"tool": name, "output": result.Output, "archive_output": result.ArchiveOutput, "error_code": code})
	}
}
