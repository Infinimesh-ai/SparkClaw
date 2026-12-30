package gateway

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// A JingSi execution placed on a desktop runs its browser tools in that
// desktop's built-in browser (InfiniCenter decision 0061). JingSi names the
// desktop; SparkClaw checks it and never picks another browser.

// jingSiDeviceOpener opens the browser of a connected desktop for one task
// binding, or returns nil when that desktop cannot serve it.
type jingSiDeviceOpener func(jingsiruntime.BrowserPlacement, jingSiDeviceTask) browserautomation.Adapter

// jingSiDeviceBrowsers finds the desktops. The provider exists before the
// server that holds the link connections, so the opener is bound later; until
// then every desktop is unavailable.
type jingSiDeviceBrowsers struct {
	opener atomic.Pointer[jingSiDeviceOpener]
}

func (d *jingSiDeviceBrowsers) bind(opener jingSiDeviceOpener) { d.opener.Store(&opener) }

// jingSiDeviceTask is the binding the desktop's pages carry: the run, or the
// browser handoff whose pages the owner last returned.
type jingSiDeviceTask struct {
	id       string
	returned bool
}

func (d *jingSiDeviceBrowsers) open(placement jingsiruntime.BrowserPlacement, task jingSiDeviceTask) *jingSiDeviceBrowser {
	device := &jingSiDeviceBrowser{}
	if d != nil {
		if opener := d.opener.Load(); opener != nil {
			device.adapter = (*opener)(placement, task)
		}
	}
	return device
}

// jingSiDesktopBrowser is the jingSiDeviceOpener over the link.
func (s *Server) jingSiDesktopBrowser(placement jingsiruntime.BrowserPlacement, task jingSiDeviceTask) browserautomation.Adapter {
	principal, ok := s.linkDesktopWithBrowser(placement.DeviceID)
	if !ok {
		return nil
	}
	open := s.linkBrowserAdapter
	if task.returned {
		open = s.linkReturnedBrowserAdapter
	}
	adapter, err := open(principal, placement.ConversationRef, task.id)
	if err != nil {
		return nil
	}
	return adapter
}

// linkDesktopWithBrowser is the owner's connected desktop of that id, when it
// declared a built-in browser and serves its operations.
func (s *Server) linkDesktopWithBrowser(deviceID string) (link.Principal, bool) {
	if s.link == nil || deviceID == "" {
		return link.Principal{}, false
	}
	for _, conn := range s.link.service.Connections(deviceID) {
		p := conn.Principal
		if p.OwnerID == app.DefaultOwnerID && p.Class == contract.ClassDesktop && p.Conditions.BrowserSurface &&
			len(conn.Reverse) > 0 && conn.Context().Err() == nil {
			return p, true
		}
	}
	return link.Principal{}, false
}

// jingSiDeviceBrowser is the browser of one placed execution. Without an
// adapter the desktop is not there, and every browser call says so.
type jingSiDeviceBrowser struct {
	adapter browserautomation.Adapter
	// missed is set while the last browser call found no desktop.
	missed atomic.Bool
}

var (
	_ browserautomation.PlacedAdapter   = (*jingSiDeviceBrowser)(nil)
	_ browserautomation.SessionReleaser = (*jingSiDeviceBrowser)(nil)
)

func (b *jingSiDeviceBrowser) BrowserPlaced() {}

func (b *jingSiDeviceBrowser) available() bool { return b.adapter != nil }

func (b *jingSiDeviceBrowser) observe(err error) error {
	b.missed.Store(errors.Is(err, browserhost.ErrUnavailable))
	return err
}

func (b *jingSiDeviceBrowser) Call(ctx context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	if b.adapter == nil {
		return browserautomation.Result{}, b.observe(browserhost.ErrUnavailable)
	}
	result, err := b.adapter.Call(ctx, tool, args)
	if tool == toolspec.BrowserListTabs && err == nil {
		// A task without a page lists none without asking the desktop.
		return result, nil
	}
	return result, b.observe(err)
}

func (b *jingSiDeviceBrowser) ReadPage(ctx context.Context, url string, args map[string]any) (browserautomation.PageReadResult, error) {
	if b.adapter == nil {
		return browserautomation.PageReadResult{}, b.observe(browserhost.ErrUnavailable)
	}
	result, err := b.adapter.ReadPage(ctx, url, args)
	return result, b.observe(err)
}

func (b *jingSiDeviceBrowser) Health(ctx context.Context, args map[string]any) (browserautomation.Result, error) {
	if b.adapter == nil {
		return browserautomation.Result{}, b.observe(browserhost.ErrUnavailable)
	}
	result, err := b.adapter.Health(ctx, args)
	return result, b.observe(err)
}

func (b *jingSiDeviceBrowser) ReleaseSession(args map[string]any) error {
	if releaser, ok := b.adapter.(browserautomation.SessionReleaser); ok {
		return releaser.ReleaseSession(args)
	}
	return nil
}

func (b *jingSiDeviceBrowser) Close() error {
	if b.adapter == nil {
		return nil
	}
	return b.adapter.Close()
}

// settle fails an execution whose desktop could not be reached, whatever the
// model made of it. An execution that never needed the browser is untouched.
func (b *jingSiDeviceBrowser) settle(input jingsiruntime.ExecutionInput, output jingsiruntime.ExecutionOutput) jingsiruntime.ExecutionOutput {
	if b == nil || !b.missed.Load() {
		return output
	}
	return jingSiDeviceUnavailable(input)
}

func jingSiDeviceUnavailable(input jingsiruntime.ExecutionInput) jingsiruntime.ExecutionOutput {
	return jingsiruntime.ExecutionOutput{
		State: "failed", SummaryCode: jingsiruntime.SummaryDeviceBrowserUnavailable,
		Summary: jingSiText(input.Goal, "发起这个任务的电脑不在线，或它的内置浏览器不可用，任务没有完成。",
			"The desktop that started this task is offline or its built-in browser is unavailable, so the task did not finish."),
		TraceRef: jingsiruntime.OpaqueRef{ID: "trace:" + input.ExecutionID, Version: "v1"},
	}
}

// deviceTask is the binding that a decision continues under. Approving a
// browser handoff returns the pages under that approval; any later decision
// stays on the pages returned last.
func (e jingSiAgentExecutor) deviceTask(ctx context.Context, input jingsiruntime.ExecutionInput, approvalID string) (jingSiDeviceTask, error) {
	task := jingSiDeviceTask{id: input.Placement.TaskRef}
	approvals, err := e.repository.ListApprovals(ctx, "")
	if err != nil {
		return task, err
	}
	var last app.Approval
	for _, item := range approvals {
		if item.RunID != input.ExecutionID || !agent.BrowserHandoffApproval(item) {
			continue
		}
		if item.ID == approvalID {
			return jingSiDeviceTask{id: item.ID, returned: true}, nil
		}
		if item.Status == app.ApprovalStatusApproved && (last.ID == "" || item.CreatedAt.After(last.CreatedAt)) {
			last = item
		}
	}
	if last.ID != "" {
		task = jingSiDeviceTask{id: last.ID, returned: true}
	}
	return task, nil
}
