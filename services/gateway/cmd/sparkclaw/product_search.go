package main

import (
	"log/slog"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/productsearch"
)

// newProductSearch runs the JD and Taobao product search scripts over the
// Automation Script MCP server the mail scripts use; nil when that server is
// not configured.
func newProductSearch(cfg config.Config) *productsearch.Service {
	scripts := cfg.Adapters.BrowserAutomation.MailScripts
	if !scripts.Configured() {
		return nil
	}
	service, err := productsearch.New(productsearch.Config{Endpoint: scripts.Endpoint, TokenFile: scripts.TokenFile, SocketPath: scripts.SocketPath})
	if err != nil {
		slog.Warn("product search is unavailable", "error", err)
		return nil
	}
	return service
}
