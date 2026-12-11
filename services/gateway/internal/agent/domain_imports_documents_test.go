package agent

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The documents domain joins the core through workflowprofile and the
// core's extension points. Only the composition files (domains*.go) may
// import it; any other top-level non-test file that does has put document
// knowledge back into the core.
func TestOnlyCompositionFilesImportDocumentsDomain(t *testing.T) {
	const documents = "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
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
			if path == documents && !strings.HasPrefix(name, "domains") {
				t.Errorf("%s imports %s; only the composition files domains*.go may import a domain package", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no agent source files were checked")
	}
}
