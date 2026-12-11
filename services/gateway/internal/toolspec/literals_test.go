package toolspec

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Production code outside toolhub and toolspec names a built-in tool through
// a toolspec constant, never a string literal. app is exempt: it is the pure
// types leaf, and its literals that equal a tool name are typed IDs of other
// namespaces (capability, workflow, outcome adapter) that toolspec binds a
// tool to. store's operation IDs are a separate namespace as well.
func TestNoToolNameLiteralsOutsideTheRegistry(t *testing.T) {
	names := builtInToolNames(t)
	exempt := []string{"toolhub", "toolspec", "app", "testdata"}
	exemptFiles := map[string]bool{filepath.Join("store", "operation.go"): true}
	fset := token.NewFileSet()
	for _, root := range []string{"..", filepath.Join("..", "..", "cmd")} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel("..", path)
			if entry.IsDir() {
				for _, dir := range exempt {
					if entry.Name() == dir || rel == dir {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || exemptFiles[rel] {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(literal.Value)
				if err == nil && names[value] {
					t.Errorf("%s: tool name literal %q; use the toolspec constant", fset.Position(literal.Pos()), value)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// builtInToolNames are the values of the exported string constants of
// names.go.
func builtInToolNames(t *testing.T) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "names.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			for _, value := range spec.(*ast.ValueSpec).Values {
				if literal, ok := value.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					unquoted, _ := strconv.Unquote(literal.Value)
					names[unquoted] = true
				}
			}
		}
	}
	if len(names) < 50 {
		t.Fatalf("found only %d tool names in names.go", len(names))
	}
	return names
}
