package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

// MailScriptOperations are the operations a mail runner can be selected for.
var MailScriptOperations = []string{"probe", "send", "read", "discover", "collect_page", "enumerate_thread", "mark_read", "observe", "login"}

func normalizeMailScriptsConfig(c *MailScriptsConfig) error {
	c.Runner = strings.TrimSpace(c.Runner)
	if c.Runner == "" {
		c.Runner = "app_cli"
	}
	valid := func(value string) bool { return value == "app_cli" || value == "mcp" }
	if !valid(c.Runner) {
		return errors.New("adapters.browserAutomation.mailScripts.runner must be app_cli or mcp")
	}
	known := map[string]bool{}
	for _, operation := range MailScriptOperations {
		known[operation] = true
	}
	usesMCP := c.Runner == "mcp"
	for operation, runner := range c.Operations {
		runner = strings.TrimSpace(runner)
		if !known[operation] || !valid(runner) {
			return fmt.Errorf("adapters.browserAutomation.mailScripts.operations.%s must be app_cli or mcp", operation)
		}
		c.Operations[operation] = runner
		usesMCP = usesMCP || runner == "mcp"
	}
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
	if usesMCP && c.TokenFile == "" {
		return errors.New("adapters.browserAutomation.mailScripts.tokenFile is required when any mail operation uses mcp")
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

// MailScriptRunner returns the runner selected for operation.
func (c MailScriptsConfig) MailScriptRunner(operation string) string {
	if runner := c.Operations[operation]; runner != "" {
		return runner
	}
	if c.Runner == "" {
		return "app_cli"
	}
	return c.Runner
}

// UsesMCP reports whether any operation runs over the MCP runner.
func (c MailScriptsConfig) UsesMCP() bool {
	for _, operation := range MailScriptOperations {
		if c.MailScriptRunner(operation) == "mcp" {
			return true
		}
	}
	return false
}
