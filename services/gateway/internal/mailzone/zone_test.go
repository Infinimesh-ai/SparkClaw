package mailzone

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPutMessageCopiesAttachmentsInsideTheMessageDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "v1/spaces/s/mail")
	if err := os.MkdirAll(filepath.Join(root, "v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := openZone(dir, time.Now); err == nil {
		t.Fatal("opened a zone without a manifest")
	}
	if err := os.WriteFile(filepath.Join(root, "v1/MANIFEST.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	z, err := openZone(dir, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("content"))
	digest := hex.EncodeToString(sum[:])
	open := func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("content")), nil }
	body := func() bodyRecord {
		return bodyRecord{RecordID: "mail_1", Attachments: []bodyAttachment{
			{Part: "part_0", Name: "../../报价.pdf", SHA256: digest},
			{Part: "part_1", Name: "changed.pdf", SHA256: strings.Repeat("0", 64)},
			{Part: "part_2", Name: "not-kept.zip"},
		}}
	}
	value := body()
	if err := z.putMessage("box", value, "message.eml", digest, []string{"a", "b", ""}, open); err != nil {
		t.Fatal(err)
	}
	if got := value.Attachments; got[0].Path != "attachments/part_0/.._.._报价.pdf" || got[1].Path != "" || got[2].Path != "" {
		t.Fatalf("paths %+v", got)
	}
	message := z.messageDir("box", "mail_1")
	if raw, err := os.ReadFile(filepath.Join(message, value.Attachments[0].Path)); err != nil || string(raw) != "content" {
		t.Fatalf("attachment %q %v", raw, err)
	}
	if err := z.putMessage("box", body(), "", "", []string{"a", "b", ""}, open); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(message)
	parts, _ := os.ReadDir(filepath.Join(message, "attachments"))
	if len(parts) != 0 || len(entries) != 2 {
		t.Fatalf("left %v %v", entries, parts)
	}
}

func TestBoundedKeepsWholeCharacters(t *testing.T) {
	if got, cut := bounded("邮件", 4); got != "邮" || !cut {
		t.Fatalf("%q %v", got, cut)
	}
}
