package iscplink

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Infinimesh-ai/ISCP/pkg/iscp/crypto"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/envelope"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/identity"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/session"
)

// readyLink returns the two ends of one established session, as the
// initiator and the responder hold them after the handshake.
func readyLink(t *testing.T) (crypto.Provider, identity.Device, identity.Device, *secureState, *secureState) {
	t.Helper()
	p := crypto.NewProvider()
	now := time.Now().UTC()
	phone, err := identity.NewDevice(p, "domain-a", "phone-1", now)
	if err != nil {
		t.Fatal(err)
	}
	host, err := identity.NewDevice(p, "domain-a", "sparkclaw-host", now)
	if err != nil {
		t.Fatal(err)
	}
	hp, err := session.CreateHello(p, phone, "session-1", host.Identity.DeviceID, "grant-1", now)
	if err != nil {
		t.Fatal(err)
	}
	hh, err := session.CreateHello(p, host, "session-1", phone.Identity.DeviceID, "", now)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := session.Establish(p, hp, hh.Hello, phone.Identity, host.Identity)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := session.Establish(p, hh, hp.Hello, host.Identity, phone.Identity)
	if err != nil {
		t.Fatal(err)
	}
	rp, err := sp.CreateReady(p, phone)
	if err != nil {
		t.Fatal(err)
	}
	rh, err := sh.CreateReady(p, host)
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.VerifyReady(p, rh, host.Identity); err != nil {
		t.Fatal(err)
	}
	if err := sh.VerifyReady(p, rp, phone.Identity); err != nil {
		t.Fatal(err)
	}
	created := time.Now()
	return p, phone, host,
		&secureState{state: sp, relayID: "relay-a", created: created},
		&secureState{state: sh, relayID: "relay-a", created: created}
}

// forge returns env changed so that it no longer authenticates, with the
// sequence number left as it was.
func forge(env envelope.SecureEnvelope) envelope.SecureEnvelope {
	env.Route.Priority++
	return env
}

// A frame that fails authentication must not use up the sequence number of
// the genuine frame that follows it, in either direction of the link.
func TestForgedFrameDoesNotConsumeSequence(t *testing.T) {
	p, _, _, phone, host := readyLink(t)
	for _, dir := range []struct {
		name     string
		from, to *secureState
	}{{"host to phone", host, phone}, {"phone to host", phone, host}} {
		genuine, err := dir.from.seal(p, []byte("request"))
		if err != nil {
			t.Fatalf("%s: %v", dir.name, err)
		}
		if _, err := dir.to.open(p, forge(genuine)); err == nil {
			t.Fatalf("%s: the forged frame was accepted", dir.name)
		} else if envelope.IsReplay(err) {
			t.Fatalf("%s: an authentication failure was reported as a duplicate", dir.name)
		}
		got, err := dir.to.open(p, genuine)
		if err != nil || string(got) != "request" {
			t.Fatalf("%s: the forged frame used up the sequence number of the genuine one: %q %v", dir.name, got, err)
		}
	}
}

// A second copy of an accepted frame is reported as a duplicate, and the
// session goes on to carry later frames in both directions.
func TestDuplicateFrameIsDroppedAndSessionContinues(t *testing.T) {
	p, _, _, phone, host := readyLink(t)
	first, err := host.seal(p, []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := phone.open(p, first); err != nil || string(got) != "one" {
		t.Fatalf("first copy: %q %v", got, err)
	}
	if _, err := phone.open(p, first); !envelope.IsReplay(err) {
		t.Fatalf("second copy: want a duplicate rejection, got %v", err)
	}
	second, err := host.seal(p, []byte("two"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := phone.open(p, second); err != nil || string(got) != "two" {
		t.Fatalf("frame after the duplicate: %q %v", got, err)
	}
	back, err := phone.seal(p, []byte("reply"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := host.open(p, back); err != nil || string(got) != "reply" {
		t.Fatalf("reply after the duplicate: %q %v", got, err)
	}
}

// The device's receive path, as the Relay client calls it: a forged frame
// and a duplicate are both dropped without a callback, the genuine frames
// arrive once each and in order, and the session is kept.
func TestInitiatorReceiveDropsForgedAndDuplicateFrames(t *testing.T) {
	p, phoneDev, hostDev, phone, host := readyLink(t)
	var got []string
	ini := &Initiator{
		cfg: InitiatorConfig{Device: phoneDev, Host: hostDev.Identity, OnFrame: func(b []byte) {
			got = append(got, string(b))
		}},
		provider: p,
		current:  phone,
		sessID:   "session-1",
		kick:     make(chan struct{}, 1),
	}
	deliver := func(env envelope.SecureEnvelope) {
		t.Helper()
		raw, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		ini.receive(raw)
	}
	one, err := host.seal(p, []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	two, err := host.seal(p, []byte("two"))
	if err != nil {
		t.Fatal(err)
	}
	deliver(forge(one)) // arrives first, same sequence number as "one"
	deliver(one)
	deliver(one) // the Relay delivers it again
	deliver(two)
	deliver(forge(two)) // arrives after the frame it copies
	if len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Fatalf("frames delivered to the application: %q", got)
	}
	ini.mu.Lock()
	kept := ini.current == phone && ini.sessID == "session-1"
	ini.mu.Unlock()
	if !kept {
		t.Fatal("the session was dropped")
	}
	select {
	case <-ini.kick:
		t.Fatal("a new handshake was requested")
	default:
	}
}
