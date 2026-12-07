package gateway

import (
	"errors"
	"testing"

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
}
