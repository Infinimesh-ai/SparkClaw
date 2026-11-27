package emailautomation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type captureJournal struct {
	SchemaVersion   int               `json:"schema_version"`
	Provider        string            `json:"provider"`
	InvocationID    string            `json:"invocation_id"`
	Selection       *captureSelection `json:"selection,omitempty"`
	Identity        *captureIdentity  `json:"identity,omitempty"`
	Receipt         *captureReceipt   `json:"receipt"`
	SentMatchDigest string            `json:"sent_match_digest,omitempty"`
}

type pageReadResult struct {
	SchemaVersion int           `json:"schema_version"`
	Status        string        `json:"status"`
	Provider      string        `json:"provider"`
	Message       *pageMessage  `json:"message,omitempty"`
	Original      *pageOriginal `json:"original,omitempty"`
}

type pagePin struct {
	AccountAddress      string `json:"account_address"`
	ProviderMessageID   string `json:"provider_message_id"`
	ProviderSelectionID string `json:"provider_selection_id"`
	Folder              string `json:"folder,omitempty"`
}

var pageFileIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func validPageMessage(message *pageMessage) bool {
	if message == nil || !captureAccountPattern.MatchString(message.AccountAddress) || len(message.AccountAddress) > 320 || !mailLocatorPattern.MatchString(message.ProviderMessageID) || len(message.ProviderMessageID) > 1024 {
		return false
	}
	for _, value := range []string{message.ProviderSelectionID, message.ProviderThreadID, message.ProviderNativeID} {
		if value != "" && (!mailLocatorPattern.MatchString(value) || len(value) > 2048) {
			return false
		}
	}
	if message.ReceivedAt != nil && (len(*message.ReceivedAt) > 512 || strings.ContainsRune(*message.ReceivedAt, 0)) {
		return false
	}
	if message.RFCMessageID != "" && !captureMessageIDPattern.MatchString(message.RFCMessageID) {
		return false
	}
	return message.ReadState == "" || validReadState(message.ReadState)
}

func validPageOriginal(original *pageOriginal) bool {
	return original != nil && pageFileIDPattern.MatchString(original.FileID) && filepath.IsAbs(original.Path) && original.Size > 0 && original.Size <= captureOriginalMaxBytes &&
		captureDigestPattern.MatchString(original.SHA256)
}

func sentMatchDigest(account string, match app.EmailSentMatch) string {
	query := fmt.Sprintf(`in:sent to:"%s" subject:"%s" after:%d before:%d`, match.Recipient, match.Subject, sentMatchSeconds(match.IntervalStart)-1, sentMatchSeconds(match.IntervalEnd))
	raw, _ := captureJSONCompact([]string{strings.ToLower(account), query})
	return hashHex(string(raw))
}

func sentMatchSeconds(value string) int64 {
	parsed, ok := parseCaptureTime(value)
	if !ok {
		return 0
	}
	return parsed.Unix()
}

