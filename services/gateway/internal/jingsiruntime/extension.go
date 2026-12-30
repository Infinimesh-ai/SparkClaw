package jingsiruntime

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The app-chain extension of Runtime v1 (InfiniCenter decision 0054, draft).
// Everything here is optional: an execution shows the added events, states
// and fields only for the capabilities its submit declared.

// Capabilities a submit may declare in payload.capabilities.
const (
	CapabilityDelta         = "delta"
	CapabilityProgress      = "progress"
	CapabilityApproval      = "approval"
	CapabilityClarification = "clarification"
)

var supportedCapabilities = []string{CapabilityDelta, CapabilityProgress, CapabilityApproval, CapabilityClarification, CapabilityResultCard, CapabilityGoalRun, CapabilityBrowserPlacement, CapabilityResultScreenshot}

const (
	stateClarification        = "clarification_required"
	problemApprovalNotPending = "approval_not_pending"

	maxCapabilities         = 16
	maxContextMessages      = 64
	maxContextMessageRunes  = 16384
	maxContextAttachments   = 5
	maxObjectRefBytes       = 2048
	maxAttachmentNameRunes  = 255
	maxClientTimezoneBytes  = 64
	maxClarificationBytes   = 4096
	maxPendingApprovals     = 32
	maxApprovalTitleBytes   = 2048
	maxApprovalSummaryBytes = 4096
	maxApprovalsBytes       = 57344
	maxApprovalInputsBytes  = 65536
	// maxEventPageBytes keeps an event page inside the contract's response
	// bound with room for the envelope.
	maxEventPageBytes = 98304

	// MaxApprovalDetailBytes bounds Approval.Detail of one item.
	MaxApprovalDetailBytes = 16384
)

// ContextPackage is the conversation background JingSi selected for one
// task. SparkClaw reads it for that task only.
type ContextPackage struct {
	RecentMessages []ContextMessage    `json:"recent_messages,omitempty"`
	Attachments    []ContextAttachment `json:"attachments,omitempty"`
	ClientTimezone string              `json:"client_timezone,omitempty"`
	SessionRef     string              `json:"session_ref,omitempty"`
}

type ContextMessage struct {
	Role    string    `json:"role"`
	Content string    `json:"content"`
	At      time.Time `json:"at"`
}

