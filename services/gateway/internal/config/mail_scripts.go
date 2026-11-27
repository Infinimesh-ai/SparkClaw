package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

func normalizeMailScriptsConfig(c *MailScriptsConfig) error {
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	if c.Endpoint == "" {
		c.Endpoint = "http://127.0.0.1:5678/mcp"
	}
	endpoint, err := url.Parse(c.Endpoint)
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil {
		return errors.New("adapters.browserAutomation.mailScripts.endpoint must be a loopback http URL")
	}
	if ip := net.ParseIP(endpoint.Hostname()); endpoint.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("adapters.browserAutomation.mailScripts.endpoint must be a loopback http URL")
	}
	c.TokenFile = strings.TrimSpace(c.TokenFile)
	if c.TokenFile != "" {
		if !filepath.IsAbs(c.TokenFile) {
			return errors.New("adapters.browserAutomation.mailScripts.tokenFile must be absolute")
		}
		c.TokenFile = filepath.Clean(c.TokenFile)
	}
	for name, value := range map[string]*string{"socketPath": &c.SocketPath, "attachmentSocket": &c.AttachmentSocket, "downloadDirectory": &c.DownloadDirectory} {
		*value = strings.TrimSpace(*value)
		if *value != "" {
			if !filepath.IsAbs(*value) {
				return fmt.Errorf("adapters.browserAutomation.mailScripts.%s must be absolute", name)
			}
			*value = filepath.Clean(*value)
		}
	}
	c.AttachmentURL = strings.TrimSpace(c.AttachmentURL)
	if (c.AttachmentSocket == "") != (c.AttachmentURL == "") {
		return errors.New("adapters.browserAutomation.mailScripts.attachmentSocket and attachmentURL are set together")
	}
	if c.AttachmentURL != "" {
		base, err := url.Parse(c.AttachmentURL)
		if err != nil || base.Scheme != "http" || base.User != nil || base.Port() == "" || (base.Path != "" && base.Path != "/") || net.ParseIP(base.Hostname()) == nil || !net.ParseIP(base.Hostname()).IsLoopback() {
			return errors.New("adapters.browserAutomation.mailScripts.attachmentURL must be a loopback http origin with a port")
		}
		c.AttachmentURL = "http://" + base.Host
	}
	if c.PollIntervalMS <= 0 {
		c.PollIntervalMS = 750
	}
	if c.PollIntervalMS < 100 || c.PollIntervalMS > 5000 {
		return errors.New("adapters.browserAutomation.mailScripts.pollIntervalMs must be between 100 and 5000")
	}
	return nil
}

// Configured reports whether mail browser automation can reach its MCP server.
func (c MailScriptsConfig) Configured() bool { return c.TokenFile != "" }