// captureJSONCompact matches JSON.stringify(value).
func captureJSONCompact(value any) ([]byte, error) {
	raw, err := captureJSON(value)
	if err != nil {
		return nil, err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	return compact.Bytes(), nil
}

// Read is the MCP counterpart of App-CLI captureMail: journal first, then the
// page, then the Gateway-owned commit.
func (r *MCPRunner) Read(ctx context.Context, provider Provider, request ReadRequest) (ReadResult, error) {
	if err := validateSentRead(request); err != nil {
		return ReadResult{}, err
	}
	if request.SentMatch != nil && !app.ValidEmailSentMatchAddress(request.AccountAddress) {
		return ReadResult{}, codedError(app.ToolErrorEmailInvalidInput, "Sent account binding is missing")
	}
	script, operation := provider.Read, "read"
	if request.Target != nil {
		script, operation = provider.Capture, "capture"
		if !validMailTarget(*request.Target) {
			return ReadResult{}, codedError(app.ToolErrorEmailInvalidInput, "Email target is invalid")
		}
	}
	if !validIntakeBinding(provider, request, script) {
		return ReadResult{}, codedError(app.ToolErrorEmailInvalidInput, "Email capture binding is invalid")
	}
	generation, err := r.credentialGeneration(ctx, request.BrowserCredentialGeneration)
	if err != nil {
		return ReadResult{}, err
	}
	raw, err := r.captureMail(ctx, provider, script, operation, request)
	if err != nil {
		var coded *captureCodeError
		if errors.As(err, &coded) {
			return ReadResult{}, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Email capture could not be stored", coded.code, "capture_store")
		}
		return ReadResult{}, err
	}
	if request.SentMatch != nil {
		if _, err := r.credentialGeneration(ctx, request.BrowserCredentialGeneration); err != nil {
			return ReadResult{}, err
		}
	}
	return decodeReadReceipt(raw, provider, request, generation, script)
}

func (r *MCPRunner) captureMail(ctx context.Context, provider Provider, script Script, operation string, request ReadRequest) ([]byte, error) {
	files, err := openCaptureFS(r.workspaceRoot)
	if err != nil {
		return nil, err
	}
	emailRoot, err := files.dir(files.root, "email")
	if err != nil {
		return nil, err
	}
	ownerRoot, err := files.dir(emailRoot, request.OwnerScope)
	if err != nil {
		return nil, err
	}
	invocations, err := files.dir(ownerRoot, "invocations")
	if err != nil {
		return nil, err
	}
	invocationHash := hashHex(provider.ID + "\x00" + request.InvocationID)
	captureID := "cap_" + invocationHash[:32]
	journalPath := filepath.Join(invocations, invocationHash+".json")
	var journal captureJournal
	hasJournal, _, err := readJSONFile(journalPath, &journal)
	if err != nil {
		return nil, err
	}
	writeJournal := func() error { return replaceJSONFile(journalPath, journal, true) }
	if request.SentMatch != nil {
		digest := sentMatchDigest(request.AccountAddress, *request.SentMatch)
		if hasJournal && journal.SentMatchDigest != digest {
			return nil, errCaptureInvalid
		}
		if !hasJournal {
			journal, hasJournal = captureJournal{SchemaVersion: 1, Provider: provider.ID, InvocationID: request.InvocationID, SentMatchDigest: digest}, true
			if err := writeJournal(); err != nil {
				return nil, err
			}
		}
	} else if journal.SentMatchDigest != "" {
		return nil, errCaptureInvalid
	}
	// A receipt from an earlier layout can never be accepted; collect again.
	if journal.Receipt != nil && journal.Receipt.Capture != nil {
		if _, ok := captureManifestDate(journal.Receipt.Capture.ManifestPath, request.OwnerScope, journal.Receipt.Capture.MailboxID, journal.Receipt.Capture.MailID, journal.Receipt.Capture.CaptureID); !ok {
			journal.Receipt = nil
			if err := writeJournal(); err != nil {
				return nil, err
			}
		}
	}
	if target := request.Target; target != nil {
		identity, err := accountIdentity(provider.ID, target.AccountAddress, target.ProviderMessageID)
		if err != nil {
			return nil, err
		}
		selection, err := selectionIdentity(target.AccountAddress, target.ProviderSelectionID, target.ProviderMessageID, target.Folder)
		if err != nil {
			return nil, err
		}
		if hasJournal && journal.Identity != nil && (journal.Identity.MailID != identity.MailID || journal.Identity.MailboxID != identity.MailboxID) {
			return nil, errCaptureInvalid
		}
		if hasJournal && journal.Selection != nil && (journal.Selection.ProviderSelectionID != selection.ProviderSelectionID || journal.Selection.folder() != selection.folder()) {
			return nil, errCaptureInvalid
		}
		if !hasJournal {
			journal, hasJournal = captureJournal{SchemaVersion: 1, Provider: provider.ID, InvocationID: request.InvocationID, Identity: &identity, Selection: &selection}, true
			if err := writeJournal(); err != nil {
				return nil, err
			}
		}
	}
	if journal.Identity != nil && journal.Receipt == nil {
		recovered, err := files.existingCapture(ownerRoot, provider.ID, request.InvocationID, request.SentMatch, request.AccountAddress, *journal.Identity, captureID, request.OwnerScope)
		if err != nil {
			return nil, err
		}
		if recovered != nil {
			journal.Receipt = &recovered.receipt
			if err := writeJournal(); err != nil {
				return nil, err
			}
		}
	}
	if journal.Receipt != nil {
		if journal.Receipt.Status == "empty" {
			return json.Marshal(journal.Receipt)
		}
		if err := files.verifyReceipt(*journal.Receipt); err != nil {
			return nil, err
		}
		// The MCP runner does not re-observe the read state of an already
		// committed capture; the committed receipt is the result.
		return json.Marshal(journal.Receipt)
	}
	saveRoot, err := r.host.SaveRoot(ctx)
	if err != nil {
		return nil, mapMCPReadError(err)
	}
	callID := "capture_" + hashHex(provider.ID + "\x00" + operation + "\x00" + request.InvocationID)[:48]
	directory := saveDirectory(callID)
	defer removeSaveDirectory(saveRoot, directory)
	params := intakeParams(request, operation)
	if request.Target != nil {
		params["target"] = request.Target
	}
	if request.SentMatch != nil {
		params["sent_match"], params["account_address"] = request.SentMatch, request.AccountAddress
	}
	if journal.Identity != nil {
		pin := pagePin{AccountAddress: journal.Identity.AccountAddress, ProviderMessageID: journal.Identity.ProviderMessageID}
		if journal.Selection != nil {
			pin.ProviderSelectionID, pin.Folder = journal.Selection.ProviderSelectionID, journal.Selection.Folder
		}
		params["pinned"] = pin
	}
	params["save_directory"] = directory
	raw, _, err := r.read(ctx, provider, script, operation, callID, params)
	if err != nil {
		return nil, err
	}
	var page pageReadResult
	if decodeStrictJSON(raw, &page) != nil || page.SchemaVersion != 1 || page.Provider != provider.ID {
		return nil, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email capture script returned an invalid receipt")
	}
	if page.Status == "empty" {
		if page.Message != nil || page.Original != nil || journal.Identity != nil || journal.Selection != nil || request.Target != nil || request.SentMatch != nil {
			return nil, errCaptureInvalid
		}
		receipt := captureReceipt{SchemaVersion: 1, Status: "empty", Provider: provider.ID}
		journal = captureJournal{SchemaVersion: 1, Provider: provider.ID, InvocationID: request.InvocationID, Receipt: &receipt}
		if err := writeJournal(); err != nil {
			return nil, err
		}
		return json.Marshal(receipt)
	}
	if page.Status != "collected" || !validPageMessage(page.Message) || !validPageOriginal(page.Original) {
		return nil, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email capture script returned an invalid receipt")
	}
	message := *page.Message
	identity, err := accountIdentity(provider.ID, message.AccountAddress, message.ProviderMessageID)
	if err != nil {
		return nil, err
	}
	selection, err := selectionIdentity(message.AccountAddress, message.ProviderSelectionID, message.ProviderMessageID, message.Folder)
	if err != nil {
		return nil, err
	}
	if journal.Selection != nil && (selection.AccountAddress != journal.Selection.AccountAddress || selection.ProviderSelectionID != journal.Selection.ProviderSelectionID) {
		return nil, errCaptureInvalid
	}
	if journal.Identity != nil && (identity.MailID != journal.Identity.MailID || identity.MailboxID != journal.Identity.MailboxID) {
		return nil, errCaptureInvalid
	}
	if request.SentMatch != nil && !strings.EqualFold(message.AccountAddress, request.AccountAddress) {
		return nil, captureFail("email_account_identity_mismatch")
	}
	journal = captureJournal{SchemaVersion: 1, Provider: provider.ID, InvocationID: request.InvocationID, Selection: &selection, Identity: &identity, SentMatchDigest: journal.SentMatchDigest}
	if err := writeJournal(); err != nil {
		return nil, err
	}
	if existing, err := files.existingCapture(ownerRoot, provider.ID, request.InvocationID, request.SentMatch, request.AccountAddress, identity, captureID, request.OwnerScope); err != nil {
		return nil, err
	} else if existing != nil {
		existing.receipt.Capture.ReadState = observedReadState(message)
		journal.Receipt = &existing.receipt
		if err := writeJournal(); err != nil {
			return nil, err
		}
		return json.Marshal(existing.receipt)
	}
	staged, err := files.stage(saveRoot, emailRoot, ownerRoot, request.OwnerScope, provider.ID, request.InvocationID, identity, captureID, message, *page.Original, request.SentMatch, r.now())
	defer staged.cleanup()
	if err != nil {
		return nil, err
	}
	if err := files.commit(ownerRoot, staged); err != nil {
		return nil, err
	}
	receipt := staged.receipt(provider.ID, observedReadState(message))
	journal.Receipt = &receipt
	if err := writeJournal(); err != nil {
		return nil, err
	}
	return json.Marshal(receipt)
}

// ---- collect_page

type pageCollectResult struct {
	SchemaVersion  int             `json:"schema_version"`
	Provider       string          `json:"provider"`
	AccountAddress string          `json:"account_address"`
	Discovery      json.RawMessage `json:"discovery"`
	Captures       []struct {
		Target   app.EmailCaptureTarget `json:"target"`
		Message  pageMessage            `json:"message"`
		Original pageOriginal           `json:"original"`
	} `json:"captures"`
	Failures []app.EmailPageFailure `json:"failures"`
}

type captureBatchEntry struct {
	Target  app.EmailCaptureTarget `json:"target"`
	Result  captureReceipt         `json:"result"`
	Staging string                 `json:"staging"`
}

type captureBatch struct {
	SchemaVersion int                 `json:"schema_version"`
	Provider      string              `json:"provider"`
	InvocationID  string              `json:"invocation_id"`
	Entries       []captureBatchEntry `json:"entries"`
	Result        json.RawMessage     `json:"result"`
}

type pageCaptureOut struct {
	Target app.EmailCaptureTarget `json:"target"`
	Result captureReceipt         `json:"result"`
}

type pageResultOut struct {
	SchemaVersion    int                       `json:"schema_version"`
	Provider         string                    `json:"provider"`
	PageID           string                    `json:"page_id"`
	AccountAddress   string                    `json:"account_address"`
	Discovery        json.RawMessage           `json:"discovery"`
	DiscoveryOptions app.EmailDiscoveryOptions `json:"discovery_options"`
	Captures         []pageCaptureOut          `json:"captures"`
	Failures         []app.EmailPageFailure    `json:"failures"`
	ObservedAt       string                    `json:"observed_at"`
	Status           string                    `json:"status"`
}

var pageFailureLocal = regexp.MustCompile(`^(?:EACCES|EDQUOT|ENOSPC|EROFS|email_capture_unavailable|email_source_recovery_pending|email_source_conflict|email_local_io)$`)
var pageFailureMail = regexp.MustCompile(`^(?:email_pinned_message_unavailable|email_message_identity_(?:invalid|mismatch|ambiguous)|email_capture_invalid)$`)

func pageFailure(target app.EmailCaptureTarget, code string) app.EmailPageFailure {
	if !scriptCodePattern.MatchString(code) {
		code = "provider_script_failed"
	}
	switch {
	case pageFailureLocal.MatchString(code):
		return app.EmailPageFailure{Target: target, ErrorCode: code, Scope: "local_operational"}
	case pageFailureMail.MatchString(code):
		return app.EmailPageFailure{Target: target, ErrorCode: code, Scope: "mail_specific", Qualified: true}
	default:
		return app.EmailPageFailure{Target: target, ErrorCode: code, Scope: "provider_operational"}
	}
}

func sameDiscoveryOptions(a, b app.EmailDiscoveryOptions) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && string(left) == string(right)
}

