package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
)

const (
	managedBrowserWindowTTL           = 10 * time.Minute
	managedBrowserWindowSweepInterval = 30 * time.Second
)

var (
	errManagedBrowserWindowRegistryClosed = errors.New("managed browser window registry is closed")
	errManagedBrowserBindingExpired       = errors.New("managed browser binding has expired")
)

type managedBrowserWindowEntry struct {
	operationMu sync.Mutex
	key         string
	ownerID     string
	windowID    string
	args        map[string]any

	// The registry mutex guards the remaining fields.
	refs       int
	tracked    bool
	deadline   time.Time
	generation uint64
}

// ManagedWindows tracks the visible browser windows the gateway opens for an
// owner outside a run (a QR sign-in page), one dedicated profile per window.
// Each window holds a lease; a janitor releases the expired ones.
type ManagedWindows struct {
	enabled bool
	adapter func() browserautomation.Adapter

	mu            sync.Mutex
	entries       map[string]*managedBrowserWindowEntry
	closed        bool
	janitorCancel context.CancelFunc
	janitorDone   chan struct{}
	now           func() time.Time
	sweepInterval time.Duration
}

type managedBrowserWindowLease struct {
	entry      *managedBrowserWindowEntry
	generation uint64
}

// NewManagedWindows builds the registry. adapter returns the browser adapter
// in use at call time; it may return nil.
func NewManagedWindows(enabled bool, adapter func() browserautomation.Adapter) *ManagedWindows {
	return &ManagedWindows{
		enabled:       enabled,
		adapter:       adapter,
		entries:       map[string]*managedBrowserWindowEntry{},
		now:           func() time.Time { return time.Now().UTC() },
		sweepInterval: managedBrowserWindowSweepInterval,
	}
}

// Open opens or reuses the owner's window on targetURL, shows it, and renews
// its lease up to bindingExpiresAt.
func (m *ManagedWindows) Open(ctx context.Context, ownerID, windowID, targetURL string, bindingExpiresAt time.Time) error {
	if m == nil || m.adapter() == nil || !m.enabled {
		return browserautomation.ErrDisabled
	}
	// Fail closed at open time: an adapter that cannot release sessions
	// would otherwise open a visible window nothing can ever close, and the
	// gap would only surface at shutdown as an orphaned browser.
	if _, ok := m.adapter().(browserautomation.SessionReleaser); !ok {
		return errors.New("browser adapter cannot release a managed session")
	}
	args, key, err := managedBrowserWindowArgs(ownerID, windowID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(targetURL) == "" {
		return errors.New("managed browser target URL is required")
	}
	if _, err := managedBrowserWindowDeadline(m.now(), bindingExpiresAt); err != nil {
		return err
	}
	entry, err := m.pinForOpen(key, ownerID, windowID, args)
	if err != nil {
		return err
	}
	defer m.unpin(entry)

	args["url"] = targetURL
	entry.operationMu.Lock()
	defer entry.operationMu.Unlock()

	health, err := m.adapter().Health(ctx, args)
	if err != nil {
		return err
	}
	// Fail closed: an unexpected payload shape or a non-bool "ok" must not be
	// treated as healthy, or a broken Chromium gets browser.open attempts.
	output, outputOK := health.Output.(map[string]any)
	if !outputOK {
		return fmt.Errorf("visible Chromium health payload has unexpected shape %T", health.Output)
	}
	if healthy, isBool := output["ok"].(bool); !isBool || !healthy {
		return fmt.Errorf("visible Chromium is unavailable: %s", firstString(output, "error", "reason", "status"))
	}
	var opened browserautomation.Result
	if !m.isTracked(entry) {
		opened, err = m.adapter().Call(ctx, "browser.open", args)
	} else {
		var tabs browserautomation.Result
		tabs, err = m.adapter().Call(ctx, "browser.list_tabs", args)
		if err == nil {
			if pageID := selectedManagedBrowserPage(tabs.Pages); pageID != "" {
				args["page_id"] = pageID
				opened, err = m.adapter().Call(ctx, "browser.navigate", args)
			} else {
				opened, err = m.adapter().Call(ctx, "browser.open", args)
			}
		}
	}
	if err != nil {
		return err
	}
	if err := m.surfaceManagedBrowserPage(ctx, args, opened); err != nil {
		return err
	}
	deadline, expiryErr := managedBrowserWindowDeadline(m.now(), bindingExpiresAt)
	if expiryErr != nil {
		// The binding expired during the browser round trip. Publish an already
		// expired lease so the janitor owns cleanup and can retry a failed release.
		deadline = bindingExpiresAt.UTC()
	}
	if !m.renew(entry, deadline) {
		releaseErr := m.forceReleaseManagedBrowserWindowEntryLocked(entry)
		return errors.Join(errManagedBrowserWindowRegistryClosed, releaseErr)
	}
	m.ensureManagedBrowserWindowJanitor()
	return expiryErr
}

// Close releases one window; closing an unknown window is not an error.
func (m *ManagedWindows) Close(ctx context.Context, ownerID, windowID string) error {
	_ = ctx
	if m == nil || m.adapter() == nil {
		return nil
	}
	_, key, err := managedBrowserWindowArgs(ownerID, windowID)
	if err != nil {
		return err
	}
	entry := m.pinExisting(key)
	if entry == nil {
		return nil
	}
	defer m.unpin(entry)
	entry.operationMu.Lock()
	defer entry.operationMu.Unlock()
	if m.isClosed() {
		return nil
	}
	return m.releaseManagedBrowserWindowEntryLocked(entry, 0, time.Time{})
}

func managedBrowserWindowDeadline(now, bindingExpiresAt time.Time) (time.Time, error) {
	now = now.UTC()
	if !bindingExpiresAt.IsZero() {
		bindingExpiresAt = bindingExpiresAt.UTC()
		if !bindingExpiresAt.After(now) {
			return time.Time{}, errManagedBrowserBindingExpired
		}
	}
	deadline := now.Add(managedBrowserWindowTTL)
	if !bindingExpiresAt.IsZero() && bindingExpiresAt.Before(deadline) {
		deadline = bindingExpiresAt
	}
	return deadline, nil
}

func (m *ManagedWindows) pinForOpen(key, ownerID, windowID string, args map[string]any) (*managedBrowserWindowEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errManagedBrowserWindowRegistryClosed
	}
	entry := m.entries[key]
	if entry == nil {
		entry = &managedBrowserWindowEntry{
			key:      key,
			ownerID:  ownerID,
			windowID: windowID,
			args:     maps.Clone(args),
		}
		m.entries[key] = entry
	}
	entry.refs++
	return entry, nil
}

