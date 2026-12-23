package gateway

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// ownerVectorsPath is the vectors of the owner profile methods: a profile to
// start from and a script of calls with the status, the code and the shape of
// each answer. Another host of these methods (JingSi) runs the same script and
// compares.
const ownerVectorsPath = "../../../link/contract/testdata/owner-profile.json"

type ownerVectors struct {
	Profile app.OwnerProfile  `json:"profile"`
	Steps   []ownerVectorStep `json:"steps"`
}

// ownerVectorStep is one call. "$revision" in the args is the revision of the
// last answer that had one.
type ownerVectorStep struct {
	Name   string         `json:"name"`
	Method string         `json:"method"`
	Args   map[string]any `json:"args"`
	Status int            `json:"status"`
	Code   string         `json:"code,omitempty"`
	Shape  any            `json:"shape"`
}

func ownerVectorScript() []ownerVectorStep {
	const patch = "settings.owner.patch"
	return []ownerVectorStep{
		{Name: "get", Method: "settings.owner.get", Args: map[string]any{}},
		{Name: "presentation", Method: "presentation.owner", Args: map[string]any{}},
		{Name: "rename", Method: patch, Args: map[string]any{
			"display_name": "Second name", "email": "second@example.com", "preferences": map[string]any{"language": "en"}, "expected_revision": "$revision"}},
		{Name: "stale revision", Method: patch, Args: map[string]any{"display_name": "Third name", "expected_revision": "0000"}},
		{Name: "no revision", Method: patch, Args: map[string]any{"display_name": "Third name"}},
		{Name: "stale and invalid", Method: patch, Args: map[string]any{"display_name": "", "expected_revision": "0000"}},
		{Name: "no name", Method: patch, Args: map[string]any{"display_name": " ", "expected_revision": "$revision"}},
		{Name: "bad address", Method: patch, Args: map[string]any{"display_name": "Third name", "email": "nobody", "expected_revision": "$revision"}},
		{Name: "reserved preference", Method: patch, Args: map[string]any{
			"display_name": "Third name", "preferences": map[string]any{"_x": "1"}, "expected_revision": "$revision"}},
		{Name: "clear", Method: patch, Args: map[string]any{"display_name": "Third name", "expected_revision": "$revision"}},
		{Name: "get after clearing", Method: "settings.owner.get", Args: map[string]any{}},
	}
}

// TestLinkOwnerProfileVectors runs the script against this gateway. The file is
// rewritten when SPARKCLAW_WRITE_OWNER_VECTORS is 1; otherwise the answers must
// be the ones it records.
func TestLinkOwnerProfileVectors(t *testing.T) {
	b, desk, ctx := linkDomainTestDevice(t)
	var read settingsValue
	linkDomainReply(t, ctx, desk, "settings.owner.get", map[string]any{}, "", &read)
	saved, err := b.server.store.SaveOwnerProfile(ctx, app.OwnerProfile{
		ID: read.ownerID(t), Source: "web", ExternalRef: "ref-1", WorkspaceRoot: "/srv/owner", DefaultChannel: "weixin", DefaultBindingID: "binding-1",
		DisplayName: "First name", Email: "first@example.com", Preferences: map[string]string{"language": "zh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The times are fixed so that the file does not change with every run.
	saved.CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	saved.UpdatedAt = saved.CreatedAt
	vectors := ownerVectors{Profile: saved, Steps: ownerVectorScript()}
	revision := ""
	for index := range vectors.Steps {
		step := &vectors.Steps[index]
		args := map[string]any{}
		for key, value := range step.Args {
			if value == "$revision" {
				value = revision
			}
			args[key] = value
		}
		key := ""
		if strings.HasSuffix(step.Method, ".patch") {
			key = newLinkUUID()
		}
		var body map[string]any
		step.Status = linkDomainReply(t, ctx, desk, step.Method, args, key, &body)
		step.Shape = goalShape(any(body))
		step.Code, _ = body["code"].(string)
		if value, ok := body["revision"].(string); ok {
			revision = value
		}
	}
	raw, err := json.MarshalIndent(vectors, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if os.Getenv("SPARKCLAW_WRITE_OWNER_VECTORS") == "1" {
		if err := os.WriteFile(ownerVectorsPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	recorded, err := os.ReadFile(ownerVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recorded, raw) {
		t.Fatalf("the owner profile methods answer differently than %s records; rewrite it with SPARKCLAW_WRITE_OWNER_VECTORS=1 and tell JingSi", ownerVectorsPath)
	}
}
