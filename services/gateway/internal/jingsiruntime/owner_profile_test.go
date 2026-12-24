package jingsiruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type ownerProfilesFunc func() (app.OwnerProfile, bool, error)

func (f ownerProfilesFunc) OwnerProfile(context.Context) (app.OwnerProfile, bool, error) { return f() }

func TestOwnerProfileAction(t *testing.T) {
	f := startFixture(t, t.TempDir(), &stepExecutor{})
	request := map[string]any{
		"protocol": Protocol, "kind": "owner_profile.get.request", "request_id": "request_owner", "authorization": authorization(), "payload": map[string]any{},
	}
	ask := func() runtimeResponse { return callRuntime(t, f.url+"/v1/owner-profile:get", request, "") }
	f.expectProblem(ask(), http.StatusNotFound, "not_found")

	profile, found, failure := app.OwnerProfile{ID: "owner", DisplayName: "张伟", DefaultChannel: "weixin"}, true, error(nil)
	f.provider.BindOwnerProfiles(ownerProfilesFunc(func() (app.OwnerProfile, bool, error) { return profile, found, failure }))
	response := ask()
	if response.StatusCode != http.StatusOK || nestedString(t, response.Body, "kind") != "owner_profile.get.result" ||
		nestedString(t, response.Body, "payload", "profile", "default_channel") != "weixin" || nestedValue(t, response.Body, "payload", "found") != true {
		t.Fatalf("profile = %d %s", response.StatusCode, response.Raw)
	}
	found = false
	if response = ask(); response.StatusCode != http.StatusOK || strings.Contains(response.Raw, "张伟") {
		t.Fatalf("no profile = %d %s", response.StatusCode, response.Raw)
	}
	failure = errors.New("store said 张伟")
	response = ask()
	f.expectProblem(response, http.StatusServiceUnavailable, "runtime_unavailable")
	if strings.Contains(response.Raw, "张伟") {
		t.Fatal("the problem quotes the profile")
	}
	request["kind"] = "goals.list.request"
	f.expectProblem(ask(), http.StatusBadRequest, "invalid_request")
}