type ContextAttachment struct {
	ObjectRef string `json:"object_ref"`
	Name      string `json:"name,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

// Approval is one pending item. The field names follow the link contract's
// approval; Detail carries the structured request without SparkClaw's
// session, run or tool-call keys.
type Approval struct {
	ID string `json:"id"`
	// Kind is empty for a permission to act. ApprovalKindBrowserHandoff asks
	// the owner to do a browser step themselves: approve means they did it,
	// reject ends the task, and neither permits any later action.
	Kind            string          `json:"kind,omitempty"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary,omitempty"`
	Risk            string          `json:"risk,omitempty"`
	Status          string          `json:"status"`
	ToolName        string          `json:"tool_name,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	Detail          json.RawMessage `json:"detail,omitempty"`
	DetailTruncated bool            `json:"detail_truncated,omitempty"`
}

type Clarification struct {
	Question string `json:"question"`
}

type ApprovalResolveRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct {
		ExecutionID    string          `json:"execution_id"`
		ApprovalID     string          `json:"approval_id"`
		IdempotencyKey string          `json:"idempotency_key"`
		Decision       string          `json:"decision"`
		Inputs         json.RawMessage `json:"inputs,omitempty"`
	} `json:"payload"`
}

func acceptedCapabilities(declared []string) []string {
	var accepted []string
	for _, capability := range supportedCapabilities {
		if slices.Contains(declared, capability) {
			accepted = append(accepted, capability)
		}
	}
	return accepted
}

// addCapabilities echoes the accepted capabilities to a caller that declared
// any; a plain v1 response carries no such field.
func addCapabilities(payload map[string]any, value *record) {
	if value.Submit != nil && len(value.Submit.Capabilities) > 0 {
		payload["capabilities"] = append([]string{}, value.Capabilities...)
	}
}

func (value *record) has(capability string) bool {
	return slices.Contains(value.Capabilities, capability)
}

// validateCapabilities accepts unknown names so a newer caller can declare
// more than this provider supports; the accepted set tells it which apply.
func validateCapabilities(values []string) error {
	if len(values) > maxCapabilities {
		return errors.New("too many capabilities")
	}
	for index, value := range values {
		if err := validateToken("capability", value, 128); err != nil {
			return err
		}
		if slices.Contains(values[:index], value) {
			return errors.New("capability is repeated")
		}
	}
	return nil
}

func validateContextPackage(value *ContextPackage) error {
	if value == nil {
		return nil
	}
	if len(value.RecentMessages) > maxContextMessages || len(value.Attachments) > maxContextAttachments {
		return errors.New("context package exceeds its item bounds")
	}
	for _, message := range value.RecentMessages {
		if message.Role != "user" && message.Role != "assistant" || message.At.IsZero() ||
			!boundedText(message.Content, maxContextMessageRunes) || strings.TrimSpace(message.Content) == "" {
			return errors.New("context message is invalid")
		}
	}
	for _, attachment := range value.Attachments {
		if err := validateToken("object ref", attachment.ObjectRef, maxObjectRefBytes); err != nil {
			return err
		}
		if !boundedText(attachment.Name, maxAttachmentNameRunes) || !boundedText(attachment.MediaType, 128) {
			return errors.New("context attachment is invalid")
		}
	}
	if zone := value.ClientTimezone; zone != "" {
		if len(zone) > maxClientTimezoneBytes || zone == "Local" {
			return errors.New("client timezone is invalid")
		}
		if _, err := time.LoadLocation(zone); err != nil {
			return errors.New("client timezone is invalid")
		}
	}
	if value.SessionRef != "" {
		return validateToken("session ref", value.SessionRef, 256)
	}
	return nil
}

func boundedText(value string, runes int) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0) && utf8.RuneCountInString(value) <= runes
}

// boundedApprovals keeps pending items inside the wire bounds, measured as
// they are serialized. An item whose detail does not fit is sent without it
// and says so; text shrinks before an item is left out.
func boundedApprovals(values []Approval) []Approval {
	out := make([]Approval, 0, min(len(values), maxPendingApprovals))
	total := 0
	for _, value := range values {
		if len(out) == maxPendingApprovals {
			break
		}
		if validateToken("approval id", value.ID, 256) != nil {
			continue
		}
		value.Title = boundedSummary(value.Title, maxApprovalTitleBytes)
		value.Summary = boundedSummary(value.Summary, maxApprovalSummaryBytes)
		if len(value.Detail) > MaxApprovalDetailBytes {
			value.Detail, value.DetailTruncated = nil, true
		}
		size := approvalSize(value)
		if total+size > maxApprovalsBytes && len(value.Detail) > 0 {
			value.Detail, value.DetailTruncated = nil, true
			size = approvalSize(value)
		}
		if total+size > maxApprovalsBytes {
			value.Title, value.Summary = boundedSummary(value.Title, 128), ""
			size = approvalSize(value)
		}
		total += size
		out = append(out, value)
	}
	return out
}

func approvalSize(value Approval) int {
	raw, err := json.Marshal(value)
	if err != nil {
		return maxApprovalsBytes + 1
	}
	return len(raw)
}

// compactInputs returns the canonical form of a submitted inputs object, or
// nil when it is absent.
func compactInputs(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if len(trimmed) > maxApprovalInputsBytes || trimmed[0] != '{' {
		return nil, errors.New("approval inputs are invalid")
	}
	// Re-encoding sorts the keys, so an equal retry compares equal.
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	return json.Marshal(decoded)
}