func (r *MCPRunner) CollectPage(ctx context.Context, provider Provider, request ReadRequest) (app.EmailPageResult, error) {
	if !validPageRequest(request) || !validIntakeBinding(provider, request, provider.CollectPage) {
		return app.EmailPageResult{}, codedError(app.ToolErrorEmailInvalidInput, "Invalid email page request")
	}
	if _, err := r.credentialGeneration(ctx, request.BrowserCredentialGeneration); err != nil {
		return app.EmailPageResult{}, err
	}
	raw, err := r.collectPage(ctx, provider, request)
	if err != nil {
		var coded *captureCodeError
		if errors.As(err, &coded) {
			return app.EmailPageResult{}, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Email page could not be stored", coded.code, "capture_store")
		}
		return app.EmailPageResult{}, err
	}
	return decodePageResult(raw, provider, request)
}

func (r *MCPRunner) collectPage(ctx context.Context, provider Provider, request ReadRequest) ([]byte, error) {
	files, err := openCaptureFS(r.workspaceRoot)
	if err != nil {
		return nil, err
	}
	emailRoot, err := files.dir(files.root, "email")
	if err != nil {
		return nil, err
	}
	ownerRoot, err := files.dir(emailRoot, request.OwnerScope)
	if err != nil {
		return nil, err
	}
	batches, err := files.dir(ownerRoot, "batches")
	if err != nil {
		return nil, err
	}
	journalPath := filepath.Join(batches, hashHex(provider.ID+"\x00"+request.InvocationID)+".json")
	var prior captureBatch
	if found, _, err := readJSONFile(journalPath, &prior); err != nil {
		return nil, err
	} else if found {
		return r.landBatch(files, ownerRoot, provider, request, prior, true)
	}
	saveRoot, err := r.host.SaveRoot(ctx)
	if err != nil {
		return nil, mapMCPReadError(err)
	}
	callID := "page_" + hashHex(provider.ID + "\x00collect_page\x00" + request.InvocationID)[:48]
	directory := saveDirectory(callID)
	defer removeSaveDirectory(saveRoot, directory)
	params := intakeParams(request, "collect_page")
	params["discovery"], params["save_directory"] = request.Discovery, directory
	raw, _, err := r.read(ctx, provider, provider.CollectPage, "collect_page", callID, params)
	if err != nil {
		return nil, err
	}
	var page pageCollectResult
	if decodeStrictJSONLimit(raw, &page, maxPageOutputBytes) != nil || page.SchemaVersion != 1 || page.Provider != provider.ID || page.Captures == nil || page.Failures == nil || len(page.Captures)+len(page.Failures) > 100 {
		return nil, codedError(app.ToolErrorEmailScriptInvalidOutput, "Invalid email page result")
	}
	var discovery struct {
		Status         string            `json:"status"`
		AccountAddress string            `json:"account_address"`
		Candidates     []json.RawMessage `json:"candidates"`
	}
	if json.Unmarshal(page.Discovery, &discovery) != nil || discovery.AccountAddress != strings.ToLower(request.Discovery.AccountAddress) || page.AccountAddress != discovery.AccountAddress {
		return nil, codedError(app.ToolErrorEmailScriptInvalidOutput, "Invalid email page result")
	}
	captures := []pageCaptureOut{}
	failures := []app.EmailPageFailure{}
	entries := []captureBatchEntry{}
	for _, failure := range page.Failures {
		if !validMailTarget(failure.Target) || !scriptCodePattern.MatchString(failure.ErrorCode) {
			return nil, codedError(app.ToolErrorEmailScriptInvalidOutput, "Invalid email page result")
		}
		failures = append(failures, pageFailure(failure.Target, failure.ErrorCode))
	}
	for _, item := range page.Captures {
		target := item.Target
		receipt, entry, err := r.stagePageCapture(files, emailRoot, ownerRoot, saveRoot, provider, request, target, item.Message, item.Original)
		if err != nil {
			if !validMailTarget(target) {
				return nil, codedError(app.ToolErrorEmailScriptInvalidOutput, "Invalid email page result")
			}
			failures = append(failures, pageFailure(target, captureErrorCode(err)))
			continue
		}
		captures = append(captures, pageCaptureOut{Target: target, Result: receipt})
		if entry != nil {
			entries = append(entries, *entry)
		}
	}
	status := "empty"
	switch {
	case len(failures) > 0 || discovery.Status == "partial":
		status = "partial"
	case len(captures) > 0 || len(discovery.Candidates) > 0:
		status = "collected"
	}
	result := pageResultOut{SchemaVersion: 1, Provider: provider.ID, PageID: "page_" + hashHex(randomUUID()), AccountAddress: discovery.AccountAddress,
		Discovery: page.Discovery, DiscoveryOptions: *request.Discovery, Captures: captures, Failures: failures, ObservedAt: jsISOString(r.now()), Status: status}
	resultRaw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return resultRaw, nil
	}
	batch := captureBatch{SchemaVersion: 1, Provider: provider.ID, InvocationID: request.InvocationID, Entries: entries, Result: resultRaw}
	batchRaw, err := captureJSON(batch)
	if err != nil {
		return nil, err
	}
	if len(batchRaw) > captureBatchMaxBytes {
		return nil, captureFail("email_batch_limit")
	}
	// One file barrier and one directory barrier before any rename.
	temporary := journalPath + ".tmp"
	_ = os.Remove(temporary)
	if err := writeExclusive(temporary, batchRaw, true); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary, journalPath); err != nil {
		return nil, err
	}
	if err := syncDir(batches); err != nil {
		return nil, err
	}
	return r.landBatch(files, ownerRoot, provider, request, batch, false)
}

