package main

import (
	"net/http"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/localmind"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpintegration"
)

// newLocalMindManager adds the LocalMind profile for mcp_servers.localmind to
// the shared MCP manager, which then runs its discovery and registration.
func newLocalMindManager(cfg config.Config, mcp *mcpintegration.Manager, httpClient *http.Client) (*localmind.Manager, error) {
	server, configured := cfg.MCPServers[config.LocalMindMCPServerKey]
	if !configured {
		return nil, nil
	}
	return localmind.New(server, mcp, httpClient)
}

// withoutLocalMindMCPServer returns the servers that use the generic profile;
// mcp_servers.localmind is served by the LocalMind profile instead.
func withoutLocalMindMCPServer(servers map[string]config.MCPServerConfig) map[string]config.MCPServerConfig {
	filtered := make(map[string]config.MCPServerConfig, len(servers))
	for name, server := range servers {
		if name != config.LocalMindMCPServerKey {
			filtered[name] = server
		}
	}
	return filtered
}
