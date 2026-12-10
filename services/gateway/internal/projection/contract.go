package projection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	ProtocolVersion = "agent.capability.v1"

	TypeResponse = "agent.response.v1"
	// Read-only phone projections (WS-5 Phase C): activities feed and the
	// home-screen snapshot, implemented in projection.go.
	TypeActivityList = "agent.activity.list.v1"
	TypeSnapshotGet  = "agent.snapshot.get.v1"
)

const (
	CodeInvalidRequest         = "invalid_request"
	CodeTemporarilyUnavailable = "temporarily_unavailable"
)

type Principal struct {
	OwnerID string
	ActorID string
	// DeviceID limits a link device's projections to the conversations
	// created on it (design 4.4). Empty for Bridge peers.
	DeviceID string
}

type Request struct {
	ProtocolVersion string          `json:"protocol_version"`
	Type            string          `json:"type"`
	RequestID       string          `json:"request_id"`
	EndpointID      string          `json:"endpoint_id"`
	SessionID       string          `json:"session_id,omitempty"`
	IdempotencyKey  string          `json:"idempotency_key,omitempty"`
	IssuedAt        time.Time       `json:"issued_at"`
	ExpiresAt       time.Time       `json:"expires_at"`
	Payload         json.RawMessage `json:"payload,omitempty"`
}

type Response struct {
	ProtocolVersion string       `json:"protocol_version"`
	Type            string       `json:"type"`
	RequestID       string       `json:"request_id"`
	EndpointID      string       `json:"endpoint_id"`
	SessionID       string       `json:"session_id,omitempty"`
	Status          string       `json:"status"`
	Operation       *Operation   `json:"operation,omitempty"`
	Result          any          `json:"result,omitempty"`
	Error           *BridgeError `json:"error,omitempty"`
	IssuedAt        time.Time    `json:"issued_at"`
}

type Operation struct {
	ID        string       `json:"id"`
	RequestID string       `json:"request_id,omitempty"`
	SessionID string       `json:"session_id"`
	RunID     string       `json:"run_id,omitempty"`
	State     string       `json:"state"`
	Result    any          `json:"result,omitempty"`
	Error     *BridgeError `json:"error,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
}

type BridgeError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (e *BridgeError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func DecodePayload(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("invalid request payload: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("invalid request payload: trailing JSON data")
	}
	return nil
}

func NewBridgeError(code, message string, retryable bool) *BridgeError {
	return &BridgeError{Code: code, Message: message, Retryable: retryable}
}

func NewResponse(req Request, status string, result any, operation *Operation, err *BridgeError, now time.Time) Response {
	return Response{
		ProtocolVersion: ProtocolVersion,
		Type:            TypeResponse,
		RequestID:       req.RequestID,
		EndpointID:      req.EndpointID,
		SessionID:       req.SessionID,
		Status:          status,
		Operation:       operation,
		Result:          result,
		Error:           err,
		IssuedAt:        now.UTC(),
	}
}
