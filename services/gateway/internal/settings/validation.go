package settings

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The checks on the inputs of the messaging binding and MCP access
// settings, whose business functions live with their controllers. Each
// returns nil or an InvalidError.

// CheckBindingID accepts a binding id that names one record, never a path.
func CheckBindingID(id string) error {
	if id != "" && len(id) <= 256 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "/\\?#\x00\r\n\t") {
		return nil
	}
	return invalid("binding id is invalid")
}

// CheckBindingFilter accepts the channel and status a binding list is
// filtered by; both may be empty.
func CheckBindingFilter(channel, status string) error {
	if channel != "" && channel != "weixin" && channel != "telegram" {
		return invalid("binding channel must be weixin or telegram")
	}
	switch status {
	case "", app.NotificationBindingStarting, app.NotificationBindingWaitingScan, app.NotificationBindingWaitingConfirm,
		app.NotificationBindingCredentialPending, app.NotificationBindingActive, app.NotificationBindingRevoking,
		app.NotificationBindingFailed, app.NotificationBindingExpired, app.NotificationBindingRevoked:
		return nil
	default:
		return invalid("binding status is invalid")
	}
}

// CheckBindingStart accepts starting a binding of channel: Weixin binds by
// scanning a QR code and takes no credential; Telegram takes a bot token.
func CheckBindingStart(channel, credentialSecret, botToken string) error {
	if channel != "weixin" && channel != "telegram" || channel == "weixin" && (credentialSecret != "" || botToken != "") {
		return invalid("binding channel must be weixin, without a credential, or telegram")
	}
	return nil
}

// CheckRecordID accepts the id of an MCP access ticket or binding.
func CheckRecordID(value string) error {
	if len(value) == 0 || len(value) > 256 {
		return invalid("record id is invalid")
	}
	for _, char := range value {
		if char != '-' && char != '_' && (char < '0' || char > '9') && (char < 'A' || char > 'Z') && (char < 'a' || char > 'z') {
			return invalid("record id is invalid")
		}
	}
	return nil
}

// CheckTicketRequest accepts the domain and lifetime of a new MCP access
// ticket; an empty domain is the configured one and a zero lifetime the
// default.
func CheckTicketRequest(domainID string, ttlSeconds int) error {
	if len(domainID) > 256 || strings.ContainsAny(domainID, "\x00\r\n") || ttlSeconds != 0 && (ttlSeconds < 60 || ttlSeconds > 86400) {
		return invalid("MCP access ticket request is invalid")
	}
	return nil
}
