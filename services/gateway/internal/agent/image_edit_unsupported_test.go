package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Images are read-only: an edit request on an attached image stops at routing
// with the read-only reply and never starts document.edit.
func TestImageEditRequestStopsAtRoutingAsReadOnly(t *testing.T) {
	root := t.TempDir()
	writeTinyPNG(t, filepath.Join(root, "media", "screen.png"))
	runtime, _, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	defer closeRuntime()
	resources := []app.MessagePart{{Kind: app.MessagePartImage, Name: "screen.png", ContentType: "image/png", Bytes: 74, Resource: &app.ResourceRef{Kind: "workspace_file", Ref: "media/screen.png"}}}
	for _, request := range []string{"把这张图片裁剪一下", "Edit screen.png and make it brighter"} {
		route := mustRouteIntentWithResources(t, runtime, session.ID, request, resources, app.MessageSourceWeb)
		t.Logf("%q -> status=%s reason=%s path=%v", request, route.Status, route.Reason, route.CapabilityPath)
		if route.Status == app.RouteMatched && len(route.CapabilityPath) > 1 && route.CapabilityPath[1] == app.CapabilityDocumentEdit {
			t.Fatalf("image edit request entered document.edit for %q: %#v", request, route)
		}
	}
}

// A clarification never offers editing as a choice for an image target.
func TestImageFormatAllowsNoWriteRouteOperation(t *testing.T) {
	registry := registeredAgentDocumentFormatPolicies()
	for _, operation := range []app.RouteOperation{app.RouteOperationEdit, app.RouteOperationTransform} {
		if registry.AllowsRouteOperation(app.DocumentFormatImage, operation) {
			t.Fatalf("image format allows route operation %s", operation)
		}
	}
	if !strings.Contains(routingFailureMessages["document_format_read_only"].zh, "只支持读取") {
		t.Fatal("read-only reply changed")
	}
}
