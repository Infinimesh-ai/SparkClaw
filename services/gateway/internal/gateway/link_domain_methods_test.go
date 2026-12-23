package gateway

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"testing"
)

// domainMethodsPath lists every method of every business domain this host
// registers. Another host that routes domain.call by method (the JingSi Link
// Router) compares its own table with it, so a method added here cannot reach
// a device unnoticed.
const domainMethodsPath = "../../../link/contract/testdata/domain-methods.json"

type domainMethodEntry struct {
	Method   string   `json:"method"`
	Mutation bool     `json:"mutation,omitempty"`
	Classes  []string `json:"classes,omitempty"`
}

func registeredDomainMethods() map[string][]domainMethodEntry {
	linkDomainsMu.RLock()
	defer linkDomainsMu.RUnlock()
	out := map[string][]domainMethodEntry{}
	for domain, methods := range linkDomains {
		for name, m := range methods {
			out[domain] = append(out[domain], domainMethodEntry{Method: name, Mutation: m.Mutation, Classes: m.Classes})
		}
		sort.Slice(out[domain], func(i, j int) bool { return out[domain][i].Method < out[domain][j].Method })
	}
	return out
}

// TestDomainMethodList keeps the list equal to the registry. Run with
// UPDATE_DOMAIN_METHODS=1 after adding or removing a method.
func TestDomainMethodList(t *testing.T) {
	want, err := json.MarshalIndent(map[string]any{"domains": registeredDomainMethods()}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE_DOMAIN_METHODS") == "1" {
		if err := os.WriteFile(domainMethodsPath, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(domainMethodsPath)
	if err != nil {
		t.Fatalf("read the method list: %v (run with UPDATE_DOMAIN_METHODS=1)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("the registered domain methods differ from domain-methods.json; run with UPDATE_DOMAIN_METHODS=1 and update the hosts that route by method")
	}
}
