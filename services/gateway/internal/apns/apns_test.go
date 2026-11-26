package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestLoadKeyReadsAPKCS8P8File(t *testing.T) {
	key := testKey(t)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "AuthKey.p8")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadKey(path)
	if err != nil || !loaded.Equal(key) {
		t.Fatalf("loaded %v %v", loaded, err)
	}
	if _, err := ParseKey([]byte("not pem")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestSignTokenVerifiesWithThePublicKey(t *testing.T) {
	key := testKey(t)
	at := time.Unix(1_800_000_000, 0)
	token, err := SignToken(key, "KEY1234567", "TEAM123456", at)
	if err != nil {
		t.Fatal(err)
	}
	header, claims, err := VerifyToken(token, &key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if header["alg"] != "ES256" || header["kid"] != "KEY1234567" {
		t.Fatalf("header %v", header)
	}
	if claims["iss"] != "TEAM123456" || claims["iat"] != float64(at.Unix()) {
		t.Fatalf("claims %v", claims)
	}
	other := testKey(t)
	if _, _, err := VerifyToken(token, &other.PublicKey); err == nil {
		t.Fatal("verified with the wrong key")
	}
}

func TestSignerReusesTheTokenUntilTheRefreshInterval(t *testing.T) {
	key := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	signer := NewSigner(key, "K", "T", func() time.Time { return now })
	first, err := signer.Token()
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(TokenRefresh - time.Second)
	if again, _ := signer.Token(); again != first {
		t.Fatal("token re-signed before the refresh interval")
	}
	now = now.Add(2 * time.Second)
	refreshed, _ := signer.Token()
	if refreshed == first {
		t.Fatal("token not refreshed")
	}
	_, claims, err := VerifyToken(refreshed, &key.PublicKey)
	if err != nil || claims["iat"] != float64(now.Unix()) {
		t.Fatalf("refreshed claims %v %v", claims, err)
	}
	if TokenRefresh > 50*time.Minute {
		t.Fatal("refresh interval exceeds 50 minutes")
	}
	signer.Invalidate()
	if again, _ := signer.Token(); again == refreshed {
		// Same second, same claims: ECDSA signatures still differ.
		t.Fatal("invalidated token reused")
	}
}

type recorded struct {
	path   string
	header http.Header
	body   string
}

func TestClientSendsHeadersAndPayloadByEnvironment(t *testing.T) {
	key := testKey(t)
	var mu sync.Mutex
	var got []recorded
	status, reason := http.StatusOK, ""
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, recorded{path: r.URL.Path, header: r.Header.Clone(), body: string(body)})
		st, rs := status, reason
		mu.Unlock()
		if r.ProtoMajor != 2 {
			t.Errorf("protocol %s, want HTTP/2", r.Proto)
		}
		w.WriteHeader(st)
		if rs != "" {
			_, _ = io.WriteString(w, `{"reason":"`+rs+`"}`)
		}
	})
	prod := httptest.NewUnstartedServer(handler)
	prod.EnableHTTP2 = true
	prod.StartTLS()
	defer prod.Close()
	sandbox := httptest.NewUnstartedServer(handler)
	sandbox.EnableHTTP2 = true
	sandbox.StartTLS()
	defer sandbox.Close()

	client := &Client{Signer: NewSigner(key, "KID", "TEAM", nil), HTTP: prod.Client(), ProductionURL: prod.URL, SandboxURL: sandbox.URL}
	token := strings.Repeat("ab", 32)
	n := Notification{Token: token, Environment: EnvironmentProduction, Topic: "ai.infinimesh.JingSi", PushType: PushTypeAlert, CollapseID: "s_1", Payload: []byte(`{"aps":{}}`)}
	if err := client.Send(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	// The sandbox server's certificate differs; trust both.
	client.HTTP = sandbox.Client()
	n.Environment = EnvironmentSandbox
	n.PushType = PushTypeLiveActivity
	n.Topic = "ai.infinimesh.JingSi.push-type.liveactivity"
	n.CollapseID = ""
	if err := client.Send(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("requests %d", len(got))
	}
	first := got[0]
	if first.path != "/3/device/"+token || first.body != `{"aps":{}}` {
		t.Fatalf("first request %+v", first)
	}
	if first.header.Get("apns-topic") != "ai.infinimesh.JingSi" || first.header.Get("apns-push-type") != "alert" || first.header.Get("apns-priority") != "10" || first.header.Get("apns-collapse-id") != "s_1" {
		t.Fatalf("headers %v", first.header)
	}
	auth := first.header.Get("authorization")
	if !strings.HasPrefix(auth, "bearer ") {
		t.Fatalf("authorization %q", auth)
	}
	if _, claims, err := VerifyToken(strings.TrimPrefix(auth, "bearer "), &key.PublicKey); err != nil || claims["iss"] != "TEAM" {
		t.Fatalf("provider token %v %v", claims, err)
	}
	second := got[1]
	if second.header.Get("apns-push-type") != "liveactivity" || second.header.Get("apns-topic") != "ai.infinimesh.JingSi.push-type.liveactivity" || second.header.Get("apns-collapse-id") != "" {
		t.Fatalf("sandbox headers %v", second.header)
	}

	mu.Lock()
	status, reason = http.StatusGone, "Unregistered"
	mu.Unlock()
	err := client.Send(context.Background(), n)
	if !IsUnregistered(err) {
		t.Fatalf("410: %v", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatal("error carries the device token")
	}
	mu.Lock()
	status, reason = http.StatusBadRequest, "BadDeviceToken"
	mu.Unlock()
	if err := client.Send(context.Background(), n); !IsUnregistered(err) {
		t.Fatalf("BadDeviceToken: %v", err)
	}
	mu.Lock()
	status, reason = http.StatusTooManyRequests, "TooManyRequests"
	mu.Unlock()
	if err := client.Send(context.Background(), n); err == nil || IsUnregistered(err) {
		t.Fatalf("429: %v", err)
	}
	prod.Close()
	client.HTTP = prod.Client()
	n.Environment = EnvironmentProduction
	err = client.Send(context.Background(), n)
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("transport error %v", err)
	}
	if err := client.Send(context.Background(), Notification{Token: token, Environment: "staging", Topic: "x", PushType: PushTypeAlert}); err == nil {
		t.Fatal("unknown environment accepted")
	}
}
