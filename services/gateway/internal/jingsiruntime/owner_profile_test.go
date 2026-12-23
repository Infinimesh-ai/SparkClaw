package jingsiruntime

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestContextOwnerNeedsItsCapability(t *testing.T) {
	executor := &stepExecutor{execute: func(context.Context, ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{State: "succeeded", Summary: "done"}, nil
	}}
	f := startFixture(t, t.TempDir(), executor)
	for name, change := range map[string]func(*SubmitRequest){
		"no capability": func(r *SubmitRequest) { r.Payload.Capabilities = []string{CapabilityDelta} },
		"no name":       func(r *SubmitRequest) { r.Payload.ContextPackage.Owner.DisplayName = "  " },
		"long name":     func(r *SubmitRequest) { r.Payload.ContextPackage.Owner.DisplayName = strings.Repeat("名", 81) },
		"control":       func(r *SubmitRequest) { r.Payload.ContextPackage.Owner.DisplayName = "a\nb" },
	} {
		request := extendedRequest(CapabilityOwnerProfile)
		request.Payload.ContextPackage = &ContextPackage{Owner: &ContextOwner{DisplayName: "张伟"}}
		change(&request)
		t.Log(name)
		f.expectProblem(callRuntime(t, f.url+"/v1/executions:submit", request, request.Payload.RequestKey), http.StatusBadRequest, "invalid_request")
	}
	// A refused submit bound nothing, so the same key goes through.
	request := extendedRequest(CapabilityOwnerProfile)
	request.Payload.ContextPackage = &ContextPackage{Owner: &ContextOwner{DisplayName: "张伟"}}
	accepted := f.submit(request)
	if !slices.Contains(accepted["capabilities"].([]any), any(CapabilityOwnerProfile)) {
		t.Fatalf("accepted = %v", accepted)
	}
	f.wait("succeeded")
	if got := executor.inputs[0].Context.Owner; got == nil || got.DisplayName != "张伟" {
		t.Fatalf("owner = %+v", got)
	}
}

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
