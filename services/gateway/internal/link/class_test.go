package link

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// The Gateway enforces the class rule of every operation, whatever the
// device claims: a service reaches only ping, device.describe and
// mcp.dispatch; the clients reach everything but mcp.dispatch.
func TestClassRestrictionsEveryOperation(t *testing.T) {
	svc := NewService()
	for _, op := range contract.Operations() {
		svc.Handle(op.Name, func(context.Context, *Request) (any, error) { return map[string]bool{"ok": true}, nil })
	}
	all := contract.Conditions{BrowserSurface: true, Attachments: true, Microphone: true, Screen: contract.ScreenLarge}
	serviceOps := []string{contract.OpPing, contract.OpDeviceDescribe, contract.OpMCPDispatch}
	for _, class := range []string{contract.ClassDesktop, contract.ClassPhone, contract.ClassWatch, contract.ClassService, "", "sparkclaw"} {
		p := Principal{Principal: contract.Principal{OwnerID: "o", DeviceID: "d", Class: class}, Conditions: all, Profile: contract.ProfileDuplex}
		for _, op := range contract.Operations() {
			want := contract.ClientClass(class) && op.Name != contract.OpMCPDispatch
			if class == contract.ClassService {
				want = slices.Contains(serviceOps, op.Name)
			}
			resp := svc.Dispatch(context.Background(), p, contract.Frame{Type: contract.FrameRequest, ID: "c1", Op: op.Name})
			ok := resp.OK != nil && *resp.OK
			if ok != want {
				t.Errorf("%s by %q: ok=%v, want %v (%v)", op.Name, class, ok, want, resp.Error)
				continue
			}
			if !want && (resp.Error == nil || resp.Error.Code != contract.CodeUnsupportedCapability || resp.Error.Reason != contract.ReasonClassNotAllowed) {
				t.Errorf("%s by %q: refusal %+v", op.Name, class, resp.Error)
			}
		}
		features := svc.Features(class, all, contract.ProfileDuplex)
		for _, f := range features {
			def, _ := contract.LookupOperation(f)
			if !def.AllowsClass(class) {
				t.Errorf("%q is offered %s", class, f)
			}
		}
	}
	if got := svc.Features(contract.ClassService, contract.Conditions{}, contract.ProfilePull); !slices.Equal(got, []string{contract.OpDeviceDescribe, contract.OpMCPDispatch, contract.OpPing}) {
		t.Fatalf("service features %v", got)
	}
}

// A service's hello is answered with its three operations, and whatever
// conditions it claims are cleared.
func TestServiceHelloClearsConditions(t *testing.T) {
	svc := NewService()
	for _, op := range contract.Operations() {
		svc.Handle(op.Name, func(context.Context, *Request) (any, error) { return nil, nil })
	}
	opened := make(chan *Conn, 1)
	svc.OnOpen(func(c *Conn) { opened <- c })
	st := &chanStream{in: make(chan []byte, 8), out: make(chan []byte, 8), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = svc.Serve(ctx, Principal{Principal: contract.Principal{OwnerID: "o", DeviceID: "svc", Class: contract.ClassService}}, st)
	}()
	hello := contract.Frame{Type: contract.FrameHello, ID: "h", Hello: &contract.Hello{Versions: []string{contract.Version}, Profile: contract.ProfileDuplex, Device: &contract.Device{Class: contract.ClassService, Conditions: contract.Conditions{BrowserSurface: true, Attachments: true, Microphone: true}}, Reverse: []string{"browser.controller.status"}}}
	raw, _ := contract.Encode(hello)
	st.in <- raw
	var reply contract.Frame
	select {
	case b := <-st.out:
		reply, _ = contract.Decode(b)
	case <-time.After(5 * time.Second):
		t.Fatal("no hello reply")
	}
	if reply.Hello == nil || !slices.Equal(reply.Hello.Features, []string{contract.OpDeviceDescribe, contract.OpMCPDispatch, contract.OpPing}) || len(reply.Hello.Reverse) != 0 {
		t.Fatalf("service hello %+v", reply.Hello)
	}
	c := <-opened
	if c.Principal.Conditions != (contract.Conditions{}) || c.ID == "" {
		t.Fatalf("service connection %+v id=%q", c.Principal.Conditions, c.ID)
	}
}
