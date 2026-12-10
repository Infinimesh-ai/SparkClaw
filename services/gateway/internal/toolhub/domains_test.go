package toolhub

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const toolhubImportPath = "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"

// TestDomainPackagesImportOnlyCore pins the seam: core imports no toolhub
// package, and a domain package imports core only, never toolhub or another
// domain.
func TestDomainPackagesImportOnlyCore(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "testdata" || entry.Name() == "scripts" {
			continue
		}
		pkg := entry.Name()
		files, err := filepath.Glob(filepath.Join(pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range parsed.Imports {
				path, _ := strconv.Unquote(spec.Path.Value)
				if path != toolhubImportPath && !strings.HasPrefix(path, toolhubImportPath+"/") {
					continue
				}
				if pkg != "core" && path == toolhubImportPath+"/core" {
					continue
				}
				t.Errorf("%s imports %s; toolhub/%s may import only toolhub/core", file, path, pkg)
			}
		}
	}
}
