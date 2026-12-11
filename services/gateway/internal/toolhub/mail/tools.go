package mail

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// ListPageSize is the fixed page of email.list. Larger sets are read page by
// page by the workflow's cursor iteration.
const ListPageSize = 20

const maxQueryRunes = 120

func send(h core.Host, b Backends, ctx context.Context, args map[string]any, sessionID string) (core.Result, error) {
	sender := b.MailSender()
	if sender == nil {
		return core.Result{}, coded(app.ToolErrorEmailProviderUnavailable, errors.New("Email sending is unavailable"))
	}
	owner, err := sessionOwner(h, ctx, sessionID, "Email sending requires an authenticated session", "Email session owner is unavailable")
	if err != nil {
		return core.Result{}, err
	}
	binding, err := runtimeBinding(args, "send_script_revision")
	if err != nil {
		return core.Result{}, err
	}
	result, err := sender.SendForOwner(ctx, owner, app.EmailSendRequest{
		Provider:                    core.StringArg(args, "provider", ""),
		Account:                     core.StringArg(args, "account", ""),
		Recipient:                   core.StringArg(args, "recipient", ""),
		Subject:                     core.StringArg(args, "subject", ""),
		Body:                        core.StringArg(args, "body", ""),
		InvocationID:                core.StringArg(args, "invocation_id", ""),
		BrowserCredentialGeneration: binding.generation,
		ProbeRevision:               binding.probe,
		ScriptRevision:              binding.script,
		SettingVersion:              binding.setting,
	})
	if err != nil {
		return core.Result{}, providerError(err)
	}
	return core.Result{Output: result}, nil
}

func read(h core.Host, b Backends, ctx context.Context, args map[string]any, sessionID string) (core.Result, error) {
	const invalid = "Email read binding or query is invalid"
	reader := b.MailReader()
	if reader == nil {
		return core.Result{}, coded(app.ToolErrorEmailProviderUnavailable, errors.New("Email reading is unavailable"))
	}
	if h.Repository() == nil || strings.TrimSpace(sessionID) == "" {
		return core.Result{}, coded(app.ToolErrorEmailInvalidInput, errors.New(invalid))
	}
	var sentMatch *app.EmailSentMatch
	if value, present := args["sent_match"]; present {
		raw, err := json.Marshal(value)
		if err == nil {
			sentMatch, err = app.DecodeEmailSentMatch(raw)
		}
		if err != nil {
			return core.Result{}, coded(app.ToolErrorEmailInvalidInput, errors.New(invalid))
		}
	}
	owner, err := sessionOwner(h, ctx, sessionID, invalid, invalid)
	if err != nil {
		return core.Result{}, err
	}
	binding, err := runtimeBinding(args, "read_script_revision")
	if err != nil {
		return core.Result{}, err
	}
	result, err := reader.ReadForOwner(ctx, owner, app.EmailReadRequest{
		Provider: core.StringArg(args, "provider", ""), Account: core.StringArg(args, "account", ""), InvocationID: core.StringArg(args, "invocation_id", ""),
		BrowserCredentialGeneration: binding.generation, ProbeRevision: binding.probe, ScriptRevision: binding.script, SettingVersion: binding.setting,
		SentMatch: sentMatch,
	})
	if err != nil {
		return core.Result{}, providerError(err)
	}
	return core.Result{Output: result}, nil
}

func list(h core.Host, b Backends, ctx context.Context, args map[string]any, sessionID string) (core.Result, error) {
	const invalid = "Email list binding is invalid"
	lister := b.MailLister()
	if lister == nil {
		return core.Result{}, coded(app.ToolErrorEmailProviderUnavailable, errors.New("Synchronized mail is unavailable"))
	}
	owner, err := sessionOwner(h, ctx, sessionID, invalid, invalid)
	if err != nil {
		return core.Result{}, err
	}
	query := strings.TrimSpace(core.StringArg(args, "query", ""))
	if utf8.RuneCountInString(query) > maxQueryRunes {
		return core.Result{}, coded(app.ToolErrorEmailInvalidInput, errors.New("Email list query is too long"))
	}
	cursor := strings.TrimSpace(core.StringArg(args, "cursor", ""))
	page, err := lister.ListMailForOwner(ctx, owner, query, cursor, ListPageSize)
	if err != nil {
		return core.Result{}, coded(app.ToolErrorEmailProviderUnavailable, err)
	}
	messages := page.Messages
	if messages == nil {
		messages = []app.EmailListItem{}
	}
	output := map[string]any{"messages": messages, "count": len(messages), "query": query}
	if page.NextCursor != "" {
		output["next_cursor"] = page.NextCursor
	}
	return core.Result{Output: output}, nil
}

// sessionOwner is the owner of an authenticated session. Mail never falls
// back to the default owner: a session without an owner is invalid input.
func sessionOwner(h core.Host, ctx context.Context, sessionID, noSession, noOwner string) (string, error) {
	repository := h.Repository()
	if repository == nil || strings.TrimSpace(sessionID) == "" {
		return "", coded(app.ToolErrorEmailInvalidInput, errors.New(noSession))
	}
	session, found, err := repository.GetSession(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if !found || strings.TrimSpace(session.OwnerID) == "" {
		return "", coded(app.ToolErrorEmailInvalidInput, errors.New(noOwner))
	}
	return session.OwnerID, nil
}

// binding is the Runtime-issued provider binding a send or read carries.
type binding struct {
	setting       int64
	generation    uint64
	probe, script int
}

func runtimeBinding(args map[string]any, scriptKey string) (binding, error) {
	field := func(key string) string { return strings.TrimSpace(core.StringArg(args, key, "")) }
	setting, settingErr := strconv.ParseInt(field("setting_version"), 10, 64)
	generation, generationErr := strconv.ParseUint(field("browser_credential_generation"), 10, 64)
	probe, probeErr := strconv.Atoi(field("probe_revision"))
	script, scriptErr := strconv.Atoi(field(scriptKey))
	if errors.Join(settingErr, generationErr, probeErr, scriptErr) != nil || setting <= 0 || generation == 0 || probe <= 0 || script <= 0 {
		return binding{}, coded(app.ToolErrorEmailInvalidInput, errors.New("Email Runtime binding is invalid"))
	}
	return binding{setting: setting, generation: generation, probe: probe, script: script}, nil
}

// providerError keeps a backend's own tool error code and classifies any
// other failure as the provider being unavailable.
func providerError(err error) error {
	var classified interface{ ToolErrorCode() app.ToolErrorCode }
	if errors.As(err, &classified) && classified.ToolErrorCode() != "" {
		return coded(classified.ToolErrorCode(), err)
	}
	return coded(app.ToolErrorEmailProviderUnavailable, err)
}

func coded(code app.ToolErrorCode, err error) error {
	return &app.CodedToolError{Code: code, Err: err}
}
