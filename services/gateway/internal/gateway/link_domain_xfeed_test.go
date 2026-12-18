package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/xfeed"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// Without the host browser's MCP server the domain says so; it is still
// advertised, so the phone can tell an old backend from an unconfigured one.
func TestLinkXFeedUnavailableWithoutMailScripts(t *testing.T) {
	_, desk, ctx := linkDomainTestDevice(t)
	err := linkDomainCall(ctx, desk, "xfeed.list", map[string]any{"refresh": true}, "", nil)
	var linkErr *contract.Error
	if !errors.As(err, &linkErr) || linkErr.Code != contract.CodeUnsupportedCapability {
		t.Fatalf("xfeed.list without MCP = %v", err)
	}
	err = linkDomainCall(ctx, desk, "xfeed.replies", map[string]any{"id": "1"}, "", nil)
	if !errors.As(err, &linkErr) || linkErr.Code != contract.CodeUnsupportedCapability {
		t.Fatalf("xfeed.replies without MCP = %v", err)
	}
	err = linkDomainCall(ctx, desk, "xfeed.reply", map[string]any{"request_id": "r-0123456789abcdef", "post": "1", "text": "hi"}, "", nil)
	if !errors.As(err, &linkErr) || linkErr.Code != contract.CodeUnsupportedCapability {
		t.Fatalf("xfeed.reply without MCP = %v", err)
	}
}

// A cached X media file is read with object.read by its xm_ key, and
// xfeed.media answers ready for it; an unknown key is not found.
func TestLinkXFeedMediaIsReadByKey(t *testing.T) {
	b, desk, ctx := linkDomainTestDevice(t)
	err := linkDomainCall(ctx, desk, "xfeed.media", map[string]any{"key": "xm_00000000000000000000000000000000"}, "", nil)
	var linkErr *contract.Error
	if !errors.As(err, &linkErr) || linkErr.Code != contract.CodeUnsupportedCapability {
		t.Fatalf("xfeed.media without MCP = %v", err)
	}

	// The cache a previous run left: one picture.
	key := "xm_0123456789abcdef0123456789abcdef"
	data := []byte("jpeg bytes")
	sum := sha256.Sum256(data)
	dir := filepath.Join(b.stateDir, "xfeed-media")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{"object_id": key, "size": len(data), "content_type": "image/jpeg", "sha256": hex.EncodeToString(sum[:]), "source": "https://pbs.twimg.com/media/P.jpg?name=small"})
	if os.WriteFile(filepath.Join(dir, key+".bin"), data, 0o600) != nil || os.WriteFile(filepath.Join(dir, key+".json"), meta, 0o600) != nil {
		t.Fatal("write cache")
	}
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.server.cfg.Adapters.BrowserAutomation.MailScripts.Endpoint = "http://127.0.0.1:9/mcp"
	b.server.cfg.Adapters.BrowserAutomation.MailScripts.TokenFile = token
	b.server.xfeedOnce = sync.Once{} // the first call found it unconfigured

	var answer struct {
		Status int              `json:"status"`
		Body   xfeed.MediaState `json:"body"`
	}
	if err := linkDomainCall(ctx, desk, "xfeed.media", map[string]any{"key": key}, "", &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Status != 200 || answer.Body.State != "ready" || answer.Body.Object == nil || answer.Body.Object.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("xfeed.media = %+v", answer)
	}
	var read contract.ObjectReadResult
	if err := desk.Request(ctx, contract.OpObjectRead, contract.ObjectReadParams{ObjectID: key}, &read); err != nil {
		t.Fatal(err)
	}
	if string(read.Data) != string(data) || !read.EOF || read.Object.ContentType != "image/jpeg" {
		t.Fatalf("object.read = %+v", read)
	}
	err = desk.Request(ctx, contract.OpObjectRead, contract.ObjectReadParams{ObjectID: "xm_ffffffffffffffffffffffffffffffff"}, &read)
	if !errors.As(err, &linkErr) || linkErr.Code != contract.CodeNotFound {
		t.Fatalf("unknown key = %v", err)
	}
}
