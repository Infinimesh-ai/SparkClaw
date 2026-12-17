package productsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
)

// mcpSession is the Automation Script MCP session: opened on first use and
// again after the server restarts.
type mcpSession struct {
	endpoint  string
	tokenFile string
	http      *http.Client

	mu     sync.Mutex
	client *mcpclient.Client
}

func (m *mcpSession) session(ctx context.Context) (*mcpclient.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client != nil {
		return m.client, nil
	}
	token, err := readToken(m.tokenFile)
	if err != nil {
		return nil, err
	}
	client, err := mcpclient.New(mcpclient.Config{Endpoint: m.endpoint, BearerToken: token, RequestTimeout: 30 * time.Second,
		ClientInfo: mcpclient.ClientInfo{Name: "sparkclaw-product-search", Version: "1"}}, m.http)
	if err != nil {
		return nil, err
	}
	if _, err := client.Initialize(ctx); err != nil {
		return nil, err
	}
	m.client = client
	return client, nil
}

func (m *mcpSession) reset(client *mcpclient.Client) {
	m.mu.Lock()
	if m.client == client {
		m.client = nil
	}
	m.mu.Unlock()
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
func (m *mcpSession) tool(ctx context.Context, name string, args map[string]any, timeout time.Duration, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		client, err := m.session(ctx)
		if err != nil {
			return err
		}
		result, err := client.CallToolWithTimeout(ctx, name, args, timeout)
		if err != nil {
			m.reset(client)
			var httpErr *mcpclient.HTTPError
			if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusBadRequest) && attempt == 0 {
				continue
			}
			return err
		}
		if result.IsError {
			return fmt.Errorf("MCP tool %s refused: %s", name, result.FirstText(512, "no detail"))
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
