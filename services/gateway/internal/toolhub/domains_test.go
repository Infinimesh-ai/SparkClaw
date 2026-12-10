package toolhub

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const toolhubImportPath = "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"

// TestDomainPackagesImportOnlyCore pins the seam: core imports no toolhub
// package, and a domain package imports core only, never toolhub or another
// domain. A domain may keep its own subpackages (documents/pptxvisual) and
// import those that sit below it; they obey the same rule.
func TestDomainPackagesImportOnlyCore(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "testdata" || entry.Name() == "scripts" {
			continue
		}
		domain := entry.Name()
		err := filepath.WalkDir(domain, func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "scripts" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil
			}
			pkg := filepath.ToSlash(filepath.Dir(file))
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range parsed.Imports {
				path, _ := strconv.Unquote(spec.Path.Value)
				if path != toolhubImportPath && !strings.HasPrefix(path, toolhubImportPath+"/") {
					continue
				}
				if domain != "core" && path == toolhubImportPath+"/core" {
					continue
				}
				if domain != "core" && strings.HasPrefix(path, toolhubImportPath+"/"+pkg+"/") {
					continue
				}
				t.Errorf("%s imports %s; toolhub/%s may import only toolhub/core and its own subpackages", file, path, pkg)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
