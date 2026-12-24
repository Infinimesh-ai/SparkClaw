package gateway

import (
	"net/http"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
)

func TestJingSiReadsTheOwnerProfile(t *testing.T) {
	f := newJingSiFixture(t)
	response := gatewayRuntimeCall(t, f.url+"/v1/owner-profile:get", map[string]any{
		"protocol": jingsiruntime.Protocol, "kind": "owner_profile.get.request", "request_id": "request_owner",
		"authorization": f.authorization, "payload": map[string]any{},
	}, "")
	profile, _ := response.Payload["profile"].(map[string]any)
	if response.StatusCode != http.StatusOK || response.Payload["found"] != true || profile["id"] != app.DefaultOwnerID || profile["display_name"] != "Owner" {
		t.Fatalf("profile = %d %s", response.StatusCode, response.Raw)
	}
}
