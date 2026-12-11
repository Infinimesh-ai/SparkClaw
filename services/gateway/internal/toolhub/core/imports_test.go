package core

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// core imports only shared infrastructure, never a domain package: domain
// specific host methods live in the domain's own Host interface.
func TestCoreImportsNoDomainPackage(t *testing.T) {
	allowed := map[string]bool{
		"app": true, "artifact": true, "config": true, "modelcapacity": true,
		"modelrouter": true, "store": true, "toolspec": true,
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			const prefix = "/services/gateway/internal/"
			index := strings.Index(path, prefix)
			if index < 0 {
				continue
			}
			if pkg := path[index+len(prefix):]; !allowed[pkg] {
				t.Errorf("%s imports %s", name, pkg)
			}
		}
	}
}
