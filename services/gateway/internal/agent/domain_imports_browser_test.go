package agent

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The browser, weather, goals, McDonald's and medicine domains join the core
// through workflowprofile and the core's extension points. Only the
// composition files (domains*.go) may import them; any other top-level
// non-test file that does has put domain knowledge back into the core.
func TestOnlyCompositionFilesImportBrowserAndOtherDomains(t *testing.T) {
	const module = "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/"
	domains := map[string]bool{
		module + "browser": true, module + "weather": true, module + "goals": true,
		module + "mcd": true, module + "medicine": true,
	}
	// pending lists files still waiting to move into their domain, with
	// the domain packages they may import until then. Remove an entry once
	// its file has moved.
	pending := map[string]map[string]bool{
		// The browser login handoff resume orchestration still drives the
		// Runtime's run lifecycle directly.
		"browser_login_block.go": {module + "browser": true},
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		checked++
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: import %s: %v", name, spec.Path.Value, err)
			}
			if domains[path] && !strings.HasPrefix(name, "domains") && !pending[name][path] {
				t.Errorf("%s imports %s; only the composition files domains*.go may import a domain package", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no agent source files were checked")
	}
}
