package connector

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/link/consoleapi"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
	"github.com/Chiiz0/SparkClaw/services/link/iscplink"
	"github.com/Chiiz0/SparkClaw/services/link/relay"
	"github.com/Chiiz0/SparkClaw/services/link/relaytest"
	"github.com/Chiiz0/SparkClaw/services/link/socketwire"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/crypto"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/identity"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/trust"
)

type staticDirectory map[string]iscplink.DeviceEntry

func (d staticDirectory) Lookup(id string) (iscplink.DeviceEntry, bool) {
	e, ok := d[id]
	return e, ok
}

func bind(t *testing.T, r *relaytest.Relay, dev identity.Device) relay.Credentials {
	t.Helper()
	proof, err := dev.CreateProof(crypto.NewProvider(), r.RelayID, "bind", crypto.Base64URL(crypto.RandomBytes(16)), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	creds, err := relay.Bind(context.Background(), http.DefaultClient, r.BaseURL, r.AdminToken, dev.Identity, proof)
	if err != nil {
		t.Fatal(err)
	}
	return creds
}

// A Gateway stream that ends under a live device session takes the
// session's subscriptions with it. The device must be told, so that it
// handshakes again and reads back what it missed, instead of waiting for
// run events that never come.
func TestLostBackendStreamResetsTheDeviceSession(t *testing.T) {
	r := relaytest.Start(t)
	p := crypto.NewProvider()
	now := time.Now().UTC()
	signer, _ := identity.NewDevice(p, r.DomainID, "console-signer", now)
	host, _ := identity.NewDevice(p, r.DomainID, "sparkclaw-host", now)
	phone, _ := identity.NewDevice(p, r.DomainID, "phone-1", now)
	ep := relay.Endpoint{DomainID: r.DomainID, RelayID: r.RelayID, BaseURL: r.BaseURL, WebSocketURL: r.WSURL}
	grant, err := trust.SignGrant(p, signer, trust.Grant{GrantID: "grant-1", SubjectDeviceID: phone.Identity.DeviceID, Audience: host.Identity.DeviceID, ConfirmationThumbprint: phone.Identity.PublicKey.KID, Permissions: []string{iscplink.GrantPermission}, RelayConstraints: []string{r.RelayID}, NotBefore: now.Add(-time.Second), ExpiresAt: now.Add(time.Hour), RevocationEpoch: 1})
	if err != nil {
		t.Fatal(err)
	}

	// A fake Gateway: it accepts every attach and ends the first stream
	// once the device's first frame arrives.
	dir, err := os.MkdirTemp("", "conn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, SocketFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var attaches atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n := attaches.Add(1)
			go func() {
				defer c.Close()
				st := socketwire.NewStream(c)
				if _, err := st.ReadFrame(context.Background()); err != nil {
					return
				}
				ok, _ := json.Marshal(socketwire.AttachResult{OK: true, Principal: &contract.Principal{DeviceID: phone.Identity.DeviceID}})
				if st.WriteFrame(context.Background(), ok) != nil {
					return
				}
				for {
					if _, err := st.ReadFrame(context.Background()); err != nil {
						return
					}
					if n == 1 {
						return
					}
				}
			}()
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn := &Connector{opts: Options{StateDir: dir}, log: slog.Default()}
	hostRelay, err := relay.NewClient(ep, host, nil, bind(t, r, host), nil)
	if err != nil {
		t.Fatal(err)
	}
	var sessions atomic.Int32
	resp, err := iscplink.NewResponder(iscplink.ResponderConfig{Relay: hostRelay, Device: host, Signer: func() identity.DeviceIdentity { return signer.Identity },
		Directory: staticDirectory{"phone-1": {Identity: phone.Identity, Trusted: true, RevocationEpoch: 1, Class: "phone"}},
		OnSession: func(s *iscplink.PeerSession) { sessions.Add(1); go conn.serveSession(ctx, s) }})
	if err != nil {
		t.Fatal(err)
	}
	go resp.Run(ctx, nil)

	phoneRelay, err := relay.NewClient(ep, phone, nil, bind(t, r, phone), nil)
	if err != nil {
		t.Fatal(err)
	}
	ini, err := iscplink.NewInitiator(iscplink.InitiatorConfig{Relay: phoneRelay, Device: phone, Host: host.Identity, Grant: func(context.Context) (trust.Grant, error) { return grant, nil }})
	if err != nil {
		t.Fatal(err)
	}
	go ini.Run(ctx)
	wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	if err := ini.WaitReady(wctx); err != nil {
		t.Fatalf("not ready: %v\n%s", err, r.Log())
	}
	if err := ini.Send(wctx, []byte(`{"type":"request","id":"1","op":"run.subscribe"}`)); err != nil {
		t.Fatal(err)
	}
	// The device sends nothing more, as a client waiting for run events.
	deadline := time.Now().Add(20 * time.Second)
	for sessions.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("device was not reset after the backend stream ended: %d sessions, %d attaches", sessions.Load(), attaches.Load())
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := ini.WaitReady(wctx); err != nil {
		t.Fatalf("device did not handshake again: %v", err)
	}
	if attaches.Load() < 2 {
		t.Fatalf("new session did not attach to the backend: %d attaches", attaches.Load())
	}
}

// The domain backend (JingSi) admits every device request before the
// Gateway sees it: a refused request is answered with the backend's error
// and never forwarded, an admitted one reaches the Gateway unchanged.
func TestAdmitKeepsRefusedRequestsFromTheGateway(t *testing.T) {
	r := relaytest.Start(t)
	p := crypto.NewProvider()
	now := time.Now().UTC()
	signer, _ := identity.NewDevice(p, r.DomainID, "console-signer", now)
	host, _ := identity.NewDevice(p, r.DomainID, "jingsi-host", now)
	phone, _ := identity.NewDevice(p, r.DomainID, "phone-1", now)
	ep := relay.Endpoint{DomainID: r.DomainID, RelayID: r.RelayID, BaseURL: r.BaseURL, WebSocketURL: r.WSURL}
	grant, err := trust.SignGrant(p, signer, trust.Grant{GrantID: "grant-1", SubjectDeviceID: phone.Identity.DeviceID, Audience: host.Identity.DeviceID, ConfirmationThumbprint: phone.Identity.PublicKey.KID, Permissions: []string{iscplink.GrantPermission}, RelayConstraints: []string{r.RelayID}, NotBefore: now.Add(-time.Second), ExpiresAt: now.Add(time.Hour), RevocationEpoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "conn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, SocketFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	seen := make(chan string, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				st := socketwire.NewStream(c)
				if _, err := st.ReadFrame(context.Background()); err != nil {
					return
				}
				ok, _ := json.Marshal(socketwire.AttachResult{OK: true, Principal: &contract.Principal{DeviceID: phone.Identity.DeviceID}})
				if st.WriteFrame(context.Background(), ok) != nil {
					return
				}
				for {
					raw, err := st.ReadFrame(context.Background())
					if err != nil {
						return
					}
					f, _ := contract.Decode(raw)
					seen <- f.Op
					yes := true
					b, _ := contract.Encode(contract.Frame{Type: contract.FrameResponse, ID: f.ID, OK: &yes, Result: json.RawMessage(`{}`)})
					_ = st.WriteFrame(context.Background(), b)
				}
			}()
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var admitted []string
	conn := &Connector{opts: Options{StateDir: dir, Admit: func(dev consoleapi.DeviceRecord, f contract.Frame) *contract.Error {
		admitted = append(admitted, dev.DeviceID+" "+f.Op)
		if f.Op == contract.OpMCPDispatch {
			return contract.Errorf(contract.CodeUnauthorized, "refused by JingSi")
		}
		return nil
	}}, log: slog.Default(), directory: map[string]consoleapi.DeviceRecord{}}
	hostRelay, err := relay.NewClient(ep, host, nil, bind(t, r, host), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := iscplink.NewResponder(iscplink.ResponderConfig{Relay: hostRelay, Device: host, Signer: func() identity.DeviceIdentity { return signer.Identity },
		Directory: staticDirectory{"phone-1": {Identity: phone.Identity, Trusted: true, RevocationEpoch: 1, Class: "phone"}},
		OnSession: func(s *iscplink.PeerSession) { go conn.serveSession(ctx, s) }})
	if err != nil {
		t.Fatal(err)
	}
	go resp.Run(ctx, nil)

	phoneRelay, err := relay.NewClient(ep, phone, nil, bind(t, r, phone), nil)
	if err != nil {
		t.Fatal(err)
	}
	replies := make(chan contract.Frame, 8)
	ini, err := iscplink.NewInitiator(iscplink.InitiatorConfig{Relay: phoneRelay, Device: phone, Host: host.Identity, Grant: func(context.Context) (trust.Grant, error) { return grant, nil },
		OnFrame: func(b []byte) {
			if f, err := contract.Decode(b); err == nil {
				replies <- f
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	go ini.Run(ctx)
	wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	if err := ini.WaitReady(wctx); err != nil {
		t.Fatalf("not ready: %v\n%s", err, r.Log())
	}
	if err := ini.Send(wctx, []byte(`{"type":"request","id":"r1","op":"mcp.dispatch","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-replies:
		if f.ID != "r1" || f.OK == nil || *f.OK || f.Error == nil || f.Error.Code != contract.CodeUnauthorized {
			t.Fatalf("refused request answered with %+v", f)
		}
	case <-wctx.Done():
		t.Fatal("refused request got no answer")
	}
	if err := ini.Send(wctx, []byte(`{"type":"request","id":"r2","op":"ping","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case op := <-seen:
		if op != contract.OpPing {
			t.Fatalf("gateway saw %q first; the refused request leaked", op)
		}
	case <-wctx.Done():
		t.Fatal("admitted request never reached the gateway")
	}
	if len(admitted) != 2 || admitted[0] != "phone-1 mcp.dispatch" {
		t.Fatalf("admit calls %v", admitted)
	}
}
