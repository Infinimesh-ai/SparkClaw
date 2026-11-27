package emailautomation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func validReadRequest() ReadRequest {
	return ReadRequest{Provider: app.EmailProviderGmail, Account: app.EmailAccountDefault, OwnerScope: strings.Repeat("a", 64), InvocationID: "read:test", BrowserCredentialGeneration: 7, ProbeRevision: 1, ScriptRevision: 1, SettingVersion: 1}
}

func validReadOutput() string {
	mailbox := "mb_" + strings.Repeat("b", 32)
	mail := "mail_" + strings.Repeat("c", 32)
	capture := "cap_" + strings.Repeat("d", 32)
	raw, _ := json.Marshal(map[string]any{"schema_version": 1, "status": "collected", "provider": "gmail", "capture": app.EmailCaptureReceipt{
		ManifestPath: "email/2026/09/07/" + strings.Repeat("a", 64) + "/" + mailbox + "/" + mail + "/source/" + capture + "/capture.json", ManifestSHA256: "sha256:" + strings.Repeat("e", 64), MailID: mail, MailboxID: mailbox, CaptureID: capture, AttachmentsCount: 1, ReadState: "read",
	}})
	return string(raw)
}

func TestReadRunnerBindsCaptureScriptAndRejectsInvalidReceipts(t *testing.T) {
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	// The runner builds the receipt from the page answer and the committed
	// files, then passes it through decodeReadReceipt, as every journal
	// replay does too.
	message := func() *pageMessage {
		return &pageMessage{AccountAddress: "owner@example.test", ProviderMessageID: "message", ProviderSelectionID: "message", Folder: "inbox", ReadState: "read"}
	}
	for name, page := range map[string]func(save func(int, []byte) pageOriginal) any{
		"collected": func(save func(int, []byte) pageOriginal) any {
			original := save(0, []byte(testEML))
			return pageReadResult{SchemaVersion: 1, Status: "collected", Provider: "gmail", Message: message(), Original: &original}
		},
		"empty": func(func(int, []byte) pageOriginal) any {
			return pageReadResult{SchemaVersion: 1, Status: "empty", Provider: "gmail"}
		},
		"partial": func(save func(int, []byte) pageOriginal) any {
			original := save(0, []byte(testEML))
			return pageReadResult{SchemaVersion: 1, Status: "partial", Provider: "gmail", Message: message(), Original: &original}
		},
		"wrong provider": func(func(int, []byte) pageOriginal) any {
			return pageReadResult{SchemaVersion: 1, Status: "empty", Provider: "outlook"}
		},
		"wrong state": func(save func(int, []byte) pageOriginal) any {
			original, m := save(0, []byte(testEML)), message()
			m.ReadState = "sent"
			return pageReadResult{SchemaVersion: 1, Status: "collected", Provider: "gmail", Message: m, Original: &original}
		},
		"content leakage": func(func(int, []byte) pageOriginal) any {
			return map[string]any{"schema_version": 1, "status": "empty", "provider": "gmail", "body": "private"}
		},
		"missing message": func(save func(int, []byte) pageOriginal) any {
			original := save(0, []byte(testEML))
			return pageReadResult{SchemaVersion: 1, Status: "collected", Provider: "gmail", Original: &original}
		},
		"missing original": func(func(int, []byte) pageOriginal) any {
			return pageReadResult{SchemaVersion: 1, Status: "collected", Provider: "gmail", Message: message()}
		},
		"empty with message": func(func(int, []byte) pageOriginal) any {
			return pageReadResult{SchemaVersion: 1, Status: "empty", Provider: "gmail", Message: message()}
		},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			browser := newMailFixture(t, provider.ID, &now)
			var input map[string]any
			browser.handle = func(_ string, params map[string]any, save func(int, []byte) pageOriginal) any {
				input = params
				return page(save)
			}
			result, err := browser.runner.Read(t.Context(), provider, validReadRequest())
			if browser.count("read") != 1 || len(browser.handlers()) != 1 {
				t.Fatalf("handlers = %v", browser.handlers())
			}
			if input["owner_scope"] != strings.Repeat("a", 64) || input["operation"] != "read" || input["query"] != nil {
				t.Fatalf("input=%v", input)
			}
			if name != "collected" && name != "empty" {
				if ErrorCode(err) != app.ToolErrorEmailScriptInvalidOutput {
					t.Fatalf("error=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if result.Status != name || (name == "collected") != (result.Capture != nil) || result.BrowserCredentialGeneration != 7 || result.ScriptRevision != provider.Read.Revision {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestReadReceiptDecoderRejectsInvalidReceipts(t *testing.T) {
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	valid := validReadOutput()
	for name, raw := range map[string]string{
		"valid": valid, "partial": strings.Replace(valid, `"status":"collected"`, `"status":"partial"`, 1),
		"empty":                `{"schema_version":1,"status":"empty","provider":"gmail","capture":null}`,
		"missing":              `{"schema_version":1,"status":"empty","provider":"gmail"}`,
		"null":                 `{"schema_version":1,"status":"collected","provider":"gmail","capture":null}`,
		"cross owner":          strings.Replace(valid, "/"+strings.Repeat("a", 64)+"/", "/"+strings.Repeat("f", 64)+"/", 1),
		"traversal":            strings.Replace(valid, "email/", "../email/", 1),
		"legacy flat layout":   strings.Replace(valid, "email/2026/09/07/", "email/", 1),
		"impossible month":     strings.Replace(valid, "email/2026/09/07/", "email/2026/13/07/", 1),
		"impossible day":       strings.Replace(valid, "email/2026/09/07/", "email/2026/09/32/", 1),
		"extra path segment":   strings.Replace(valid, "email/2026/09/07/", "email/2026/09/07/x/", 1),
		"wrong provider":       strings.Replace(valid, `"provider":"gmail"`, `"provider":"outlook"`, 1),
		"wrong state":          strings.Replace(valid, `"read_state":"read"`, `"read_state":"sent"`, 1),
		"missing count":        strings.Replace(valid, `"attachments_count":1,`, ``, 1),
		"too many attachments": strings.Replace(valid, `"attachments_count":1`, `"attachments_count":21`, 1),
		"content leakage":      strings.Replace(valid, `"status":"collected"`, `"body":"private","status":"collected"`, 1),
		"trailing":             valid + ` {}`, "oversized": strings.Repeat(" ", 64<<10) + valid,
	} {
		t.Run(name, func(t *testing.T) {
			result, err := decodeReadReceipt([]byte(raw), provider, validReadRequest(), 7, provider.Read)
			if name != "valid" && name != "partial" && name != "empty" {
				if ErrorCode(err) != app.ToolErrorEmailScriptInvalidOutput {
					t.Fatalf("error=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if result.Status != "empty" && result.Capture == nil {
				t.Fatal("missing capture")
			}
		})
	}
}

func TestReadRunnerRejectsBindingsBeforeBrowser(t *testing.T) {
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	for _, mutate := range []func(*ReadRequest){func(r *ReadRequest) { r.BrowserCredentialGeneration = 8 }, func(r *ReadRequest) { r.ScriptRevision = 2 }, func(r *ReadRequest) { r.OwnerScope = "../other" }, func(r *ReadRequest) { r.Account = "other" }} {
		now := time.Now().UTC()
		browser := newMailFixture(t, provider.ID, &now)
		request := validReadRequest()
		mutate(&request)
		if _, err := browser.runner.Read(t.Context(), provider, request); err == nil || len(browser.handlers()) != 0 {
			t.Fatalf("err=%v handlers=%v", err, browser.handlers())
		}
	}
}

func TestReadControllerDerivesOwnerScopeAndRejectsChangedSettings(t *testing.T) {
	st := store.NewMemoryStore()
	checkedAt := time.Now().UTC()
	setting, err := st.UpdateEmailProviderSetting(t.Context(), app.EmailProviderSetting{OwnerID: "owner", Provider: app.EmailProviderGmail, Account: app.EmailAccountDefault, Enabled: true, State: app.EmailStateReady, LastCheckedAt: &checkedAt}, 0)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeScriptRunner{readResult: ReadResult{Status: "empty"}}
	controller := NewController(st, DefaultRegistry(), nil, runner)
	request := validReadRequest()
	request.SettingVersion = setting.Version
	if _, err := controller.ReadForOwner(t.Context(), "owner", request); err != nil || len(runner.readCalls) != 1 {
		t.Fatalf("err=%v", err)
	}
	digest := sha256.Sum256([]byte("owner"))
	if runner.readCalls[0].OwnerScope != hex.EncodeToString(digest[:]) {
		t.Fatal("caller-controlled scope reached runner")
	}
	if _, err := controller.ReadForOwner(t.Context(), "other", request); ErrorCode(err) != app.ToolErrorEmailAdmissionStale {
		t.Fatalf("owner err=%v", err)
	}
	request.SettingVersion++
	if _, err := controller.ReadForOwner(t.Context(), "owner", request); ErrorCode(err) != app.ToolErrorEmailAdmissionStale || len(runner.readCalls) != 1 {
		t.Fatalf("stale err=%v", err)
	}
}
