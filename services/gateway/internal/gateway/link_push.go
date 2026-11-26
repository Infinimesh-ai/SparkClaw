package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/apns"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// Push delivery to link phones: a device registers its APNs token (and,
// per conversation, an ActivityKit token); when a run it follows finishes,
// the backend sends a notification that carries only localization keys,
// the conversation id and, if the device allowed it, the conversation
// title. Message text, tool arguments and account data never leave.

const (
	linkPushFile             = "push.json"
	linkPushTimeout          = 20 * time.Second
	linkPushMaxActivities    = 16
	linkPushTitleRunes       = 100
	linkPushDismissAfter     = 15 * time.Minute
	linkPushTitleLocKey      = "jingsi.push.title"
	linkPushThreadID         = "jingsi.run"
	linkPushLiveActivitySufx = ".push-type.liveactivity"
)

// linkPushSender delivers one notification; *apns.Client implements it.
type linkPushSender interface {
	Send(ctx context.Context, n apns.Notification) error
}

type linkPushActivity struct {
	Token     string    `json:"token"`
	StartedAt float64   `json:"started_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type linkPushRecord struct {
	OwnerID     string                      `json:"owner_id"`
	Token       string                      `json:"token,omitempty"`
	Environment string                      `json:"environment,omitempty"`
	Topic       string                      `json:"topic,omitempty"`
	Titles      bool                        `json:"titles,omitempty"`
	UpdatedAt   time.Time                   `json:"updated_at"`
	Activities  map[string]linkPushActivity `json:"activities,omitempty"`
}

func (r linkPushRecord) clone() linkPushRecord {
	activities := make(map[string]linkPushActivity, len(r.Activities))
	for k, v := range r.Activities {
		activities[k] = v
	}
	r.Activities = activities
	return r
}

func (r linkPushRecord) empty() bool {
	return r.Token == "" && len(r.Activities) == 0 && (r.Topic == "" || r.Environment == "")
}

type linkPushState struct {
	Version int                       `json:"version"`
	Devices map[string]linkPushRecord `json:"devices"`
}

// linkPushRegistry keeps push registrations per link device in a 0600
// file in the link state directory, so they survive a restart.
type linkPushRegistry struct {
	mu      sync.Mutex
	path    string
	devices map[string]linkPushRecord
	now     func() time.Time
}

func openLinkPushRegistry(path string) (*linkPushRegistry, error) {
	r := &linkPushRegistry{path: path, devices: map[string]linkPushRecord{}, now: time.Now}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	var state linkPushState
	if err := json.Unmarshal(raw, &state); err != nil {
		// A corrupt file only loses registrations; devices register again
		// on their next connection.
		slog.Warn("link push registrations unreadable; starting empty", "error", err)
		return r, nil
	}
	for id, rec := range state.Devices {
		r.devices[id] = rec.clone()
	}
	return r, nil
}

func (r *linkPushRegistry) persistLocked() error {
	return link.WriteJSONAtomic(r.path, linkPushState{Version: 1, Devices: r.devices})
}

// update applies fn to the device's record (zero when missing) and
// persists the result; an empty record is removed.
func (r *linkPushRegistry) update(deviceID string, fn func(*linkPushRecord) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	previous, existed := r.devices[deviceID]
	rec := previous.clone()
	if err := fn(&rec); err != nil {
		return err
	}
	rec.UpdatedAt = r.now().UTC()
	if rec.empty() {
		delete(r.devices, deviceID)
	} else {
		r.devices[deviceID] = rec
	}
	if err := r.persistLocked(); err != nil {
		if existed {
			r.devices[deviceID] = previous
		} else {
			delete(r.devices, deviceID)
		}
		return err
	}
	return nil
}

func (r *linkPushRegistry) get(deviceID string) (linkPushRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.devices[deviceID]
	return rec.clone(), ok
}

func (r *linkPushRegistry) forgetDevice(deviceID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.devices[deviceID]; !ok {
		return
	}
	delete(r.devices, deviceID)
	if err := r.persistLocked(); err != nil {
		slog.Warn("link push registration removal not persisted", "device", deviceID, "error", err)
	}
}

// forgetToken drops the device's alert token if it is still token.
func (r *linkPushRegistry) forgetToken(deviceID, token string) {
	_ = r.update(deviceID, func(rec *linkPushRecord) error {
		if rec.Token == token {
			rec.Token = ""
		}
		return nil
	})
}

// forgetActivity drops one conversation's activity token if it is still
// token.
func (r *linkPushRegistry) forgetActivity(deviceID, sessionID, token string) {
	_ = r.update(deviceID, func(rec *linkPushRecord) error {
		if a, ok := rec.Activities[sessionID]; ok && a.Token == token {
			delete(rec.Activities, sessionID)
		}
		return nil
	})
}

// forgetSession drops every activity token of a deleted conversation.
func (r *linkPushRegistry) forgetSession(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := false
	for id, rec := range r.devices {
		if _, ok := rec.Activities[sessionID]; !ok {
			continue
		}
		rec = rec.clone()
		delete(rec.Activities, sessionID)
		if rec.empty() {
			delete(r.devices, id)
		} else {
			r.devices[id] = rec
		}
		changed = true
	}
	if changed {
		if err := r.persistLocked(); err != nil {
			slog.Warn("link push activity removal not persisted", "error", err)
		}
	}
}

// linkPushToken normalizes a hex APNs token: empty, or 64 to 200 hex
// characters.
func linkPushToken(raw string) (string, bool) {
	token := strings.ToLower(strings.TrimSpace(raw))
	if token == "" {
		return "", true
	}
	if len(token) < 64 || len(token) > 200 {
		return "", false
	}
	for _, c := range token {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return token, true
}

// linkPushTopic accepts a bundle identifier such as ai.infinimesh.JingSi.
func linkPushTopic(topic string) bool {
	if len(topic) == 0 || len(topic) > 155 || !strings.Contains(topic, ".") || strings.Contains(topic, ".push-type.") {
		return false
	}
	for _, part := range strings.Split(topic, ".") {
		if part == "" {
			return false
		}
		for _, c := range part {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

func linkPushEnvironment(env string) bool {
	return env == contract.PushEnvironmentSandbox || env == contract.PushEnvironmentProduction
}

func (s *Server) linkPushDelivery() string {
	if s.link != nil && s.link.pushSender != nil {
		return contract.PushDeliveryAPNs
	}
	return contract.PushDeliveryUnconfigured
}

func linkPushDeviceID(req *link.Request) (string, error) {
	id := req.Principal.DeviceID
	if id == "" || id == "*" {
		return "", link.Errorf(contract.CodeUnauthorized, "a device identity is required")
	}
	return id, nil
}

func linkPushStoreError(err error) error {
	slog.Warn("link push registration not persisted", "error", err)
	return &contract.Error{Code: contract.CodeBackendUnavailable, Message: "push registration could not be saved", Retryable: true}
}

func (s *Server) linkDevicePushRegister(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.DevicePushRegisterParams](req)
	if err != nil {
		return nil, err
	}
	deviceID, err := linkPushDeviceID(req)
	if err != nil {
		return nil, err
	}
	token, ok := linkPushToken(p.Token)
	if !ok {
		return nil, link.Errorf(contract.CodeInvalidRequest, "token must be 64 to 200 hex characters, or empty to unregister")
	}
	env, topic := strings.TrimSpace(p.Environment), strings.TrimSpace(p.Topic)
	if token != "" || env != "" {
		if !linkPushEnvironment(env) {
			return nil, link.Errorf(contract.CodeInvalidRequest, "environment must be sandbox or production")
		}
	}
	if token != "" || topic != "" {
		if !linkPushTopic(topic) {
			return nil, link.Errorf(contract.CodeInvalidRequest, "topic must be the app's bundle identifier")
		}
	}
	if s.link == nil || s.link.push == nil {
		return nil, link.Errorf(contract.CodeUnsupportedCapability, "push is not available")
	}
	err = s.link.push.update(deviceID, func(rec *linkPushRecord) error {
		rec.OwnerID = req.Principal.OwnerID
		rec.Token = token
		rec.Titles = p.Titles
		if env != "" {
			rec.Environment = env
		}
		if topic != "" {
			rec.Topic = topic
		}
		return nil
	})
	if err != nil {
		return nil, linkPushStoreError(err)
	}
	return contract.DevicePushResult{Registered: token != "", Delivery: s.linkPushDelivery()}, nil
}

func (s *Server) linkDevicePushActivity(ctx context.Context, req *link.Request) (any, error) {
	p, err := link.DecodeParams[contract.DevicePushActivityParams](req)
	if err != nil {
		return nil, err
	}
	deviceID, err := linkPushDeviceID(req)
	if err != nil {
		return nil, err
	}
	sessionID := strings.TrimSpace(p.SessionID)
	if sessionID == "" {
		return nil, link.Errorf(contract.CodeInvalidRequest, "session_id is required")
	}
	token, ok := linkPushToken(p.Token)
	if !ok {
		return nil, link.Errorf(contract.CodeInvalidRequest, "token must be 64 to 200 hex characters, or empty to remove")
	}
	if s.link == nil || s.link.push == nil {
		return nil, link.Errorf(contract.CodeUnsupportedCapability, "push is not available")
	}
	if token == "" {
		// Removing needs no ownership check: the conversation may already
		// be gone, and only this device's own entry is touched.
		if err := s.link.push.update(deviceID, func(rec *linkPushRecord) error {
			delete(rec.Activities, sessionID)
			return nil
		}); err != nil {
			return nil, linkPushStoreError(err)
		}
		return contract.DevicePushResult{Registered: false, Delivery: s.linkPushDelivery()}, nil
	}
	if math.IsNaN(p.StartedAt) || math.IsInf(p.StartedAt, 0) || p.StartedAt <= 0 || p.StartedAt > 1e10 {
		return nil, link.Errorf(contract.CodeInvalidRequest, "started_at must be the activity start in seconds since 2001-01-01")
	}
	sess, err := s.linkOwnedSession(ctx, req, sessionID)
	if err != nil {
		return nil, err
	}
	err = s.link.push.update(deviceID, func(rec *linkPushRecord) error {
		if rec.Topic == "" || rec.Environment == "" {
			return link.Errorf(contract.CodeInvalidRequest, "register the device with device.push.register first")
		}
		rec.OwnerID = req.Principal.OwnerID
		if rec.Activities == nil {
			rec.Activities = map[string]linkPushActivity{}
		}
		rec.Activities[sess.ID] = linkPushActivity{Token: token, StartedAt: p.StartedAt, UpdatedAt: time.Now().UTC()}
		for len(rec.Activities) > linkPushMaxActivities {
			oldest := ""
			for id, a := range rec.Activities {
				if oldest == "" || a.UpdatedAt.Before(rec.Activities[oldest].UpdatedAt) {
					oldest = id
				}
			}
			delete(rec.Activities, oldest)
		}
		return nil
	})
	if err != nil {
		var cerr *contract.Error
		if errors.As(err, &cerr) {
			return nil, cerr
		}
		return nil, linkPushStoreError(err)
	}
	return contract.DevicePushResult{Registered: true, Delivery: s.linkPushDelivery()}, nil
}

// linkPushKind maps a finished run state to the notification it causes;
// "" means none (cancelled, idle, still running).
func linkPushKind(state string) string {
	switch state {
	case contract.RunCompleted:
		return "completed"
	case contract.RunFailed, contract.RunBlocked:
		return "failed"
	case contract.RunApprovalPending:
		return "approval"
	}
	return ""
}

// linkPushRunFinished notifies the devices following a finished run. It
// never blocks the caller: delivery runs in the background with a timeout.
func (s *Server) linkPushRunFinished(sessionID string, status contract.RunStatus) {
	rt := s.link
	if rt == nil || rt.push == nil || rt.pushSender == nil {
		return
	}
	kind := linkPushKind(status.State)
	if kind == "" {
		return
	}
	rt.pushWG.Add(1)
	go func() {
		defer rt.pushWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), linkPushTimeout)
		defer cancel()
		s.linkDeliverRunPush(ctx, rt, sessionID, kind)
	}()
}

func (s *Server) linkDeliverRunPush(ctx context.Context, rt *linkRuntime, sessionID, kind string) {
	header, found, err := s.store.SessionHeader(ctx, sessionID)
	if err != nil || !found || header.Hidden || header.OriginDeviceID == "" || sessionOwnerID(header) != rt.opts.OwnerID {
		return
	}
	// A device sees only the conversations created on it (design 4.4), so
	// the conversation's origin is the one device that may hear of it.
	deviceID := header.OriginDeviceID
	rec, ok := rt.push.get(deviceID)
	if !ok || rec.OwnerID != rt.opts.OwnerID {
		return
	}
	if _, trusted := rt.directory.Lookup(deviceID); !trusted {
		rt.push.forgetDevice(deviceID)
		return
	}
	title := ""
	if rec.Titles {
		title = linkPushTitle(header.Title)
	}
	if rec.Token != "" && rec.Topic != "" {
		payload, err := linkAlertPayload(sessionID, kind, title)
		if err == nil {
			err = rt.pushSender.Send(ctx, apns.Notification{Token: rec.Token, Environment: rec.Environment, Topic: rec.Topic, PushType: apns.PushTypeAlert, Priority: 10, CollapseID: linkPushCollapseID(sessionID), Payload: payload})
		}
		switch {
		case apns.IsUnregistered(err):
			rt.push.forgetToken(deviceID, rec.Token)
			slog.Info("link push token unregistered", "device", deviceID)
		case err != nil:
			slog.Warn("link push not delivered", "device", deviceID, "type", apns.PushTypeAlert, "error", err)
		}
	}
	if activity, ok := rec.Activities[sessionID]; ok && rec.Topic != "" {
		payload, err := linkActivityEndPayload(kind, title, activity.StartedAt, time.Now())
		if err == nil {
			err = rt.pushSender.Send(ctx, apns.Notification{Token: activity.Token, Environment: rec.Environment, Topic: rec.Topic + linkPushLiveActivitySufx, PushType: apns.PushTypeLiveActivity, Priority: 10, Payload: payload})
		}
		if err != nil && !apns.IsUnregistered(err) {
			slog.Warn("link push not delivered", "device", deviceID, "type", apns.PushTypeLiveActivity, "error", err)
			return
		}
		// The activity ended (or its token is gone): forget it.
		rt.push.forgetActivity(deviceID, sessionID, activity.Token)
	}
}

func linkPushTitle(title string) string {
	title = strings.TrimSpace(title)
	if utf8.RuneCountInString(title) <= linkPushTitleRunes {
		return title
	}
	return string([]rune(title)[:linkPushTitleRunes]) + "…"
}

// linkPushCollapseID is the session id; APNs limits it to 64 bytes.
func linkPushCollapseID(sessionID string) string {
	if len(sessionID) <= 64 {
		return sessionID
	}
	return ""
}

func linkAlertPayload(sessionID, kind, title string) ([]byte, error) {
	alert := map[string]any{"loc-key": "jingsi.push." + kind}
	if title != "" {
		alert["title"] = title
	} else {
		alert["title-loc-key"] = linkPushTitleLocKey
	}
	return json.Marshal(map[string]any{
		"aps":            map[string]any{"alert": alert, "sound": "default", "thread-id": linkPushThreadID},
		"jingsi_session": sessionID,
	})
}

func linkActivityEndPayload(kind, title string, startedAt float64, now time.Time) ([]byte, error) {
	var titleValue any
	if title != "" {
		titleValue = title
	}
	aps := map[string]any{
		"timestamp":     now.Unix(),
		"event":         "end",
		"content-state": map[string]any{"status": kind, "title": titleValue, "startedAt": startedAt},
	}
	if kind != "approval" {
		aps["dismissal-date"] = now.Add(linkPushDismissAfter).Unix()
	}
	return json.Marshal(map[string]any{"aps": aps})
}

// linkAPNSSender builds the APNs sender from the configuration, or nil when
// pushes are not configured.
func (s *Server) linkAPNSSender() linkPushSender {
	file := strings.TrimSpace(s.cfg.Gateway.APNSKeyFile)
	keyID := strings.TrimSpace(s.cfg.Gateway.APNSKeyID)
	teamID := strings.TrimSpace(s.cfg.Gateway.APNSTeamID)
	if file == "" && keyID == "" && teamID == "" {
		return nil
	}
	if file == "" || keyID == "" || teamID == "" {
		slog.Warn("APNs pushes are off: SPARKCLAW_APNS_KEY_FILE, SPARKCLAW_APNS_KEY_ID and SPARKCLAW_APNS_TEAM_ID are all required")
		return nil
	}
	key, err := apns.LoadKey(file)
	if err != nil {
		slog.Warn("APNs pushes are off: the auth key could not be read", "error", err)
		return nil
	}
	return apns.NewClient(apns.NewSigner(key, keyID, teamID, nil))
}