// stagePageCapture imports one page original into its staging directory and
// returns its receipt; entry is nil when an existing capture was reused.
func (r *MCPRunner) stagePageCapture(files captureFS, emailRoot, ownerRoot, saveRoot string, provider Provider, request ReadRequest, target app.EmailCaptureTarget, message pageMessage, original pageOriginal) (captureReceipt, *captureBatchEntry, error) {
	if !validMailTarget(target) || !strings.EqualFold(target.AccountAddress, request.Discovery.AccountAddress) || !validPageMessage(&message) || !validPageOriginal(&original) {
		return captureReceipt{}, nil, errCaptureInvalid
	}
	identity, err := accountIdentity(provider.ID, target.AccountAddress, target.ProviderMessageID)
	if err != nil {
		return captureReceipt{}, nil, err
	}
	if selected, err := accountIdentity(provider.ID, message.AccountAddress, message.ProviderMessageID); err != nil || selected.MailID != identity.MailID {
		return captureReceipt{}, nil, errCaptureInvalid
	}
	invocation := PageCaptureInvocationID(request.InvocationID, provider.ID, target)
	captureID := "cap_" + hashHex(provider.ID + "\x00" + invocation)[:32]
	found, err := files.timelineExistingCapture(ownerRoot, provider.ID, invocation, identity, captureID, request.OwnerScope, target.RecoveryCapture)
	if err != nil {
		return captureReceipt{}, nil, err
	}
	if found.existing != nil {
		_ = os.Remove(original.Path)
		return found.existing.receipt, nil, nil
	}
	staged, err := files.stage(saveRoot, emailRoot, ownerRoot, request.OwnerScope, provider.ID, invocation, identity, captureID, message, original, nil, r.now())
	if err != nil {
		staged.cleanup()
		return captureReceipt{}, nil, err
	}
	if found.repair != nil {
		if err := restoreTimelineManifest(found.repair, request.OwnerScope, provider.ID, identity, captureID, invocation, staged); err != nil {
			if captureErrorCode(err) == "email_source_conflict" {
				// Keep the differing candidate beside the quarantined source.
				if writeExclusive(filepath.Join(staged.staging, "capture.json"), staged.manifestBytes, false) == nil {
					if quarantine, qerr := files.abs(found.repair.Quarantine); qerr == nil && os.Rename(staged.staging, filepath.Join(quarantine, "candidate_"+randomUUID())) == nil {
						staged.staging = ""
						_ = syncDir(quarantine)
					}
				}
			}
			staged.cleanup()
			return captureReceipt{}, nil, err
		}
		if err := files.relocate(staged); err != nil {
			staged.cleanup()
			return captureReceipt{}, nil, err
		}
	}
	if err := writeExclusive(filepath.Join(staged.staging, "capture.json"), staged.manifestBytes, false); err != nil {
		staged.cleanup()
		return captureReceipt{}, nil, err
	}
	receipt := staged.receipt(provider.ID, observedReadState(message))
	return receipt, &captureBatchEntry{Target: target, Result: receipt, Staging: files.rel(staged.staging)}, nil
}

