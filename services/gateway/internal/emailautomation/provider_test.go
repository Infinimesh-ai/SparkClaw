package emailautomation

import (
	"slices"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestRegistryMatchesProviderNamesWithoutASCIISubstringCollisions(t *testing.T) {
	registry := DefaultRegistry()
	for _, test := range []struct {
		request string
		want    []string
	}{
		{request: "请用 QQ邮箱 给同事发邮件", want: []string{app.EmailProviderQQMail}},
		{request: "Send it through Gmail", want: []string{app.EmailProviderGmail}},
		{request: "Use Outlook Mail", want: []string{app.EmailProviderOutlook}},
		{request: "This outlookish theme is unrelated", want: nil},
		{request: "Compare Gmail and Outlook", want: []string{app.EmailProviderGmail, app.EmailProviderOutlook}},
	} {
		t.Run(test.request, func(t *testing.T) {
			matches := registry.MatchRequest(test.request)
			if len(matches) != len(test.want) {
				t.Fatalf("matches = %#v, want %v", matches, test.want)
			}
			for index := range matches {
				if matches[index].ID != test.want[index] {
					t.Fatalf("matches = %#v, want %v", matches, test.want)
				}
			}
		})
	}
}

func TestRegistryRejectsAmbiguousAliasesAndClonesRegistrations(t *testing.T) {
	script := func(id string) Script {
		return Script{ID: id, Revision: 1, Timeout: time.Second}
	}
	providers := []Provider{
		{ID: app.EmailProviderGmail, DisplayName: "Gmail", Aliases: []string{"shared"}, Probe: script("gmail-probe"), Send: script("gmail-send"), Read: script("gmail-read")},
		{ID: app.EmailProviderOutlook, DisplayName: "Outlook", Aliases: []string{"shared"}, Probe: script("outlook-probe"), Send: script("outlook-send"), Read: script("outlook-read")},
	}
	for i := range providers {
		providers[i].Discover = script(providers[i].ID + "-discover")
		providers[i].Capture = script(providers[i].ID + "-capture")
		providers[i].EnumerateThread = script(providers[i].ID + "-enumerate")
		providers[i].CollectPage = script(providers[i].ID + "-collect-page")
		providers[i].MarkRead = script(providers[i].ID + "-mark-read")
	}
	if _, err := NewRegistry(providers); err == nil {
		t.Fatal("ambiguous provider alias was accepted")
	}

	providers[1].Aliases = []string{"outlook web"}
	registry, err := NewRegistry(providers)
	if err != nil {
		t.Fatal(err)
	}
	listed := registry.List()
	listed[0].Aliases[0] = "mutated"
	again := registry.List()
	if again[0].Aliases[0] == "mutated" {
		t.Fatal("registry list exposed mutable provider state")
	}
}

func TestDefaultRegistryIsGeneratedFromTheControllerContract(t *testing.T) {
	var contract mailUserscriptProjection
	if err := decodeStrictJSONLimit(mailUserscriptContract, &contract, maxMailUserscriptContractBytes); err != nil {
		t.Fatalf("embedded mail_userscripts.json is invalid: %v", err)
	}
	entries := map[string]providerOperationContract{}
	for _, provider := range contract.Providers {
		for _, entry := range provider.Operations {
			entries[provider.Provider+":"+entry.Operation] = entry
		}
	}
	registry := DefaultRegistry()
	listed := registry.List()
	wantIDs := app.EmailProviderIDs()
	slices.Sort(wantIDs)
	if len(listed) != len(wantIDs) {
		t.Fatalf("registry lists %d providers, want %v", len(listed), wantIDs)
	}
	for index, provider := range listed {
		if provider.ID != wantIDs[index] || provider.DisplayName != app.EmailProviderDisplayName(provider.ID) {
			t.Fatalf("provider %d = %#v, want %s", index, provider, wantIDs[index])
		}
		for operation, script := range map[string]Script{"probe": provider.Probe, "send": provider.Send, "read": provider.Read, "discover": provider.Discover, "capture": provider.Capture, "enumerate_thread": provider.EnumerateThread, "mark_read": provider.MarkRead, "collect_page": provider.CollectPage, "observe": provider.Observe} {
			entry, ok := entries[provider.ID+":"+operation]
			if !ok {
				t.Fatalf("contract has no %s script for %s", operation, provider.ID)
			}
			if script.ID != entry.ScriptID || script.Revision != entry.Revision || script.Timeout != time.Duration(entry.TimeoutMS)*time.Millisecond {
				t.Fatalf("%s %s script %#v does not match contract entry %#v", provider.ID, operation, script, entry)
			}
		}
	}
	if len(entries) != 9*len(wantIDs) {
		t.Fatalf("contract lists %d scripts for %d providers", len(entries), len(wantIDs))
	}
}

// Script revisions take part in admission binding. These are the values the
// retired provider_scripts.json declared; changing one needs a paired release.
func TestOperationScriptRevisionsAreUnchanged(t *testing.T) {
	registry := DefaultRegistry()
	for provider, prefix := range map[string]string{app.EmailProviderQQMail: "qqmail", app.EmailProviderGmail: "gmail", app.EmailProviderOutlook: "outlook"} {
		registered, ok := registry.Get(provider)
		if !ok {
			t.Fatalf("%s is not registered", provider)
		}
		probeTimeout, observeID, admission := 45*time.Second, prefix+".observe", ""
		if provider == app.EmailProviderQQMail {
			probeTimeout, observeID, admission = 90*time.Second, "qq_mail.observe", SendAdmissionInPage
		}
		got := map[string]Script{"probe": registered.Probe, "discover": registered.Discover, "collect_page": registered.CollectPage, "capture": registered.Capture, "read": registered.Read, "enumerate_thread": registered.EnumerateThread, "mark_read": registered.MarkRead, "observe": registered.Observe, "send": registered.Send}
		for operation, want := range map[string]Script{
			"probe":            {ID: prefix + ".login_probe", Revision: 1, Timeout: probeTimeout},
			"discover":         {ID: prefix + ".discover", Revision: 1, Timeout: 3 * time.Minute},
			"collect_page":     {ID: prefix + ".collect_page", Revision: 1, Timeout: 30 * time.Minute},
			"capture":          {ID: prefix + ".capture", Revision: 1, Timeout: 3 * time.Minute},
			"read":             {ID: prefix + ".read", Revision: 1, Timeout: 3 * time.Minute},
			"enumerate_thread": {ID: prefix + ".enumerate_thread", Revision: 1, Timeout: 3 * time.Minute},
			"mark_read":        {ID: prefix + ".mark_read", Revision: 1, Timeout: 3 * time.Minute},
			"observe":          {ID: observeID, Revision: 1, Timeout: 2 * time.Minute},
			"send":             {ID: prefix + ".send", Revision: 2, Timeout: 3 * time.Minute},
		} {
			if got[operation] != want {
				t.Errorf("%s %s = %#v, want %#v", provider, operation, got[operation], want)
			}
		}
		if registered.SendAdmission != admission {
			t.Errorf("%s send admission = %q, want %q", provider, registered.SendAdmission, admission)
		}
	}
}

func TestRegistryFromContractRejectsIncompleteOrForeignScripts(t *testing.T) {
	provider := func(id, operation, extra string) string {
		return `{"schema_version":1,"script_revision":"r","handlers":["probe"],"providers":[{"provider":"` + id + `","login_url":"https://mail.example.com/","origins":["https://mail.example.com"],"operations":[{"operation":"` + operation + `","script_id":"x.` + operation + `","revision":1,"timeout_ms":1000` + extra + `}],"scripts":[]}]}`
	}
	for name, raw := range map[string]string{
		"missing send":      provider("gmail", "probe", ""),
		"unknown provider":  provider("yahoo", "probe", ""),
		"unknown operation": provider("gmail", "delete", ""),
		"foreign admission": provider("gmail", "probe", `,"send_admission":"in_page"`),
		"schema":            `{"schema_version":2,"providers":[]}`,
		"unknown field":     `{"schema_version":1,"providers":[],"scripts":[]}`,
		"no providers":      `{"schema_version":1,"providers":[]}`,
	} {
		if _, err := registryFromContract([]byte(raw)); err == nil {
			t.Errorf("%s contract was accepted", name)
		}
	}
}
