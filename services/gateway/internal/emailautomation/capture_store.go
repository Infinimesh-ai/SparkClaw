package emailautomation

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The capture store is App-CLI read-capture.mjs's file logic, owned by
// Gateway: per-invocation journals, staging, capture.json, the date-free index
// pointer and timeline batch journals. Layout and identities are unchanged, so
// captures written by App-CLI stay readable and replayable.

const (
	captureHeaderProbeBytes = 64 << 10
	captureOriginalMaxBytes = 110 << 20
	captureBatchMaxBytes    = 1 << 20
)

type captureCodeError struct{ code string }

func (e *captureCodeError) Error() string { return e.code }

func captureFail(code string) error { return &captureCodeError{code: code} }

func captureErrorCode(err error) string {
	var coded *captureCodeError
	if errors.As(err, &coded) {
		return coded.code
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return "email_local_io"
	}
	return "email_capture_invalid"
}

var errCaptureInvalid = captureFail("email_capture_invalid")

func hashHex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func digestBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// captureJSON matches JSON.stringify(value, null, 2) + "\n".
func captureJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

type captureIdentity struct {
	AccountAddress    string `json:"account_address"`
	ProviderMessageID string `json:"provider_message_id"`
	MailboxID         string `json:"mailbox_id"`
	MailID            string `json:"mail_id"`
}

var captureAccountPattern = regexp.MustCompile(`^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$`)

func accountIdentity(provider, account, messageID string) (captureIdentity, error) {
	if !captureAccountPattern.MatchString(account) || len(account) > 320 || messageID == "" || len(messageID) > 1024 || strings.ContainsAny(messageID, "\r\n\x00") {
		return captureIdentity{}, errCaptureInvalid
	}
	mailbox := "mb_" + hashHex(provider + "\x00" + strings.ToLower(account))[:32]
	return captureIdentity{AccountAddress: account, ProviderMessageID: messageID, MailboxID: mailbox, MailID: "mail_" + hashHex(mailbox + "\x00" + messageID)[:32]}, nil
}

type captureSelection struct {
	AccountAddress      string `json:"account_address"`
	ProviderSelectionID string `json:"provider_selection_id"`
	Folder              string `json:"folder,omitempty"`
}

func selectionIdentity(account, selectionID, messageID, folder string) (captureSelection, error) {
	id := selectionID
	if id == "" {
		id = messageID
	}
	if !captureAccountPattern.MatchString(account) || len(account) > 320 || id == "" || len(id) > 2048 || strings.ContainsAny(id, "\r\n\x00") {
		return captureSelection{}, errCaptureInvalid
	}
	return captureSelection{AccountAddress: strings.ToLower(account), ProviderSelectionID: id, Folder: folder}, nil
}

func (s captureSelection) folder() string {
	if s.Folder == "" {
		return "inbox"
	}
	return s.Folder
}

// captureFS performs every write under one real workspace root. Directories
// are private and never symlinks.
type captureFS struct {
	root string
}

func openCaptureFS(root string) (captureFS, error) {
	if root == "" || !filepath.IsAbs(root) {
		return captureFS{}, captureFail("email_capture_unavailable")
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || filepath.Clean(real) != filepath.Clean(root) {
		return captureFS{}, errCaptureInvalid
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return captureFS{}, errCaptureInvalid
	}
	return captureFS{root: filepath.Clean(root)}, nil
}

var captureSegmentPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func (c captureFS) dir(parent string, names ...string) (string, error) {
	target := parent
	for _, name := range names {
		if !captureSegmentPattern.MatchString(name) || name == "." || name == ".." {
			return "", errCaptureInvalid
		}
		target = filepath.Join(target, name)
		if err := os.Mkdir(target, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		info, err := os.Lstat(target)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
			return "", errCaptureInvalid
		}
	}
	return target, nil
}

func (c captureFS) rel(absolute string) string {
	relative, _ := filepath.Rel(c.root, absolute)
	return filepath.ToSlash(relative)
}

func (c captureFS) abs(relative string) (string, error) {
	if relative == "" || strings.ContainsAny(relative, "\\\x00") || strings.HasPrefix(relative, "/") {
		return "", errCaptureInvalid
	}
	for _, part := range strings.Split(relative, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errCaptureInvalid
		}
	}
	return filepath.Join(c.root, filepath.FromSlash(relative)), nil
}

func syncDir(path string) error {
	handle, err := os.Open(path)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Sync()
}

func writeExclusive(target string, raw []byte, durable bool) error {
	handle, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := handle.Write(raw)
	if writeErr == nil && durable {
		writeErr = handle.Sync()
	}
	if err := handle.Close(); writeErr == nil {
		writeErr = err
	}
	if writeErr != nil {
		return writeErr
	}
	if durable {
		return syncDir(filepath.Dir(target))
	}
	return nil
}

func replaceJSONFile(target string, value any, durable bool) error {
	raw, err := captureJSON(value)
	if err != nil {
		return err
	}
	temporary := fmt.Sprintf("%s.%s.tmp", target, randomHex(16))
	defer os.Remove(temporary)
	if err := writeExclusive(temporary, raw, durable); err != nil {
		return err
	}
	if err := os.Rename(temporary, target); err != nil {
		return err
	}
	if durable {
		return syncDir(filepath.Dir(target))
	}
	return nil
}

func readJSONFile(target string, out any) (bool, []byte, error) {
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return false, nil, errCaptureInvalid
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return false, nil, err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, nil, errCaptureInvalid
	}
	return true, raw, nil
}

