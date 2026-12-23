// Package mailzone copies synchronized mail into the mail/ directory of the
// JingSi data zone. The gateway's own store stays the source of truth for the
// workbench; the zone is a second, append-only copy that JingSi lists and IMMS
// reads. The layout is defined in InfiniCenter,
// ProjectGroup-2/contracts/DataZone. SparkClaw writes mail/ and nothing else.
package mailzone

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	schemaVersion   = 1
	maxLine         = 4 << 20
	maxBodyText     = 1 << 20
	bodyPending     = "pending"
	bodyReady       = "ready"
	originalPresent = "available"
	originalPurged  = "purged"
	originalMissing = "missing"

	reasonUserDeleted = "user_deleted"
	reasonSuperseded  = "superseded"
)

var (
	errUnavailable = errors.New("mail zone is unavailable")
	errCorrupt     = errors.New("mail zone content is not readable")
	component      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

type mailboxMeta struct {
	SchemaVersion int    `json:"schema_version"`
	MailboxID     string `json:"mailbox_id"`
	Provider      string `json:"provider"`
	Address       string `json:"address"`
	Active        bool   `json:"active"`
	UpdatedAt     string `json:"updated_at"`
}

type indexRecord struct {
	RecordID   string   `json:"record_id"`
	Revision   int64    `json:"revision"`
	MailboxID  string   `json:"mailbox_id"`
	Direction  string   `json:"direction"`
	Folder     string   `json:"folder"`
	ReceivedAt string   `json:"received_at"`
	Subject    string   `json:"subject"`
	From       []string `json:"from"`
	To         []string `json:"to"`
	CC         []string `json:"cc"`
	// ConversationID is the event SparkClaw's analysis put the mail in;
	// ProviderThreadID is the provider's own thread within the mailbox.
	ConversationID   string `json:"conversation_id,omitempty"`
	ProviderThreadID string `json:"provider_thread_id,omitempty"`
	MessageID        string `json:"message_id,omitempty"`
	HasAttachments   bool   `json:"has_attachments"`
	BodyState        string `json:"body_state"`
	BodyVersion      string `json:"body_version,omitempty"`
	// Original says whether message.eml and the attachments are in the zone.
	// Absent while the body is pending.
	Original      string `json:"original,omitempty"`
	WrittenAt     string `json:"written_at"`
	SchemaVersion int    `json:"schema_version"`
}

type bodyAttachment struct {
	Part     string `json:"part"`
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Path     string `json:"path,omitempty"`
}

type bodyRecord struct {
	SchemaVersion   int              `json:"schema_version"`
	RecordID        string           `json:"record_id"`
	BodyVersion     string           `json:"body_version"`
	Subject         string           `json:"subject"`
	From            []string         `json:"from"`
	To              []string         `json:"to"`
	CC              []string         `json:"cc"`
	ReplyTo         []string         `json:"reply_to"`
	MessageID       string           `json:"message_id,omitempty"`
	ReplyReferences []string         `json:"reply_references"`
	ReceivedAt      string           `json:"received_at"`
	BodyText        string           `json:"body_text"`
	BodyTruncated   bool             `json:"body_truncated,omitempty"`
	Attachments     []bodyAttachment `json:"attachments"`
	Complete        bool             `json:"complete"`
}

type tombstone struct {
	RecordID       string `json:"record_id"`
	TargetKind     string `json:"target_kind"`
	TargetRecordID string `json:"target_record_id"`
	Reason         string `json:"reason"`
	DeletedAt      string `json:"deleted_at"`
	SchemaVersion  int    `json:"schema_version"`
}

type written struct {
	revision    int64
	digest      string
	mailboxID   string
	bodyState   string
	bodyVersion string
	original    string
}

// zone is one mail/ directory. What has been written is read back from its own
// files, so nothing else has to be kept in step with it. It is used by one
// goroutine at a time.
type zone struct {
	dir     string
	records map[string]written
	deleted map[string]bool
	metas   map[string]mailboxMeta
	now     func() time.Time
}

func openZone(dir string, now func() time.Time) (*zone, error) {
	// JingSi creates the zone and its manifest. Without the manifest the
	// directory is not mounted, and writing would put mail somewhere else.
	manifest := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(dir))), "MANIFEST.json")
	if info, err := os.Lstat(manifest); err != nil || !info.Mode().IsRegular() {
		return nil, errUnavailable
	}
	if err := os.MkdirAll(filepath.Join(dir, "mailboxes"), 0o700); err != nil {
		return nil, errors.Join(errUnavailable, err)
	}
	z := &zone{dir: dir, now: now, records: map[string]written{}, deleted: map[string]bool{}, metas: map[string]mailboxMeta{}}
	if err := readLines(z.tombstonePath(), func(line []byte) error {
		var record tombstone
		if json.Unmarshal(line, &record) != nil || record.TargetRecordID == "" {
			return errCorrupt
		}
		z.deleted[record.TargetRecordID] = true
		return nil
	}); err != nil {
		return nil, err
	}
	boxes, err := os.ReadDir(filepath.Join(dir, "mailboxes"))
	if err != nil {
		return nil, errors.Join(errUnavailable, err)
	}
	for _, box := range boxes {
		if !box.IsDir() || !component.MatchString(box.Name()) {
			continue
		}
		var meta mailboxMeta
		if raw, err := os.ReadFile(filepath.Join(dir, "mailboxes", box.Name(), "meta.json")); err == nil && json.Unmarshal(raw, &meta) == nil {
			z.metas[box.Name()] = meta
		}
		months, err := filepath.Glob(filepath.Join(dir, "mailboxes", box.Name(), "index", "*.jsonl"))
		if err != nil {
			return nil, err
		}
		for _, month := range months {
			if err := readLines(month, func(line []byte) error {
				var record indexRecord
				if json.Unmarshal(line, &record) != nil || record.RecordID == "" {
					return errCorrupt
				}
				if record.Revision > z.records[record.RecordID].revision {
					z.remember(record)
				}
				return nil
			}); err != nil {
				return nil, err
			}
		}
	}
	return z, nil
}