func (m *ManagedWindows) pinExisting(key string) *managedBrowserWindowEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[key]
	if entry != nil {
		entry.refs++
	}
	return entry
}

func (m *ManagedWindows) unpin(entry *managedBrowserWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry.refs--
	if entry.refs == 0 && !entry.tracked && m.entries[entry.key] == entry {
		delete(m.entries, entry.key)
	}
}

func (m *ManagedWindows) isTracked(entry *managedBrowserWindowEntry) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[entry.key] == entry && entry.tracked
}

func (m *ManagedWindows) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *ManagedWindows) renew(entry *managedBrowserWindowEntry, deadline time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.entries[entry.key] != entry {
		return false
	}
	entry.tracked = true
	entry.deadline = deadline.UTC()
	entry.generation++
	return true
}

func (m *ManagedWindows) releaseEligible(entry *managedBrowserWindowEntry, generation uint64, expiredAt time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[entry.key] != entry || !entry.tracked {
		return false
	}
	if generation != 0 && entry.generation != generation {
		return false
	}
	return expiredAt.IsZero() || !entry.deadline.After(expiredAt)
}

func (m *ManagedWindows) markReleased(entry *managedBrowserWindowEntry, generation uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[entry.key] != entry || !entry.tracked {
		return
	}
	if generation != 0 && entry.generation != generation {
		return
	}
	entry.tracked = false
	entry.deadline = time.Time{}
}

func (m *ManagedWindows) pinExpired(now time.Time) []managedBrowserWindowLease {
	m.mu.Lock()
	defer m.mu.Unlock()
	leases := make([]managedBrowserWindowLease, 0)
	for _, entry := range m.entries {
		if !entry.tracked || entry.deadline.After(now) {
			continue
		}
		entry.refs++
		leases = append(leases, managedBrowserWindowLease{entry: entry, generation: entry.generation})
	}
	return leases
}

func (m *ManagedWindows) pinAllEntries() []managedBrowserWindowLease {
	m.mu.Lock()
	defer m.mu.Unlock()
	leases := make([]managedBrowserWindowLease, 0, len(m.entries))
	for _, entry := range m.entries {
		entry.refs++
		leases = append(leases, managedBrowserWindowLease{entry: entry, generation: entry.generation})
	}
	return leases
}

func (m *ManagedWindows) beginClose() (context.CancelFunc, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return m.janitorCancel, m.janitorDone
}

func (m *ManagedWindows) ensureManagedBrowserWindowJanitor() {
	m.mu.Lock()
	if m.closed || m.janitorCancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	interval := m.sweepInterval
	if interval <= 0 {
		interval = managedBrowserWindowSweepInterval
	}
	m.janitorCancel = cancel
	m.janitorDone = done
	m.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				_ = m.sweepManagedBrowserWindows(now.UTC())
			}
		}
	}()
}