func randomHex(size int) string {
	raw := make([]byte, size)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func randomUUID() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

type captureFileRef struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

func (c captureFS) fileRef(absolute string) (captureFileRef, error) {
	info, err := os.Lstat(absolute)
	if err != nil {
		return captureFileRef{}, err
	}
	if !info.Mode().IsRegular() {
		return captureFileRef{}, errCaptureInvalid
	}
	if real, err := filepath.EvalSymlinks(absolute); err != nil || real != absolute {
		return captureFileRef{}, errCaptureInvalid
	}
	handle, err := os.Open(absolute)
	if err != nil {
		return captureFileRef{}, err
	}
	defer handle.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, handle)
	if err != nil {
		return captureFileRef{}, err
	}
	return captureFileRef{Path: c.rel(absolute), Bytes: size, SHA256: "sha256:" + hex.EncodeToString(digest.Sum(nil))}, nil
}

type captureMetadata struct {
	Date        *string `json:"date"`
	MessageID   *string `json:"message_id"`
	Subject     string  `json:"subject"`
	HeaderBytes int     `json:"header_bytes"`
}

var captureMessageIDPattern = regexp.MustCompile(`^<[^<>\r\n]{1,998}>$`)
var headerEndPattern = regexp.MustCompile(`\r?\n\r?\n`)
var headerLinePattern = regexp.MustCompile(`\r?\n`)

// probeHeaders matches App-CLI: latin1 text, first occurrence wins, folded
// lines joined by one space, From required.
func probeHeaders(raw []byte) (captureMetadata, error) {
	if len(raw) > captureHeaderProbeBytes {
		raw = raw[:captureHeaderProbeBytes]
	}
	runes := make([]rune, len(raw))
	for index, value := range raw {
		runes[index] = rune(value)
	}
	text := string(runes)
	location := headerEndPattern.FindStringIndex(text)
	if location == nil {
		return captureMetadata{}, errCaptureInvalid
	}
	// The App-CLI index is in UTF-16 units of a latin1 string, which equals
	// the byte offset.
	end := utf8.RuneCountInString(text[:location[0]])
	if end > captureHeaderProbeBytes {
		return captureMetadata{}, errCaptureInvalid
	}
	// Byte-compatible with App-CLI, including its quirk that a folded line of a
	// repeated field extends the first occurrence.
	headers := map[string]string{}
	name := ""
	for _, line := range headerLinePattern.Split(text[:location[0]], -1) {
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && name != "" {
			headers[name] = headers[name] + " " + jsTrim(line)
			continue
		}
		separator := strings.Index(line, ":")
		if separator <= 0 {
			return captureMetadata{}, errCaptureInvalid
		}
		name = strings.ToLower(jsTrim(line[:separator]))
		if _, exists := headers[name]; !exists {
			headers[name] = jsTrim(line[separator+1:])
		}
	}
	if headers["from"] == "" {
		return captureMetadata{}, errCaptureInvalid
	}
	metadata := captureMetadata{Subject: headers["subject"], HeaderBytes: end}
	if value, ok := headers["date"]; ok {
		metadata.Date = &value
	}
	if value := jsTrim(headers["message-id"]); value != "" {
		if !captureMessageIDPattern.MatchString(value) {
			return captureMetadata{}, errCaptureInvalid
		}
		metadata.MessageID = &value
	}
	return metadata, nil
}

// jsTrim is String.prototype.trim over a latin1-decoded string.
func jsTrim(value string) string { return strings.Trim(value, "\t\n\v\f\r \u00a0") }

type inspectedOriginal struct {
	Bytes    int64
	SHA256   string
	Metadata captureMetadata
}