func (z *zone) remember(record indexRecord) {
	z.records[record.RecordID] = written{revision: record.Revision, digest: record.digest(), mailboxID: record.MailboxID,
		bodyState: record.BodyState, bodyVersion: record.BodyVersion, original: record.Original}
}

func (r indexRecord) digest() string {
	r.Revision, r.WrittenAt = 0, ""
	raw, _ := json.Marshal(r)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (z *zone) tombstonePath() string { return filepath.Join(z.dir, "tombstones.jsonl") }

func (z *zone) messageDir(mailboxID, recordID string) string {
	return filepath.Join(z.dir, "mailboxes", mailboxID, "messages", recordID)
}

func (z *zone) putMeta(meta mailboxMeta) error {
	if !component.MatchString(meta.MailboxID) {
		return errCorrupt
	}
	meta.SchemaVersion, meta.UpdatedAt = schemaVersion, z.metas[meta.MailboxID].UpdatedAt
	if z.metas[meta.MailboxID] == meta && meta.UpdatedAt != "" {
		return nil
	}
	meta.UpdatedAt = stamp(z.now())
	if err := writeJSON(filepath.Join(z.dir, "mailboxes", meta.MailboxID, "meta.json"), meta); err != nil {
		return err
	}
	z.metas[meta.MailboxID] = meta
	return nil
}

// append writes the next revision of a mail, unless nothing changed.
func (z *zone) append(record indexRecord, received time.Time) error {
	last := z.records[record.RecordID]
	record.SchemaVersion = schemaVersion
	if last.revision > 0 && last.digest == record.digest() {
		return nil
	}
	record.Revision, record.WrittenAt = last.revision+1, stamp(z.now())
	file := filepath.Join(z.dir, "mailboxes", record.MailboxID, "index", received.UTC().Format("2006-01")+".jsonl")
	if err := appendLine(file, record); err != nil {
		return err
	}
	z.remember(record)
	return nil
}

// source opens one workspace file of the mail being written.
type source func(workspacePath string) (io.ReadCloser, error)

// putMessage replaces the files of one mail. Every file is complete before the
// index row that announces it. original is the workspace path and digest of the
// raw message, empty when it is gone.
func (z *zone) putMessage(mailboxID string, body bodyRecord, original, originalSHA256 string, paths []string, open source) error {
	dir := z.messageDir(mailboxID, body.RecordID)
	if original != "" {
		if err := copyFile(filepath.Join(dir, "message.eml"), original, originalSHA256, open); err != nil {
			return err
		}
	} else if err := os.Remove(filepath.Join(dir, "message.eml")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	kept := map[string]bool{}
	for i := range body.Attachments {
		item := &body.Attachments[i]
		if original == "" || paths[i] == "" || !component.MatchString(item.Part) {
			continue
		}
		relative := path.Join("attachments", item.Part, safeName(item.Name))
		// One unreadable attachment does not hold the message back; it is
		// listed without a path.
		if err := copyFile(filepath.Join(dir, filepath.FromSlash(relative)), paths[i], item.SHA256, open); errors.Is(err, errSource) {
			continue
		} else if err != nil {
			return err
		}
		item.Path, kept[item.Part] = relative, true
	}
	parts, err := os.ReadDir(filepath.Join(dir, "attachments"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, part := range parts {
		if !kept[part.Name()] {
			if err := os.RemoveAll(filepath.Join(dir, "attachments", part.Name())); err != nil {
				return err
			}
		}
	}
	return writeJSON(filepath.Join(dir, "body.json"), body)
}

// delete writes the tombstone first; a crash before the files are gone is
// repaired by sweepDeleted.
func (z *zone) delete(recordID, reason string) error {
	last, known := z.records[recordID]
	if !known {
		return nil
	}
	if !z.deleted[recordID] {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return err
		}
		if err := appendLine(z.tombstonePath(), tombstone{RecordID: "tombstone_" + hex.EncodeToString(id[:]), TargetKind: "record",
			TargetRecordID: recordID, Reason: reason, DeletedAt: stamp(z.now()), SchemaVersion: schemaVersion}); err != nil {
			return err
		}
		z.deleted[recordID] = true
	}
	return os.RemoveAll(z.messageDir(last.mailboxID, recordID))
}

func (z *zone) sweepDeleted() error {
	for recordID := range z.deleted {
		if err := z.delete(recordID, reasonUserDeleted); err != nil {
			return err
		}
	}
	return nil
}

var errSource = errors.New("mail source file is not usable")

func copyFile(target, workspacePath, wantSHA256 string, open source) error {
	in, err := open(workspacePath)
	if err != nil {
		return errors.Join(errSource, err)
	}
	defer in.Close()
	return replaceFile(target, func(out io.Writer) error {
		sum := sha256.New()
		if _, err := io.Copy(io.MultiWriter(out, sum), in); err != nil {
			return err
		}
		if wantSHA256 != "" && hex.EncodeToString(sum.Sum(nil)) != wantSHA256 {
			return errSource
		}
		return nil
	})
}

func writeJSON(target string, value any) error {
	raw, err := encodeLine(value)
	if err != nil {
		return err
	}
	return replaceFile(target, func(out io.Writer) error { _, err := out.Write(raw); return err })
}

func replaceFile(target string, fill func(io.Writer) error) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".tmp-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = fill(file)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), target)
	}
	if err != nil {
		return err
	}
	return syncDir(dir)
}

// appendLine cuts a line that a crash left unfinished, then appends with one
// write and syncs.
func appendLine(target string, value any) error {
	line, err := encodeLine(value)
	if err != nil {
		return err
	}
	if len(line) > maxLine {
		return fmt.Errorf("mail zone record is too long")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(target, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	end, err := completeSize(file)
	if err != nil {
		return err
	}
	if err := file.Truncate(end); err != nil {
		return err
	}
	if _, err := file.WriteAt(line, end); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if end == 0 {
		return syncDir(filepath.Dir(target))
	}
	return nil
}

// completeSize is the size up to and including the last newline.
func completeSize(file *os.File) (int64, error) {
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	buffer := make([]byte, 64<<10)
	for end := info.Size(); end > 0; {
		start := max(0, end-int64(len(buffer)))
		part := buffer[:end-start]
		if _, err := file.ReadAt(part, start); err != nil {
			return 0, err
		}
		if at := bytes.LastIndexByte(part, '\n'); at >= 0 {
			return start + int64(at) + 1, nil
		}
		end = start
	}
	return 0, nil
}

func readLines(name string, each func([]byte) error) error {
	raw, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.Join(errUnavailable, err)
	}
	for {
		at := bytes.IndexByte(raw, '\n')
		if at < 0 {
			return nil // an unfinished line is not a record
		}
		if err := each(raw[:at]); err != nil {
			return err
		}
		raw = raw[at+1:]
	}
}

func encodeLine(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func syncDir(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func safeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	name, _ = bounded(name, 200)
	if strings.Trim(name, ". ") == "" {
		return "file"
	}
	return name
}

func stamp(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
