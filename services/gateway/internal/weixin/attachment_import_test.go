package weixin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func TestAttachmentImportFailureAsksForCompleteSourceWithoutRunningModel(t *testing.T) {
	for _, test := range []struct {
		name, text, filename, want string
		partial, downloadFails     bool
	}{
		{name: "file only", filename: strings.Repeat("成绩", 40) + ".txt", want: "文件名过长"},
		{name: "partial source with instruction", text: "总结这些附件", filename: strings.Repeat("成绩", 40) + ".txt", want: "文件名过长", partial: true},
		{name: "download unavailable", text: "总结附件", filename: "source.txt", want: "未能读取", downloadFails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var answer string
			sends := 0
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/file" {
					if test.downloadFails {
						http.Error(w, "unavailable", 503)
					} else {
						_, _ = w.Write([]byte("source content"))
					}
					return
				}
				if r.URL.Path != "/ilink/bot/sendmessage" {
					http.NotFound(w, r)
					return
				}
				var payload struct {
					Msg struct {
						ItemList []struct {
							TextItem struct {
								Text string `json:"text"`
							} `json:"text_item"`
						} `json:"item_list"`
					} `json:"msg"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if len(payload.Msg.ItemList) > 0 {
					answer = payload.Msg.ItemList[0].TextItem.Text
				}
				sends++
				if sends == 1 {
					http.Error(w, "retry delivery", 503)
					return
				}
				_, _ = w.Write([]byte(`{"ret":0}`))
			}))
			defer provider.Close()
			cfg := config.Default()
			cfg.Workspaces.DefaultRoot = t.TempDir()
			cfg.Tools.Notifications.Channels["weixin"] = config.NotificationChannelConfig{Enabled: true, Provider: "openclaw-weixin-qr", BaseURL: provider.URL, Token: "synthetic-token"}
			st := store.NewMemoryStore()
			binding := storetest.MustCreateNotificationBinding(t, st, app.NotificationBinding{ID: "bind-import", OwnerID: app.DefaultOwnerID, Channel: "weixin", Provider: "openclaw-weixin-qr", Status: "active", ExternalUserID: "wx-user", BaseURL: provider.URL})
			runtime := &fakeAgentRuntime{}
			dispatcher := NewDispatcherWithConfig(st, runtime, cfg)
			syncer := NewSyncer(st).WithConfig(cfg).WithDispatcher(dispatcher)
			items := []updateItem{{Type: 4, FileItem: fileItem{FileName: test.filename, Media: cdnMedia{FullURL: provider.URL + "/file"}}}}
			if test.text != "" {
				items = append(items, updateItem{Type: 1, TextItem: updateTextItem{Text: test.text}})
			}
			if test.partial {
				items = append(items, updateItem{Type: 4, FileItem: fileItem{FileName: "good.txt", Media: cdnMedia{FullURL: provider.URL + "/file"}}})
			}
			batch := inboundBatch{Binding: binding, Cursor: "done", Msgs: []inboundEnvelope{{FromUserID: "wx-user", ContextToken: "ctx", ExternalID: "import-1", Items: items}}}
			syncer.processBatch(t.Context(), weixinTestRuntimeScope(), batch)
			syncer.processBatch(t.Context(), weixinTestRuntimeScope(), batch)
			if !strings.Contains(answer, test.want) || sends != 2 {
				t.Fatalf("failure/retry reply = %q (%d sends)", answer, sends)
			}
			if runtime.handled != 0 || runtime.executed != 0 {
				t.Fatal("incomplete source entered the model")
			}
			session, ok := storetest.MustFindExternalChatSession(t, st, binding.ID, "wx-user", "")
			if !ok {
				t.Fatal("source conversation was not retained")
			}
			messages := storetest.MustListMessages(t, st, session.LinkedSessionID)
			if len(messages) != 1 || !messages[0].FilesUnavailable {
				t.Fatalf("missing-source state/retry was not preserved: %#v", messages)
			}
			if test.text != "" && messages[0].Content != test.text {
				t.Fatal("original instruction changed")
			}
			if test.partial && len(messages[0].Attachments) != 1 {
				t.Fatal("successfully imported attachment was discarded")
			}
		})
	}
}