func inspectOriginal(absolute string) (inspectedOriginal, error) {
	info, err := os.Lstat(absolute)
	if err != nil {
		return inspectedOriginal{}, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > captureOriginalMaxBytes {
		return inspectedOriginal{}, errCaptureInvalid
	}
	handle, err := os.Open(absolute)
	if err != nil {
		return inspectedOriginal{}, err
	}
	defer handle.Close()
	digest := sha256.New()
	head := make([]byte, 0, captureHeaderProbeBytes)
	buffer := make([]byte, 256<<10)
	var size int64
	for {
		count, err := handle.Read(buffer)
		if count > 0 {
			digest.Write(buffer[:count])
			if len(head) < captureHeaderProbeBytes {
				head = append(head, buffer[:min(count, captureHeaderProbeBytes-len(head))]...)
			}
			size += int64(count)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return inspectedOriginal{}, err
		}
	}
	if size != info.Size() {
		return inspectedOriginal{}, errCaptureInvalid
	}
	metadata, err := probeHeaders(head)
	if err != nil {
		return inspectedOriginal{}, err
	}
	return inspectedOriginal{Bytes: size, SHA256: "sha256:" + hex.EncodeToString(digest.Sum(nil)), Metadata: metadata}, nil
}

type receivedDay struct {
	Parts      [3]string
	DatePath   string
	ReceivedAt string
	Source     string
}

func jsISOString(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
}

func parseCaptureTime(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed, true
	}
	if parsed, err := mail.ParseDate(value); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

// receivedDate prefers the immutable Date header so the date directory is the
// same on every replay; list text and capture time are fallbacks.
func receivedDate(header *string, display, capturedAt string) (receivedDay, error) {
	candidates := []struct{ source, value string }{{"eml_date", ""}, {"list_row", display}, {"captured_at", capturedAt}}
	if header != nil {
		candidates[0].value = *header
	}
	for _, candidate := range candidates {
		parsed, ok := parseCaptureTime(candidate.value)
		if !ok {
			continue
		}
		utc := parsed.UTC()
		if utc.Year() < 1 || utc.Year() > 9999 {
			continue
		}
		parts := [3]string{fmt.Sprintf("%04d", utc.Year()), fmt.Sprintf("%02d", int(utc.Month())), fmt.Sprintf("%02d", utc.Day())}
		datePath := strings.Join(parts[:], "/")
		if !captureDatePathPattern.MatchString(datePath) {
			continue
		}
		return receivedDay{Parts: parts, DatePath: datePath, ReceivedAt: jsISOString(utc), Source: candidate.source}, nil
	}
	return receivedDay{}, errCaptureInvalid
}

type captureManifest struct {
	SchemaVersion       int                 `json:"schema_version"`
	Stage               string              `json:"stage"`
	Provider            string              `json:"provider"`
	AccountAddress      string              `json:"account_address"`
	ProviderMessageID   string              `json:"provider_message_id"`
	MailboxID           string              `json:"mailbox_id"`
	MailID              string              `json:"mail_id"`
	CaptureID           string              `json:"capture_id"`
	Folder              string              `json:"folder,omitempty"`
	SentMatch           *app.EmailSentMatch `json:"sent_match,omitempty"`
	ProviderSelectionID string              `json:"provider_selection_id,omitempty"`
	ProviderNativeID    string              `json:"provider_native_id,omitempty"`
	InvocationID        string              `json:"invocation_id"`
	CapturedAt          string              `json:"captured_at"`
	Acquisition         string              `json:"acquisition"`
	DatePath            string              `json:"date_path"`
	ReceivedAt          string              `json:"received_at"`
	ReceivedSource      string              `json:"received_source"`
	ReceivedDisplayText *string             `json:"received_display_text"`
	Status              string              `json:"status"`
	Metadata            captureMetadata     `json:"metadata"`
	Attachments         []json.RawMessage   `json:"attachments"`
	Files               []captureFileRef    `json:"files"`
	Coverage            captureCoverage     `json:"coverage"`
}

type captureCoverage struct {
	Body                string `json:"body"`
	InventoryComplete   bool   `json:"inventory_complete"`
	AttachmentsComplete bool   `json:"attachments_complete"`
	SkippedParts        int    `json:"skipped_parts"`
}

// captureManifestRead is the subset read back from any manifest, including
// ones App-CLI wrote.
type captureManifestRead struct {
	SchemaVersion     int               `json:"schema_version"`
	Stage             string            `json:"stage"`
	Provider          string            `json:"provider"`
	AccountAddress    string            `json:"account_address"`
	ProviderMessageID string            `json:"provider_message_id"`
	MailboxID         string            `json:"mailbox_id"`
	MailID            string            `json:"mail_id"`
	CaptureID         string            `json:"capture_id"`
	InvocationID      string            `json:"invocation_id"`
	DatePath          string            `json:"date_path"`
	Status            string            `json:"status"`
	Folder            string            `json:"folder"`
	SentMatch         json.RawMessage   `json:"sent_match"`
	Attachments       []json.RawMessage `json:"attachments"`
	Files             []captureFileRef  `json:"files"`
}

type captureReceiptRef struct {
	ManifestPath     string `json:"manifest_path"`
	ManifestSHA256   string `json:"manifest_sha256"`
	MailboxID        string `json:"mailbox_id"`
	MailID           string `json:"mail_id"`
	CaptureID        string `json:"capture_id"`
	AttachmentsCount int    `json:"attachments_count"`
	ReadState        string `json:"read_state"`
}

type captureReceipt struct {
	SchemaVersion int                `json:"schema_version"`
	Status        string             `json:"status"`
	Provider      string             `json:"provider"`
	Capture       *captureReceiptRef `json:"capture"`
}

func availableAttachments(raw []json.RawMessage) int {
	count := 0
	for _, part := range raw {
		var value struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(part, &value) == nil && value.Status == "available" {
			count++
		}
	}
	return count
}

func receiptFor(provider, status string, mailboxID, mailID, captureID string, attachments []json.RawMessage, ref captureFileRef, readState string) captureReceipt {
	return captureReceipt{SchemaVersion: 1, Status: status, Provider: provider, Capture: &captureReceiptRef{
		ManifestPath: ref.Path, ManifestSHA256: ref.SHA256, MailboxID: mailboxID, MailID: mailID, CaptureID: captureID,
		AttachmentsCount: availableAttachments(attachments), ReadState: readState}}
}

func (c captureFS) verifyReceipt(receipt captureReceipt) error {
	ref := receipt.Capture
	if ref == nil {
		return errCaptureInvalid
	}
	manifestPath, err := c.abs(ref.ManifestPath)
	if err != nil {
		return err
	}
	observed, err := c.fileRef(manifestPath)
	if err != nil {
		return err
	}
	if observed.SHA256 != ref.ManifestSHA256 {
		return errCaptureInvalid
	}
	var manifest captureManifestRead
	if found, _, err := readJSONFile(manifestPath, &manifest); err != nil || !found {
		return errCaptureInvalid
	}
	prefix := filepath.Dir(manifestPath) + string(filepath.Separator)
	for _, file := range manifest.Files {
		absolute, err := c.abs(file.Path)
		if err != nil || !strings.HasPrefix(absolute, prefix) {
			return errCaptureInvalid
		}
		actual, err := c.fileRef(absolute)
		if err != nil || actual.SHA256 != file.SHA256 || actual.Bytes != file.Bytes {
			return errCaptureInvalid
		}
	}
	return nil
}

type capturePointer struct {
	SchemaVersion int    `json:"schema_version"`
	CaptureID     string `json:"capture_id"`
	MailboxID     string `json:"mailbox_id"`
	MailID        string `json:"mail_id"`
	DatePath      string `json:"date_path"`
	ManifestPath  string `json:"manifest_path"`
}

func indexFile(ownerRoot string, identity captureIdentity, captureID string) string {
	return filepath.Join(ownerRoot, "index", identity.MailboxID, identity.MailID, captureID+".json")
}

type existingCaptureResult struct {
	manifest captureManifestRead
	receipt  captureReceipt
	finalDir string
}

// existingCapture adopts a committed capture through its index pointer, the
// only path that survives a lost receipt (the date directory is not
// reconstructible).
func (c captureFS) existingCapture(ownerRoot, provider, invocationID string, sentMatch *app.EmailSentMatch, sentAccount string, identity captureIdentity, captureID, ownerScope string) (*existingCaptureResult, error) {
	var pointer capturePointer
	found, _, err := readJSONFile(indexFile(ownerRoot, identity, captureID), &pointer)
	if err != nil || !found {
		return nil, err
	}
	datePath, ok := captureManifestDate(pointer.ManifestPath, ownerScope, identity.MailboxID, identity.MailID, captureID)
	if pointer.SchemaVersion != 1 || pointer.CaptureID != captureID || pointer.MailboxID != identity.MailboxID || pointer.MailID != identity.MailID || !ok || datePath != pointer.DatePath {
		return nil, errCaptureInvalid
	}
	manifestPath, err := c.abs(pointer.ManifestPath)
	if err != nil {
		return nil, err
	}
	var manifest captureManifestRead
	found, _, err = readJSONFile(manifestPath, &manifest)
	if err != nil {
		return nil, err
	}
	// A pointer without a manifest is the pre-rename crash window.
	if !found {
		return nil, nil
	}
	if manifest.SchemaVersion != 1 || manifest.Stage != "script_capture" || manifest.Provider != provider || manifest.InvocationID != invocationID ||
		manifest.MailboxID != identity.MailboxID || manifest.MailID != identity.MailID || manifest.CaptureID != captureID || manifest.DatePath != pointer.DatePath ||
		(manifest.Status != "collected" && manifest.Status != "partial") || manifest.Attachments == nil || len(manifest.Files) == 0 {
		return nil, errCaptureInvalid
	}
	if sentMatch != nil {
		stored, err := app.DecodeEmailSentMatch(manifest.SentMatch)
		if err != nil || manifest.Folder != "sent" || *stored != *sentMatch || !strings.EqualFold(manifest.AccountAddress, sentAccount) {
			return nil, errCaptureInvalid
		}
	}
	ref, err := c.fileRef(manifestPath)
	if err != nil {
		return nil, err
	}
	receipt := receiptFor(provider, manifest.Status, manifest.MailboxID, manifest.MailID, manifest.CaptureID, manifest.Attachments, ref, "unknown")
	if err := c.verifyReceipt(receipt); err != nil {
		return nil, err
	}
	finalDir := filepath.Dir(manifestPath)
	var state struct {
		SchemaVersion int    `json:"schema_version"`
		State         string `json:"state"`
		Observed      string `json:"observed"`
	}
	if found, _, _ := readJSONFile(filepath.Join(finalDir, "read-state.json"), &state); found && state.SchemaVersion == 1 && state.State == "confirmed" && state.Observed == "read" {
		receipt.Capture.ReadState = "read"
	}
	return &existingCaptureResult{manifest: manifest, receipt: receipt, finalDir: finalDir}, nil
}

// importOriginal moves a file saved by the extension into staging after
// proving it lies inside the save root, is a regular file and matches the
// size and digest the page reported.
func importOriginal(saveRoot string, original pageOriginal, destination string) error {
	if saveRoot == "" || !filepath.IsAbs(original.Path) {
		return captureFail("email_local_io")
	}
	realRoot, err := filepath.EvalSymlinks(saveRoot)
	if err != nil {
		return captureFail("email_local_io")
	}
	clean := filepath.Clean(original.Path)
	// The browser may rename a colliding download; only the extension matters.
	if !strings.HasSuffix(strings.ToLower(filepath.Base(clean)), ".eml") {
		return errCaptureInvalid
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return captureFail("email_local_io")
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return captureFail("email_local_io")
	}
	if !info.Mode().IsRegular() || !strings.HasPrefix(realDir+string(filepath.Separator), realRoot+string(filepath.Separator)) {
		return errCaptureInvalid
	}
	if info.Size() != original.Size || info.Size() < 1 || info.Size() > captureOriginalMaxBytes {
		return errCaptureInvalid
	}
	if err := os.Rename(clean, destination); err != nil {
		// Different filesystems: copy, then remove the source.
		if err := copyFile(clean, destination); err != nil {
			return captureFail("email_local_io")
		}
		_ = os.Remove(clean)
	}
	return nil
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// mailSaveRoot is <downloadDirectory>/<directory>/mail as configured in the
// extension; relative traversal is refused.
func mailSaveRoot(downloadDirectory, directory string) (string, error) {
	if !filepath.IsAbs(downloadDirectory) {
		return "", errMailStorageUnresolved
	}
	root := filepath.Clean(downloadDirectory)
	if directory != "" {
		for _, part := range strings.Split(directory, "/") {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") {
				return "", errors.New("extension save directory is invalid")
			}
		}
		root = filepath.Join(root, filepath.FromSlash(directory))
	}
	return filepath.Join(root, "mail"), nil
}

// pageOriginal is the contract §6 file description from a handler.
type pageOriginal struct {
	FileID   string `json:"fileId"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	MimeType string `json:"mimeType"`
}

// pageMessage is the contract §4.3 selected message.
type pageMessage struct {
	AccountAddress      string     `json:"account_address"`
	ProviderMessageID   string     `json:"provider_message_id"`
	ProviderSelectionID string     `json:"provider_selection_id,omitempty"`
	ProviderThreadID    string     `json:"provider_thread_id,omitempty"`
	ProviderNativeID    string     `json:"provider_native_id,omitempty"`
	Folder              string     `json:"folder,omitempty"`
	ReceivedAt          *string    `json:"received_at,omitempty"`
	ReadState           string     `json:"read_state,omitempty"`
	RFCMessageID        string     `json:"rfc_message_id,omitempty"`
	ReceivedTime        *time.Time `json:"-"`
}

func observedReadState(message pageMessage) string {
	if message.ReadState == "read" || message.ReadState == "unread" {
		return message.ReadState
	}
	return "unknown"
}

// stagedCapture is one original moved into staging with its manifest bytes.
type stagedCapture struct {
	manifest       captureManifest
	manifestBytes  []byte
	manifestRel    string
	finalDir       string
	sourcesDir     string
	staging        string
	stagingParent  string
	received       receivedDay
	inspected      inspectedOriginal
	identity       captureIdentity
	captureID      string
	invocationID   string
	pointer        capturePointer
	pointerWritten bool
}

// stage imports the original and builds the manifest for one capture. The
// caller owns staging cleanup.
func (c captureFS) stage(saveRoot, emailRoot, ownerRoot, ownerScope, provider, invocationID string, identity captureIdentity, captureID string, message pageMessage, original pageOriginal, sent *app.EmailSentMatch, now time.Time) (*stagedCapture, error) {
	invocationHash := hashHex(provider + "\x00" + invocationID)
	stagingParent, err := c.dir(ownerRoot, "staging", identity.MailboxID, identity.MailID)
	if err != nil {
		return nil, err
	}
	stagingName := "attempt_" + invocationHash
	staging := filepath.Join(stagingParent, stagingName)
	if err := os.RemoveAll(staging); err != nil {
		return nil, err
	}
	if _, err := c.dir(stagingParent, stagingName); err != nil {
		return nil, err
	}
	out := &stagedCapture{staging: staging, stagingParent: stagingParent, identity: identity, captureID: captureID, invocationID: invocationID}
	eml := filepath.Join(staging, "message.eml")
	if err := importOriginal(saveRoot, original, eml); err != nil {
		return out, err
	}
	inspected, err := inspectOriginal(eml)
	if err != nil {
		return out, err
	}
	if inspected.Bytes != original.Size || inspected.SHA256 != original.SHA256 {
		return out, errCaptureInvalid
	}
	if message.RFCMessageID != "" && (inspected.Metadata.MessageID == nil || *inspected.Metadata.MessageID != message.RFCMessageID) {
		return out, errCaptureInvalid
	}
	out.inspected = inspected
	capturedAt := jsISOString(now)
	display := ""
	if message.ReceivedAt != nil {
		display = *message.ReceivedAt
	}
	received, err := receivedDate(inspected.Metadata.Date, display, capturedAt)
	if err != nil {
		return out, err
	}
	out.received = received
	sources, err := c.dir(emailRoot, received.Parts[0], received.Parts[1], received.Parts[2], ownerScope, identity.MailboxID, identity.MailID, "source")
	if err != nil {
		return out, err
	}
	out.sourcesDir = sources
	out.finalDir = filepath.Join(sources, captureID)
	out.manifestRel = c.rel(filepath.Join(out.finalDir, "capture.json"))
	if datePath, ok := captureManifestDate(out.manifestRel, ownerScope, identity.MailboxID, identity.MailID, captureID); !ok || datePath != received.DatePath {
		return out, errCaptureInvalid
	}
	var displayText *string
	if message.ReceivedAt != nil {
		if len(*message.ReceivedAt) > 512 || strings.ContainsRune(*message.ReceivedAt, 0) {
			return out, captureFail("email_capture_limit")
		}
		value := *message.ReceivedAt
		displayText = &value
	}
	manifest := captureManifest{SchemaVersion: 1, Stage: "script_capture", Provider: provider, AccountAddress: identity.AccountAddress, ProviderMessageID: identity.ProviderMessageID,
		MailboxID: identity.MailboxID, MailID: identity.MailID, CaptureID: captureID, InvocationID: invocationID, CapturedAt: capturedAt, Acquisition: "rfc822",
		DatePath: received.DatePath, ReceivedAt: received.ReceivedAt, ReceivedSource: received.Source, ReceivedDisplayText: displayText, Status: "collected",
		Metadata: inspected.Metadata, Attachments: []json.RawMessage{}, Coverage: captureCoverage{Body: "parse_pending", InventoryComplete: true, AttachmentsComplete: true},
		Files: []captureFileRef{{Path: c.rel(filepath.Join(out.finalDir, "message.eml")), Bytes: inspected.Bytes, SHA256: inspected.SHA256}}}
	if sent != nil {
		frozen := *sent
		manifest.Folder, manifest.SentMatch, manifest.ProviderSelectionID, manifest.ProviderNativeID = "sent", &frozen, message.ProviderSelectionID, message.ProviderNativeID
	}
	raw, err := captureJSON(manifest)
	if err != nil {
		return out, err
	}
	if len(raw) > maxCaptureManifestBytes {
		return out, captureFail("email_capture_limit")
	}
	out.manifest, out.manifestBytes = manifest, raw
	out.pointer = capturePointer{SchemaVersion: 1, CaptureID: captureID, MailboxID: identity.MailboxID, MailID: identity.MailID, DatePath: received.DatePath, ManifestPath: out.manifestRel}
	return out, nil
}

func (s *stagedCapture) cleanup() {
	if s == nil || s.staging == "" {
		return
	}
	_ = os.RemoveAll(s.staging)
	_ = syncDir(s.stagingParent)
}

func (s *stagedCapture) receipt(provider, readState string) captureReceipt {
	return receiptFor(provider, s.manifest.Status, s.identity.MailboxID, s.identity.MailID, s.captureID, s.manifest.Attachments,
		captureFileRef{Path: s.manifestRel, Bytes: int64(len(s.manifestBytes)), SHA256: digestBytes(s.manifestBytes)}, readState)
}

// commit writes capture.json into staging, makes the index pointer durable,
// then renames staging into the date tree.
func (c captureFS) commit(ownerRoot string, s *stagedCapture) error {
	if err := writeExclusive(filepath.Join(s.staging, "capture.json"), s.manifestBytes, false); err != nil {
		return err
	}
	indexDir, err := c.dir(ownerRoot, "index", s.identity.MailboxID, s.identity.MailID)
	if err != nil {
		return err
	}
	if err := replaceJSONFile(filepath.Join(indexDir, s.captureID+".json"), s.pointer, true); err != nil {
		return err
	}
	if err := os.Rename(s.staging, s.finalDir); err != nil {
		return err
	}
	s.staging = ""
	return syncDir(s.sourcesDir)
}

// ---- recovery descriptors and quarantine (App-CLI timelineExistingCapture)

type timelineRepair struct {
	SchemaVersion  int             `json:"schema_version"`
	Provider       string          `json:"provider"`
	InvocationID   string          `json:"invocation_id"`
	Identity       captureIdentity `json:"identity"`
	CaptureID      string          `json:"capture_id"`
	Pointer        capturePointer  `json:"pointer"`
	ManifestSHA256 string          `json:"manifest_sha256"`
	ManifestBase64 string          `json:"manifest_base64"`
	Quarantine     string          `json:"quarantine"`
	StoreBound     bool            `json:"store_bound,omitempty"`
}

type timelineExisting struct {
	existing *existingCaptureResult
	repair   *timelineRepair
}

var quarantineSuffix = regexp.MustCompile(`^[a-f0-9-]{36}$`)

func (c captureFS) validQuarantine(repair *timelineRepair, ownerScope string, identity captureIdentity, captureID string) bool {
	prefix := "email/" + ownerScope + "/quarantine/" + identity.MailboxID + "/" + identity.MailID + "/" + captureID + "_"
	if !strings.HasPrefix(repair.Quarantine, prefix) || !quarantineSuffix.MatchString(strings.TrimPrefix(repair.Quarantine, prefix)) {
		return false
	}
	absolute, err := c.abs(repair.Quarantine)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(absolute)
	return err == nil && real == absolute
}

func softCaptureError(err error) bool {
	return err == nil || errors.Is(err, fs.ErrNotExist) || captureErrorCode(err) == "email_capture_invalid"
}

func renameIfExists(from, to string) error {
	if err := os.Rename(from, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (c captureFS) timelineExistingCapture(ownerRoot, provider, invocationID string, identity captureIdentity, captureID, ownerScope string, descriptor *app.EmailCaptureVersion) (timelineExisting, error) {
	index := indexFile(ownerRoot, identity, captureID)
	recoveryPath := index + ".recovery.json"
	var repair timelineRepair
	hasRepair, _, err := readJSONFile(recoveryPath, &repair)
	if err != nil {
		return timelineExisting{}, captureFail("email_source_recovery_pending")
	}
	if hasRepair && !c.validQuarantine(&repair, ownerScope, identity, captureID) {
		return timelineExisting{}, captureFail("email_source_recovery_pending")
	}
	if descriptor != nil {
		trustedRaw, trustedManifest, trustedPointer, err := trustedRecoveryManifest(descriptor, provider, identity, captureID, ownerScope, invocationID)
		if err != nil {
			return timelineExisting{}, err
		}
		if hasRepair && (repair.ManifestSHA256 != descriptor.ManifestSHA256 || repair.ManifestBase64 != base64.StdEncoding.EncodeToString(trustedRaw) || repair.Pointer != trustedPointer) {
			return timelineExisting{}, captureFail("email_source_recovery_pending")
		}
		receipt := receiptFor(provider, trustedManifest.Status, identity.MailboxID, identity.MailID, captureID, trustedManifest.Attachments,
			captureFileRef{Path: descriptor.ManifestPath, SHA256: descriptor.ManifestSHA256}, "unknown")
		if verifyErr := c.verifyReceipt(receipt); verifyErr == nil {
			if _, err := c.dir(ownerRoot, "index", identity.MailboxID, identity.MailID); err != nil {
				return timelineExisting{}, captureFail("email_local_io")
			}
			if err := replaceJSONFile(index, trustedPointer, false); err != nil {
				return timelineExisting{}, captureFail("email_local_io")
			}
			return timelineExisting{existing: &existingCaptureResult{receipt: receipt}}, nil
		} else if !softCaptureError(verifyErr) {
			return timelineExisting{}, captureFail("email_local_io")
		}
		if !hasRepair {
			quarantine, err := c.dir(ownerRoot, "quarantine", identity.MailboxID, identity.MailID, captureID+"_"+randomUUID())
			if err != nil {
				return timelineExisting{}, err
			}
			repair = timelineRepair{SchemaVersion: 1, Provider: provider, InvocationID: invocationID, Identity: identity, CaptureID: captureID, Pointer: trustedPointer,
				ManifestSHA256: descriptor.ManifestSHA256, ManifestBase64: base64.StdEncoding.EncodeToString(trustedRaw), Quarantine: c.rel(quarantine), StoreBound: true}
			if _, err := c.dir(ownerRoot, "index", identity.MailboxID, identity.MailID); err != nil {
				return timelineExisting{}, err
			}
			if err := replaceJSONFile(recoveryPath, repair, true); err != nil {
				return timelineExisting{}, err
			}
		}
		source, err := c.abs(filepath.ToSlash(filepath.Dir(filepath.FromSlash(descriptor.ManifestPath))))
		if err != nil {
			return timelineExisting{}, err
		}
		quarantine, _ := c.abs(repair.Quarantine)
		if real, err := filepath.EvalSymlinks(source); err == nil {
			if real != source {
				return timelineExisting{}, captureFail("email_source_recovery_pending")
			}
			if err := renameIfExists(source, filepath.Join(quarantine, "source")); err != nil {
				return timelineExisting{}, err
			}
		}
		if err := renameIfExists(index, filepath.Join(quarantine, "index.json")); err != nil {
			return timelineExisting{}, err
		}
		return timelineExisting{repair: &repair}, nil
	}
	if hasRepair {
		existing, err := c.existingCapture(ownerRoot, provider, invocationID, nil, "", identity, captureID, ownerScope)
		if err != nil && !softCaptureError(err) {
			return timelineExisting{}, captureFail("email_local_io")
		}
		if existing != nil {
			return timelineExisting{existing: existing}, nil
		}
		if _, ok := captureManifestDate(repair.Pointer.ManifestPath, ownerScope, identity.MailboxID, identity.MailID, captureID); !ok {
			return timelineExisting{}, captureFail("email_source_recovery_pending")
		}
		source, err := c.abs(filepath.ToSlash(filepath.Dir(filepath.FromSlash(repair.Pointer.ManifestPath))))
		if err != nil {
			return timelineExisting{}, captureFail("email_source_recovery_pending")
		}
		quarantine, _ := c.abs(repair.Quarantine)
		if raw, err := os.ReadFile(filepath.Join(source, "capture.json")); err == nil {
			if real, err := filepath.EvalSymlinks(source); err != nil || real != source || digestBytes(raw) != repair.ManifestSHA256 {
				return timelineExisting{}, captureFail("email_source_recovery_pending")
			}
			if err := renameIfExists(source, filepath.Join(quarantine, "source")); err != nil {
				return timelineExisting{}, err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return timelineExisting{}, err
		}
		if err := renameIfExists(index, filepath.Join(quarantine, "index.json")); err != nil {
			return timelineExisting{}, err
		}
		return timelineExisting{repair: &repair}, nil
	}
	existing, err := c.existingCapture(ownerRoot, provider, invocationID, nil, "", identity, captureID, ownerScope)
	if err == nil && existing != nil {
		return timelineExisting{existing: existing}, nil
	}
	if !softCaptureError(err) {
		return timelineExisting{}, captureFail("email_local_io")
	}
	var pointer capturePointer
	found, _, readErr := readJSONFile(index, &pointer)
	if readErr != nil && captureErrorCode(readErr) != "email_capture_invalid" {
		return timelineExisting{}, readErr
	}
	if err == nil && !found {
		return timelineExisting{}, nil
	}
	// A dangling or invalid pointer: quarantine the exact evidence and stop.
	datePath, ok := captureManifestDate(pointer.ManifestPath, ownerScope, identity.MailboxID, identity.MailID, captureID)
	if !found || pointer.CaptureID != captureID || pointer.MailID != identity.MailID || pointer.MailboxID != identity.MailboxID || !ok || datePath != pointer.DatePath {
		return timelineExisting{}, captureFail("email_source_recovery_pending")
	}
	source, err := c.abs(filepath.ToSlash(filepath.Dir(filepath.FromSlash(pointer.ManifestPath))))
	if err != nil {
		return timelineExisting{}, captureFail("email_source_recovery_pending")
	}
	if real, err := filepath.EvalSymlinks(source); err != nil || real != source {
		return timelineExisting{}, captureFail("email_source_recovery_pending")
	}
	raw, err := os.ReadFile(filepath.Join(source, "capture.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return timelineExisting{}, err
	}
	var manifest captureManifestRead
	if raw == nil || json.Unmarshal(raw, &manifest) != nil || manifest.Provider != provider || manifest.InvocationID != invocationID || manifest.MailID != identity.MailID ||
		manifest.MailboxID != identity.MailboxID || manifest.CaptureID != captureID || manifest.DatePath != pointer.DatePath || len(manifest.Files) != 1 ||
		manifest.Files[0].Path != filepath.ToSlash(filepath.Dir(filepath.FromSlash(pointer.ManifestPath)))+"/message.eml" || !captureDigestPattern.MatchString(manifest.Files[0].SHA256) {
		return timelineExisting{}, captureFail("email_source_recovery_pending")
	}
	quarantine, err := c.dir(ownerRoot, "quarantine", identity.MailboxID, identity.MailID, captureID+"_"+randomUUID())
	if err != nil {
		return timelineExisting{}, err
	}
	record := timelineRepair{SchemaVersion: 1, Provider: provider, InvocationID: invocationID, Identity: identity, CaptureID: captureID, Pointer: pointer,
		ManifestSHA256: digestBytes(raw), ManifestBase64: base64.StdEncoding.EncodeToString(raw), Quarantine: c.rel(quarantine)}
	if err := replaceJSONFile(recoveryPath, record, true); err != nil {
		return timelineExisting{}, err
	}
	if err := os.Rename(source, filepath.Join(quarantine, "source")); err != nil {
		return timelineExisting{}, err
	}
	if err := os.Rename(index, filepath.Join(quarantine, "index.json")); err != nil {
		return timelineExisting{}, err
	}
	_ = syncDir(quarantine)
	_ = syncDir(filepath.Dir(source))
	_ = syncDir(filepath.Dir(index))
	return timelineExisting{}, captureFail("email_source_recovery_pending")
}

func trustedRecoveryManifest(v *app.EmailCaptureVersion, provider string, identity captureIdentity, captureID, ownerScope, invocation string) ([]byte, captureManifestRead, capturePointer, error) {
	pending := captureFail("email_source_recovery_pending")
	raw := []byte(v.ManifestJSON)
	var manifest captureManifestRead
	if json.Unmarshal(raw, &manifest) != nil {
		return nil, captureManifestRead{}, capturePointer{}, pending
	}
	datePath, ok := captureManifestDate(v.ManifestPath, ownerScope, identity.MailboxID, identity.MailID, captureID)
	if len(raw) > 64<<10 || digestBytes(raw) != v.ManifestSHA256 || v.ID != captureID || !ok ||
		manifest.SchemaVersion != 1 || manifest.Stage != "script_capture" || manifest.Provider != provider || manifest.InvocationID != invocation || manifest.CaptureID != captureID ||
		manifest.MailboxID != identity.MailboxID || manifest.MailID != identity.MailID || !strings.EqualFold(manifest.AccountAddress, identity.AccountAddress) || manifest.ProviderMessageID != identity.ProviderMessageID || manifest.DatePath != datePath ||
		(manifest.Status != "collected" && manifest.Status != "partial") || manifest.Attachments == nil || len(manifest.Attachments) != 0 ||
		len(manifest.Files) != 1 || manifest.Files[0].Bytes < 1 || manifest.Files[0].Bytes > captureOriginalMaxBytes || manifest.Files[0].Path != v.OriginalPath || manifest.Files[0].SHA256 != v.OriginalSHA256 ||
		v.OriginalPath != filepath.ToSlash(filepath.Dir(filepath.FromSlash(v.ManifestPath)))+"/message.eml" {
		return nil, captureManifestRead{}, capturePointer{}, pending
	}
	return raw, manifest, capturePointer{SchemaVersion: 1, CaptureID: captureID, MailboxID: identity.MailboxID, MailID: identity.MailID, DatePath: datePath, ManifestPath: v.ManifestPath}, nil
}

// restoreTimelineManifest reuses the exact prior manifest when the new bytes
// are the same original; different bytes are a source conflict.
func restoreTimelineManifest(repair *timelineRepair, ownerScope, provider string, identity captureIdentity, captureID, invocation string, staged *stagedCapture) error {
	raw, err := base64.StdEncoding.DecodeString(repair.ManifestBase64)
	if err != nil || repair.SchemaVersion != 1 || repair.Provider != provider || repair.InvocationID != invocation || repair.CaptureID != captureID ||
		repair.Identity.MailID != identity.MailID || repair.Identity.MailboxID != identity.MailboxID || digestBytes(raw) != repair.ManifestSHA256 {
		return captureFail("email_source_recovery_pending")
	}
	if _, ok := captureManifestDate(repair.Pointer.ManifestPath, ownerScope, identity.MailboxID, identity.MailID, captureID); !ok {
		return captureFail("email_source_recovery_pending")
	}
	var manifest captureManifestRead
	if json.Unmarshal(raw, &manifest) != nil || len(manifest.Files) != 1 || manifest.Files[0].SHA256 != staged.inspected.SHA256 || manifest.Files[0].Bytes != staged.inspected.Bytes {
		return captureFail("email_source_conflict")
	}
	staged.manifestBytes = raw
	staged.manifest.Status = manifest.Status
	staged.manifest.Attachments = manifest.Attachments
	staged.manifestRel = repair.Pointer.ManifestPath
	staged.pointer = repair.Pointer
	return nil
}

// relocate points a restored capture at the original source directory.
func (c captureFS) relocate(staged *stagedCapture) error {
	manifest, err := c.abs(staged.manifestRel)
	if err != nil {
		return err
	}
	staged.finalDir = filepath.Dir(manifest)
	staged.sourcesDir = filepath.Dir(staged.finalDir)
	return nil
}
