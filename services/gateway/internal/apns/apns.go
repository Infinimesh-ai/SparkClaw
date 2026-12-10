// Package apns sends Apple Push Notification service requests with
// token-based (ES256 JWT) provider authentication, using only the standard
// library. HTTP/2 is negotiated automatically over TLS.
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// defaultHTTPClient bounds a send when the caller supplies no client; the
// shared http.DefaultClient has no timeout and could hang a push forever.
var defaultHTTPClient = &http.Client{Timeout: 30 * time.Second}

// Hosts of the two APNs environments.
const (
	ProductionURL = "https://api.push.apple.com"
	SandboxURL    = "https://api.sandbox.push.apple.com"
)

// Environments a device token belongs to.
const (
	EnvironmentProduction = "production"
	EnvironmentSandbox    = "sandbox"
)

// Push types used by this backend.
const (
	PushTypeAlert        = "alert"
	PushTypeLiveActivity = "liveactivity"
)

// TokenRefresh is how long one provider token is reused. Apple rejects
// tokens older than one hour and throttles refreshes more often than every
// twenty minutes.
const TokenRefresh = 40 * time.Minute

// LoadKey reads an APNs auth key (.p8, PKCS#8 PEM holding a P-256 key).
func LoadKey(path string) (*ecdsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseKey(raw)
}

// ParseKey parses an APNs auth key in PKCS#8 PEM form.
func ParseKey(raw []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("apns: key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if ec, ecErr := x509.ParseECPrivateKey(block.Bytes); ecErr == nil {
			parsed = ec
		} else {
			return nil, fmt.Errorf("apns: parse key: %w", err)
		}
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("apns: key must be an ECDSA P-256 key")
	}
	return key, nil
}

// Signer issues ES256 provider tokens and caches each for TokenRefresh.
type Signer struct {
	key    *ecdsa.PrivateKey
	keyID  string
	teamID string
	now    func() time.Time

	mu      sync.Mutex
	token   string
	issued  time.Time
	refresh time.Duration
}

// NewSigner builds a signer. now may be nil.
func NewSigner(key *ecdsa.PrivateKey, keyID, teamID string, now func() time.Time) *Signer {
	if now == nil {
		now = time.Now
	}
	return &Signer{key: key, keyID: keyID, teamID: teamID, now: now, refresh: TokenRefresh}
}

// Token returns the current provider token, signing a new one when the
// cached one is older than the refresh interval.
func (s *Signer) Token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.token != "" && now.Sub(s.issued) < s.refresh && !now.Before(s.issued) {
		return s.token, nil
	}
	token, err := SignToken(s.key, s.keyID, s.teamID, now)
	if err != nil {
		return "", err
	}
	s.token, s.issued = token, now
	return token, nil
}

// Invalidate drops the cached token, for example after APNs answered
// ExpiredProviderToken.
func (s *Signer) Invalidate() {
	s.mu.Lock()
	s.token = ""
	s.mu.Unlock()
}

// SignToken signs one ES256 JWT: header {alg: ES256, kid}, claims {iss, iat}.
func SignToken(key *ecdsa.PrivateKey, keyID, teamID string, now time.Time) (string, error) {
	if key == nil || keyID == "" || teamID == "" {
		return "", errors.New("apns: key, key id and team id are required")
	}
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": keyID})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": teamID, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	r, sv, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig), nil
}

// VerifyToken checks an ES256 JWT against pub and returns its claims. It
// exists for tests and diagnostics.
func VerifyToken(token string, pub *ecdsa.PublicKey) (header, claims map[string]any, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, nil, errors.New("apns: token must have three parts")
	}
	enc := base64.RawURLEncoding
	sig, err := enc.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, nil, errors.New("apns: bad signature encoding")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, nil, errors.New("apns: signature does not verify")
	}
	for i, out := range []*map[string]any{&header, &claims} {
		raw, err := enc.DecodeString(parts[i])
		if err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, nil, err
		}
	}
	return header, claims, nil
}

// Notification is one push request.
type Notification struct {
	// Token is the device (or activity) token, hex.
	Token       string
	Environment string
	Topic       string
	PushType    string
	// Priority is 10 (immediate) or 5; 0 sends 10.
	Priority   int
	CollapseID string
	// Expiration, when set, lets APNs retry delivery until then.
	Expiration time.Time
	Payload    []byte
}

// Error is an APNs rejection.
type Error struct {
	Status int
	Reason string
}

func (e *Error) Error() string {
	return fmt.Sprintf("apns: status %d %s", e.Status, e.Reason)
}

// Unregistered reports whether the token is no longer valid and should be
// forgotten.
func (e *Error) Unregistered() bool {
	return e.Status == http.StatusGone || e.Reason == "BadDeviceToken" || e.Reason == "Unregistered"
}

// IsUnregistered reports whether err says the token should be forgotten.
func IsUnregistered(err error) bool {
	var apnsErr *Error
	return errors.As(err, &apnsErr) && apnsErr.Unregistered()
}

// Client sends notifications.
type Client struct {
	Signer *Signer
	HTTP   *http.Client
	// ProductionURL and SandboxURL override the APNs hosts (tests).
	ProductionURL string
	SandboxURL    string
}

// NewClient builds a client for the real APNs hosts.
func NewClient(signer *Signer) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = true
	return &Client{Signer: signer, HTTP: &http.Client{Transport: transport, Timeout: 20 * time.Second}, ProductionURL: ProductionURL, SandboxURL: SandboxURL}
}

func (c *Client) baseURL(environment string) (string, error) {
	switch environment {
	case EnvironmentProduction:
		return c.ProductionURL, nil
	case EnvironmentSandbox:
		return c.SandboxURL, nil
	}
	return "", fmt.Errorf("apns: unknown environment %q", environment)
}

// Send delivers one notification. A rejection is an *Error.
func (c *Client) Send(ctx context.Context, n Notification) error {
	base, err := c.baseURL(n.Environment)
	if err != nil {
		return err
	}
	if n.Token == "" || n.Topic == "" || n.PushType == "" {
		return errors.New("apns: token, topic and push type are required")
	}
	token, err := c.Signer.Token()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/3/device/"+n.Token, bytes.NewReader(n.Payload))
	if err != nil {
		return err
	}
	priority := n.Priority
	if priority == 0 {
		priority = 10
	}
	req.Header.Set("authorization", "bearer "+token)
	req.Header.Set("apns-topic", n.Topic)
	req.Header.Set("apns-push-type", n.PushType)
	req.Header.Set("apns-priority", strconv.Itoa(priority))
	req.Header.Set("content-type", "application/json")
	if n.CollapseID != "" {
		req.Header.Set("apns-collapse-id", n.CollapseID)
	}
	if !n.Expiration.IsZero() {
		req.Header.Set("apns-expiration", strconv.FormatInt(n.Expiration.Unix(), 10))
	}
	client := c.HTTP
	if client == nil {
		client = defaultHTTPClient
	}
	resp, err := client.Do(req)
	if err != nil {
		// The request URL holds the device token; never let it reach logs.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("apns: send: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var reason struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &reason)
	if reason.Reason == "ExpiredProviderToken" || reason.Reason == "InvalidProviderToken" {
		c.Signer.Invalidate()
	}
	return &Error{Status: resp.StatusCode, Reason: reason.Reason}
}
