package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
)

// The answer uses the name JingSi gave with the task, never the one this
// Gateway keeps.
func TestJingSiOwnerNameReachesTheAnswer(t *testing.T) {
	for _, name := range []string{"", "张伟"} {
		model := &jingSiModel{prefer: []string{"conversation.answer#answer"}, pieces: []string{"好的。"}}
		f := newJingSiModelFixture(t, model, nil)
		background := &jingsiruntime.ContextPackage{}
		if name != "" {
			background.Owner = &jingsiruntime.ContextOwner{DisplayName: name}
			f.capabilities = []string{"delta", jingsiruntime.CapabilityOwnerProfile}
		}
		f.submit("我叫什么名字", background)
		f.wait("succeeded")
		if named := strings.Contains(model.answers[0], `The owner's current name is "张伟"`); named != (name != "") {
			t.Fatalf("name %q: prompt = %q", name, model.answers[0])
		}
		if strings.Contains(model.answers[0], "current name is") != (name != "") {
			t.Fatalf("a task without a name got one: %q", model.answers[0])
		}
	}
}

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
