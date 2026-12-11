package gateway

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

func TestControllerReverseOutcomeRequiresLocalNotSentProof(t *testing.T) {
	for _, err := range []error{errLinkPeerUnavailable, &contract.Error{Code: contract.CodeBusy, NotSent: true}} {
		if _, got := controllerReverseOutcome(linkPeerResponse{}, err); !errors.Is(got, browsercontrol.ErrControllerNotSent) {
			t.Fatal(got)
		}
	}
	// The device rejects these while admitting a command, before dispatch.
	for _, response := range []linkPeerResponse{{Status: 400, Code: "invalid_request"}, {Status: 403, Code: "permission_denied"}, {Status: 429, Code: "throttled"}, {Status: 503, Code: "capability_unavailable"}} {
		if _, err := controllerReverseOutcome(response, nil); !errors.Is(err, browsercontrol.ErrControllerNotSent) {
			t.Fatal(response, err)
		}
	}
	// These may follow an executed action: the outcome stays unknown.
	for _, response := range []linkPeerResponse{{Status: 413, Code: "resource_limit"}, {Status: 500, Code: "internal_error"}} {
		if _, err := controllerReverseOutcome(response, nil); err == nil || errors.Is(err, browsercontrol.ErrControllerNotSent) {
			t.Fatal(response, err)
		}
	}
}

func TestReverseSessionFollowsTheDeviceDeclaration(t *testing.T) {
	rt := &linkRuntime{}
	if got := rt.reverseSession("desktop-a"); got != "link:desktop-a" {
		t.Fatal(got)
	}
	if err := rt.setReverseSession("desktop-a", "link:5b0a1c8e-3f2d-4c55-9a7e-0d6f7d1e2b3c"); err != nil {
		t.Fatal(err)
	}
	if got := rt.reverseSession("desktop-a"); got != "link:5b0a1c8e-3f2d-4c55-9a7e-0d6f7d1e2b3c" {
		t.Fatal(got)
	}
	if got := rt.reverseSession("desktop-b"); got != "link:desktop-b" {
		t.Fatal("another device took the declaration", got)
	}
	for _, bad := range []string{"5b0a1c8e", "link:", "link:a b", "link:" + strings.Repeat("a", 151)} {
		if err := rt.setReverseSession("desktop-a", bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if got := rt.reverseSession("desktop-a"); got != "link:5b0a1c8e-3f2d-4c55-9a7e-0d6f7d1e2b3c" {
		t.Fatal("a rejected declaration replaced the session", got)
	}
}

func TestReverseRoutesFindTheInstallationSession(t *testing.T) {
	var routes workbenchBrowserRoutes
	identity := browserhost.Identity{OwnerID: "owner", ClientID: "client", InstallationID: "installation"}
	if _, err := routes.ReverseSession(identity); !errors.Is(err, browserhost.ErrUnavailable) {
		t.Fatal(err)
	}
	removeMissing := routes.add(func(string, string, string) (linkPeer, error) { return linkPeer{}, errLinkPeerUnavailable })
	defer removeMissing()
	done := make(chan struct{})
	remove := routes.add(func(owner, client, installation string) (linkPeer, error) {
		if owner != "owner" || client != "client" || installation != "installation" {
			return linkPeer{}, errLinkPeerUnavailable
		}
		return linkPeer{ID: "session", AuthorizationRevision: 3, Done: done}, nil
	})
	session, err := routes.ReverseSession(identity)
	if err != nil || session.SessionID() != "session" || session.AuthorizationRevision() != 3 || session.(browserPeerSession).session.InstallationID != "installation" {
		t.Fatal(session, err)
	}
	remove()
	if _, err := routes.ReverseSession(identity); !errors.Is(err, browserhost.ErrUnavailable) {
		t.Fatal("removed transport still routes", err)
	}
}

// A Gateway restart must not lose a declaration: a device behind the Relay
// stays connected across it and does not describe itself again.
func TestReverseSessionSurvivesAGatewayRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), linkReverseSessionsFile)
	const declared = "link:5b0a1c8e-3f2d-4c55-9a7e-0d6f7d1e2b3c"
	first := &linkRuntime{}
	first.loadReverseSessions(path)
	if err := first.setReverseSession("desktop-a", declared); err != nil {
		t.Fatal(err)
	}
	if err := first.setReverseSession("desktop-b", "link:other"); err != nil {
		t.Fatal(err)
	}
	first.forgetReverseSession("desktop-b")

	restarted := &linkRuntime{}
	restarted.loadReverseSessions(path)
	if got := restarted.reverseSession("desktop-a"); got != declared {
		t.Fatalf("declared session after restart = %q", got)
	}
	if got := restarted.reverseSession("desktop-b"); got != "link:desktop-b" {
		t.Fatalf("forgotten device after restart = %q", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved file mode: %v %v", info, err)
	}

	// A damaged file leaves every device on its device-derived name.
	if err := os.WriteFile(path, []byte(`{"desktop-a": 7`), 0o600); err != nil {
		t.Fatal(err)
	}
	damaged := &linkRuntime{}
	damaged.loadReverseSessions(path)
	if got := damaged.reverseSession("desktop-a"); got != "link:desktop-a" {
		t.Fatalf("session from a damaged file = %q", got)
	}
	// An entry that does not match the session pattern is not restored.
	if err := os.WriteFile(path, []byte(`{"desktop-a": "bad session"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	invalid := &linkRuntime{}
	invalid.loadReverseSessions(path)
	if got := invalid.reverseSession("desktop-a"); got != "link:desktop-a" {
		t.Fatalf("session from an invalid entry = %q", got)
	}
}