// landBatch publishes a durable batch: every staging directory is renamed
// into place (or proven already in place), then its index pointer written.
func (r *MCPRunner) landBatch(files captureFS, ownerRoot string, provider Provider, request ReadRequest, batch captureBatch, replay bool) ([]byte, error) {
	var result pageResultOut
	if batch.SchemaVersion != 1 || batch.Provider != provider.ID || batch.InvocationID != request.InvocationID || len(batch.Entries) > 100 || json.Unmarshal(batch.Result, &result) != nil ||
		!sameDiscoveryOptions(result.DiscoveryOptions, *request.Discovery) {
		return nil, errCaptureInvalid
	}
	for _, entry := range batch.Entries {
		identity, err := accountIdentity(provider.ID, entry.Target.AccountAddress, entry.Target.ProviderMessageID)
		if err != nil {
			return nil, err
		}
		ref := entry.Result.Capture
		if ref == nil {
			return nil, errCaptureInvalid
		}
		datePath, ok := captureManifestDate(ref.ManifestPath, request.OwnerScope, identity.MailboxID, identity.MailID, ref.CaptureID)
		if !ok {
			return nil, errCaptureInvalid
		}
		manifest, err := files.abs(ref.ManifestPath)
		if err != nil {
			return nil, err
		}
		finalDir := filepath.Dir(manifest)
		invocation := PageCaptureInvocationID(request.InvocationID, provider.ID, entry.Target)
		staging := filepath.Join(ownerRoot, "staging", identity.MailboxID, identity.MailID, "attempt_"+hashHex(provider.ID+"\x00"+invocation))
		if entry.Staging != files.rel(staging) {
			return nil, errCaptureInvalid
		}
		if err := os.Rename(staging, finalDir); err != nil {
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrExist) && !errors.Is(err, syscall.ENOTEMPTY) {
				return nil, err
			}
			// Existing bytes must match this exact receipt.
			if files.verifyReceipt(entry.Result) != nil {
				return nil, captureFail("email_source_conflict")
			}
		}
		indexDir, err := files.dir(ownerRoot, "index", identity.MailboxID, identity.MailID)
		if err != nil {
			return nil, err
		}
		pointer := capturePointer{SchemaVersion: 1, CaptureID: ref.CaptureID, MailboxID: identity.MailboxID, MailID: identity.MailID, DatePath: datePath, ManifestPath: ref.ManifestPath}
		if err := replaceJSONFile(filepath.Join(indexDir, ref.CaptureID+".json"), pointer, false); err != nil {
			return nil, err
		}
	}
	if replay {
		// Full re-verification belongs only to an interrupted batch replay.
		for _, capture := range result.Captures {
			if err := files.verifyReceipt(capture.Result); err != nil {
				return nil, err
			}
		}
	}
	return batch.Result, nil
}