func (m *ManagedWindows) sweepManagedBrowserWindows(now time.Time) error {
	var errs []error
	for _, lease := range m.pinExpired(now.UTC()) {
		entry := lease.entry
		entry.operationMu.Lock()
		err := m.releaseManagedBrowserWindowEntryLocked(entry, lease.generation, now.UTC())
		entry.operationMu.Unlock()
		m.unpin(entry)
		if err != nil {
			slog.Warn("failed to release expired managed browser window", "window_id", entry.windowID, "error", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Shutdown stops the janitor and releases every window, waiting for in-flight
// opens. The caller closes the browser adapter afterwards.
func (m *ManagedWindows) Shutdown() error {
	cancel, done := m.beginClose()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	var errs []error
	// Pin every entry, including a first open that has not published its lease
	// yet. Taking each operation lock waits for those in-flight calls before the
	// browser adapter is closed.
	for _, lease := range m.pinAllEntries() {
		entry := lease.entry
		entry.operationMu.Lock()
		err := m.releaseManagedBrowserWindowEntryLocked(entry, 0, time.Time{})
		entry.operationMu.Unlock()
		m.unpin(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("release managed browser window %s: %w", entry.windowID, err))
		}
	}
	return errors.Join(errs...)
}

// surfaceManagedBrowserPage hands the managed page to the owner. The browser
// bridge opens every automation tab in the background and only an explicit
// handoff (browser.focus) activates it, so without this step a QR login page
// exists but is never shown.
func (m *ManagedWindows) surfaceManagedBrowserPage(ctx context.Context, args map[string]any, opened browserautomation.Result) error {
	pageID := strings.TrimSpace(stringArg(args, "page_id", ""))
	if pageID == "" {
		pageID = selectedManagedBrowserPage(opened.Pages)
	}
	if pageID == "" {
		tabs, err := m.adapter().Call(ctx, "browser.list_tabs", args)
		if err != nil {
			return err
		}
		pageID = selectedManagedBrowserPage(tabs.Pages)
	}
	if pageID == "" {
		return errors.New("managed browser page was opened but cannot be surfaced")
	}
	focusArgs := maps.Clone(args)
	focusArgs["page_id"] = pageID
	_, err := m.adapter().Call(ctx, "browser.focus", focusArgs)
	return err
}

// releaseManagedBrowserWindowEntryLocked expects entry.operationMu to be held.
func (m *ManagedWindows) releaseManagedBrowserWindowEntryLocked(entry *managedBrowserWindowEntry, generation uint64, expiredAt time.Time) error {
	if !m.releaseEligible(entry, generation, expiredAt) {
		return nil
	}
	releaser, ok := m.adapter().(browserautomation.SessionReleaser)
	if !ok {
		return errors.New("browser adapter cannot release a managed session")
	}
	if err := releaser.ReleaseSession(entry.args); err != nil {
		return err
	}
	m.markReleased(entry, generation)
	return nil
}

// forceReleaseManagedBrowserWindowEntryLocked is used only when shutdown won
// the race after a browser call started but before its first lease was
// published. The new session must still be closed even though it was never
// marked tracked.
func (m *ManagedWindows) forceReleaseManagedBrowserWindowEntryLocked(entry *managedBrowserWindowEntry) error {
	releaser, ok := m.adapter().(browserautomation.SessionReleaser)
	if !ok {
		return errors.New("browser adapter cannot release a managed session")
	}
	if err := releaser.ReleaseSession(entry.args); err != nil {
		return err
	}
	m.markReleased(entry, 0)
	return nil
}

func managedBrowserWindowArgs(ownerID, windowID string) (map[string]any, string, error) {
	ownerID = strings.TrimSpace(ownerID)
	windowID = strings.TrimSpace(windowID)
	if ownerID == "" || windowID == "" {
		return nil, "", errors.New("managed browser owner and window id are required")
	}
	key := ownerID + "\x00" + windowID
	return map[string]any{
		"browser_mode":       "collaborative",
		"presentation":       "visible",
		"surface_visible":    true,
		"visible_browser":    true,
		"owner_id":           ownerID,
		"browser_profile_id": "managed-" + windowID,
	}, key, nil
}

func selectedManagedBrowserPage(pages []any) string {
	fallback := ""
	for _, raw := range pages {
		page, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		pageID := strings.TrimSpace(fmt.Sprint(page["page_id"]))
		if pageID == "" || pageID == "<nil>" {
			continue
		}
		if fallback == "" {
			fallback = pageID
		}
		if selected, _ := page["selected"].(bool); selected {
			return pageID
		}
	}
	return fallback
}
