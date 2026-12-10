package localmind

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpintegration"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func TestSharedMCPManagerRunsLocalMindDiscoveryLoop(t *testing.T) {
	fake := newFakeLocalMind(t)
	cfg := testServerConfig(true)
	cfg.RefreshIntervalSeconds = 1
	hub := toolhub.New(config.Default(), store.NewMemoryStore())
	t.Cleanup(func() { _ = hub.Close() })
	mcp := mcpintegration.New(nil, hub, nil)
	manager, err := New(cfg, mcp, nil)
	if err != nil {
		t.Fatal(err)
	}
	var configured atomic.Bool
	manager.env = func(name string) string {
		if !configured.Load() {
			return ""
		}
		switch name {
		case cfg.URLEnv:
			return fake.server.URL + "/api/workspaces/ws-1/mcp"
		case cfg.BearerTokenEnv:
			return "token-1"
		}
		return ""
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	mcp.Run(ctx)
	time.Sleep(1200 * time.Millisecond)
	if requests := fake.requestsSnapshot(); len(requests) != 0 {
		t.Fatalf("unconfigured LocalMind was discovered %d time(s)", len(requests))
	}

	configured.Store(true)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := hub.Definition(delegateWriteLocalName); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("shared discovery loop never registered the LocalMind task tools")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if snapshot, ok := manager.Snapshot(); !ok || len(snapshot.RegisteredToolNames) != 4 {
		t.Fatalf("shared discovery loop did not publish the LocalMind snapshot: %#v %v", snapshot, ok)
	}
}

func TestLocalMindStaysOutOfGenericMCPEndpoints(t *testing.T) {
	fake := newFakeLocalMind(t)
	manager, _ := newTestManager(t, fake.server.URL)
	if _, err := manager.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, status := range manager.mcp.ListStatus() {
		if status.Name == config.LocalMindMCPServerKey {
			t.Fatalf("LocalMind appeared in the generic MCP status list: %#v", status)
		}
	}
	if _, err := manager.mcp.Refresh(t.Context(), config.LocalMindMCPServerKey); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("generic refresh reached LocalMind: %v", err)
	}
	if _, err := manager.mcp.CallTool(t.Context(), config.LocalMindMCPServerKey, delegateRemoteName, map[string]any{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("generic call reached LocalMind: %v", err)
	}
}

func TestClearRuntimeRemovesPublishedLocalMindTools(t *testing.T) {
	fake := newFakeLocalMind(t)
	manager, hub := newTestManager(t, fake.server.URL)
	if _, err := manager.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.ClearRuntime(); err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Snapshot(); ok {
		t.Fatal("cleared LocalMind runtime kept its snapshot")
	}
	for _, name := range []string{delegateReadLocalName, delegateWriteLocalName, getTaskLocalName, cancelLocalName} {
		if _, ok := hub.Definition(name); ok {
			t.Fatalf("cleared LocalMind runtime kept tool %q", name)
		}
	}
}
