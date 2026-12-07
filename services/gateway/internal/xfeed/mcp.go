package xfeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
)

// The Automation Script MCP plumbing: installing the embedded userscript,
// waiting for a tab to register its handlers, and calling tools.

// ensureScript installs the embedded userscript, or updates an installed one
// of another version. written says the tab must load it again.
func (s *Service) ensureScript(ctx context.Context) (id int64, written bool, err error) {
	var list struct {
		Scripts []struct {
			ID        int64  `json:"id"`
			Namespace string `json:"namespace"`
			Version   string `json:"version"`
			Enabled   bool   `json:"enabled"`
		} `json:"scripts"`
	}
	if err := s.tool(ctx, "scripts_list", nil, 30*time.Second, &list); err != nil {
		return 0, false, err
	}
	for _, script := range list.Scripts {
		if script.Namespace != scriptNamespace {
			continue
		}
		if script.Version == ScriptVersion() && script.Enabled {
			return script.ID, false, nil
		}
		id = script.ID
	}
	args := map[string]any{"code": userscript, "enabled": true}
	if id > 0 {
		args["id"] = id
	}
	var out struct {
		Script struct {
			ID int64 `json:"id"`
		} `json:"script"`
	}
	if err := s.tool(ctx, "scripts_write", args, 30*time.Second, &out); err != nil {
		return 0, false, err
	}
	if out.Script.ID <= 0 {
		return 0, false, errors.New("scripts_write returned no script id")
	}
	slog.Info("X feed userscript installed", "version", ScriptVersion(), "script_id", out.Script.ID)
	return out.Script.ID, true, nil
}

// awaitHandler waits up to Settle for the tab to register the handlers of
// this script version.
func (s *Service) awaitHandler(ctx context.Context, tabID, scriptID int64) bool {
	deadline := s.now().Add(s.config.Settle)
	for {
		var out struct {
			Scripts []struct {
				ScriptID int64 `json:"scriptId"`
				FrameID  int64 `json:"frameId"`
				Handlers []struct {
					Name string `json:"name"`
				} `json:"handlers"`
			} `json:"scripts"`
		}
		if err := s.tool(ctx, "script_handlers", map[string]any{"tabId": tabID}, 30*time.Second, &out); err == nil {
			for _, script := range out.Scripts {
				if script.ScriptID != scriptID || script.FrameID != 0 {
					continue
				}
				for _, h := range script.Handlers {
					if h.Name == repliesHandler {
						return true
					}
				}
			}
		}
		if !s.now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

func (s *Service) session(ctx context.Context) (*mcpclient.Client, error) {
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client != nil {
		return client, nil
	}
	token, err := readToken(s.config.TokenFile)
	if err != nil {
		return nil, err
	}
	client, err = mcpclient.New(mcpclient.Config{Endpoint: s.config.Endpoint, BearerToken: token, RequestTimeout: 30 * time.Second,
		ClientInfo: mcpclient.ClientInfo{Name: "sparkclaw-xfeed", Version: "1"}}, s.http)
	if err != nil {
		return nil, err
	}
	if _, err := client.Initialize(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()
	return client, nil
}

func (s *Service) reset(client *mcpclient.Client) {
	s.mu.Lock()
	if s.client == client {
		s.client = nil
	}
	s.mu.Unlock()
}

func readToken(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("MCP token file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > 4096 {
		return "", errors.New("MCP token file must be a private regular file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, "\r\n\x00 ") {
		return "", errors.New("MCP token file is empty or malformed")
	}
	return token, nil
}

// tool calls one MCP tool and decodes its structured result; a lost session
// (server restart) is opened again once.
func (s *Service) tool(ctx context.Context, name string, args map[string]any, timeout time.Duration, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		client, err := s.session(ctx)
		if err != nil {
			return err
		}
		result, err := client.CallToolWithTimeout(ctx, name, args, timeout)
		if err != nil {
			s.reset(client)
			var httpErr *mcpclient.HTTPError
			if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusBadRequest) && attempt == 0 {
				continue
			}
			return err
		}
		if result.IsError {
			return fmt.Errorf("MCP tool %s refused: %s", name, toolText(result))
		}
		raw, err := structured(result)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode MCP %s result: %w", name, err)
		}
		return nil
	}
	return errors.New("MCP session could not be re-established")
}

func toolText(result mcpclient.ToolResult) string {
	for _, block := range result.Content {
		if text, ok := block["text"].(string); ok {
			if len(text) > 512 {
				text = text[:512]
			}
			return text
		}
	}
	return "no detail"
}

func structured(result mcpclient.ToolResult) ([]byte, error) {
	if result.StructuredContent != nil {
		return json.Marshal(result.StructuredContent)
	}
	for _, block := range result.Content {
		if text, ok := block["text"].(string); ok && strings.HasPrefix(strings.TrimSpace(text), "{") {
			return []byte(text), nil
		}
	}
	return nil, errors.New("MCP result has no structured content")
}
