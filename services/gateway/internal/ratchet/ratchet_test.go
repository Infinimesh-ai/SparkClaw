package ratchet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The ratchets of the refactoring follow-up plan, section 5.3. Each number
// is recorded in testdata/ratchets.json and may only go down:
//
//   - G1 lines.*: non-test Go lines of the agent and toolhub trees, their
//     top levels and every subpackage.
//   - G2 workflowprofile.single_domain_symbols: symbols of the shared
//     workflowprofile layer that exactly one agent domain references.
//   - G3 core.workflowprofile_aliases: package-level declarations at the top
//     level of agent whose value is a workflowprofile symbol
//     (var x = workflowprofile.X, type T = workflowprofile.T).
//   - G4 interface.largest_methods: methods of the widest interface in the
//     agent and toolhub trees; interface.over_8_methods: interfaces wider
//     than rule M5 allows; files.over_1000_lines: non-test Go files of
//     the gateway over 1000 lines.
//   - G5 domain_named_files.*: files at the top level of agent and toolhub
//     named after a domain (composition files domains*.go excepted).
//   - G6 shared_layer.domain_imports: imports of a domain package by
//     agent/workflowprofile or toolhub/core.
//
// A number that rises fails the test: raising it needs the owner's approval
// and a line in the commit message. A number that falls fails it too, so the
// commit that earns it records it:
//
//	SPARKCLAW_UPDATE_RATCHETS=1 go test ./internal/ratchet
//
// lowers the recorded numbers that fell and never raises one.
const ratchetsPath = "testdata/ratchets.json"

const modulePrefix = "github.com/Chiiz0/SparkClaw/services/gateway/internal/"

// domainWords name the domains whose code must not sit at the top level of
// agent or toolhub (G5).
var domainWords = map[string]bool{
	"browser": true, "document": true, "documents": true, "docx": true, "xlsx": true,
	"pptx": true, "pdf": true, "medicine": true, "mcd": true, "weather": true,
	"goal": true, "goals": true, "mail": true, "email": true, "schedule": true,
	"reminder": true, "reminders": true,
}

// sharedPackages are the subpackages of agent and toolhub that are not a
// domain.
var sharedPackages = map[string]bool{"agent/workflowprofile": true, "toolhub/core": true}

type measurement struct {
	values  map[string]int
	details map[string][]string
}

func TestArchitectureRatchets(t *testing.T) {
	m, err := measure("..", filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	recorded := map[string]int{}
	raw, err := os.ReadFile(ratchetsPath)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &recorded); err != nil {
			t.Fatalf("parse %s: %v", ratchetsPath, err)
		}
	case os.IsNotExist(err) && os.Getenv("SPARKCLAW_UPDATE_RATCHETS") == "1":
		writeRatchets(t, m.values)
		return
	default:
		t.Fatalf("read %s: %v", ratchetsPath, err)
	}
	update := os.Getenv("SPARKCLAW_UPDATE_RATCHETS") == "1"
	lowered := map[string]int{}
	for key, value := range recorded {
		lowered[key] = value
	}
	keys := unionKeys(recorded, m.values)
	for _, key := range keys {
		got, want := m.values[key], recorded[key]
		switch {
		case got > want:
			t.Errorf("ratchet %s rose from %d to %d. Raising a ratchet needs the owner's approval and a line in the commit message; edit %s by hand.%s",
				key, want, got, ratchetsPath, detailText(m.details[key]))
		case got < want && update:
			lowered[key] = got
		case got < want:
			t.Errorf("ratchet %s fell from %d to %d: record it with SPARKCLAW_UPDATE_RATCHETS=1 go test ./internal/ratchet", key, want, got)
		}
		if got == 0 && want == 0 {
			delete(lowered, key)
		}
	}
	if update && !t.Failed() {
		writeRatchets(t, lowered)
	}
	if testing.Verbose() {
		for _, key := range keys {
			t.Logf("%s = %d (recorded %d)%s", key, m.values[key], recorded[key], detailText(m.details[key]))
		}
	}
}

func writeRatchets(t *testing.T, values map[string]int) {
	t.Helper()
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(values); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ratchetsPath, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func unionKeys(a, b map[string]int) []string {
	set := map[string]bool{}
	for key := range a {
		set[key] = true
	}
	for key := range b {
		set[key] = true
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func detailText(details []string) string {
	if len(details) == 0 {
		return ""
	}
	return "\n\t" + strings.Join(details, "\n\t")
}

// measure computes every ratchet over internalDir (the gateway's internal
// directory) and gatewayDir (the gateway module root).
func measure(internalDir, gatewayDir string) (measurement, error) {
	m := measurement{values: map[string]int{}, details: map[string][]string{}}
	files := map[string][]string{} // package dir relative to internalDir -> non-test files
	for _, tree := range []string{"agent", "toolhub"} {
		err := filepath.WalkDir(filepath.Join(internalDir, tree), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if name := entry.Name(); name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !isSourceFile(entry.Name()) {
				return nil
			}
			rel, err := filepath.Rel(internalDir, filepath.Dir(path))
			if err != nil {
				return err
			}
			files[filepath.ToSlash(rel)] = append(files[filepath.ToSlash(rel)], path)
			return nil
		})
		if err != nil {
			return m, err
		}
	}
	if err := measureLines(m, files); err != nil {
		return m, err
	}
	parsed, err := parseFiles(files)
	if err != nil {
		return m, err
	}
	measureWorkflowprofileUse(m, parsed)
	measureCoreAliases(m, parsed)
	if err := measureInterfaces(m, parsed, internalDir); err != nil {
		return m, err
	}
	if err := measureLongFiles(m, gatewayDir); err != nil {
		return m, err
	}
	measureDomainNamedFiles(m, files)
	measureSharedLayerImports(m, parsed)
	return m, nil
}

func isSourceFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}

func countLines(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return bytes.Count(raw, []byte("\n")), nil
}

// G1.
func measureLines(m measurement, files map[string][]string) error {
	for dir, paths := range files {
		total := 0
		for _, path := range paths {
			n, err := countLines(path)
			if err != nil {
				return err
			}
			total += n
		}
		tree, _, _ := strings.Cut(dir, "/")
		m.values["lines."+tree] += total
		if dir == tree {
			m.values["lines."+tree+"/."] = total
		} else {
			m.values["lines."+dir] = total
		}
	}
	return nil
}

type parsedFile struct {
	dir  string // package dir relative to internal, e.g. agent/browser
	path string
	file *ast.File
}

func parseFiles(files map[string][]string) ([]parsedFile, error) {
	fset := token.NewFileSet()
	out := []parsedFile{}
	for dir, paths := range files {
		for _, path := range paths {
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			out = append(out, parsedFile{dir: dir, path: path, file: file})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, nil
}

// importName returns the name a file uses for an imported package path, or
// "" when the file does not import it.
func importName(file *ast.File, importPath string) string {
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if path != importPath {
			continue
		}
		if spec.Name != nil {
			return spec.Name.Name
		}
		return importPath[strings.LastIndex(importPath, "/")+1:]
	}
	return ""
}

// agentDomain returns the domain of an agent package dir, "core" for the top
// level and "" for workflowprofile and directories outside agent.
func agentDomain(dir string) string {
	switch {
	case dir == "agent":
		return "core"
	case sharedPackages[dir] || !strings.HasPrefix(dir, "agent/"):
		return ""
	default:
		domain, _, _ := strings.Cut(strings.TrimPrefix(dir, "agent/"), "/")
		return domain
	}
}

// G2: a workflowprofile symbol that exactly one domain references is that
// domain's code in the shared layer, unless it is a contract the core calls.
func measureWorkflowprofileUse(m measurement, files []parsedFile) {
	users := map[string]map[string]bool{}
	for _, f := range files {
		user := agentDomain(f.dir)
		if user == "" {
			continue
		}
		name := importName(f.file, modulePrefix+"agent/workflowprofile")
		if name == "" {
			continue
		}
		ast.Inspect(f.file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if ident, ok := selector.X.(*ast.Ident); ok && ident.Name == name {
				if users[selector.Sel.Name] == nil {
					users[selector.Sel.Name] = map[string]bool{}
				}
				users[selector.Sel.Name][user] = true
			}
			return true
		})
	}
	single := []string{}
	for symbol, set := range users {
		domains := []string{}
		for user := range set {
			if user != "core" {
				domains = append(domains, user)
			}
		}
		if len(domains) == 1 {
			entry := domains[0] + ": " + symbol
			if set["core"] {
				entry += " (also core)"
			}
			single = append(single, entry)
		}
	}
	sort.Strings(single)
	m.values["workflowprofile.single_domain_symbols"] = len(single)
	m.details["workflowprofile.single_domain_symbols"] = single
}

func isWorkflowprofileRef(expr ast.Expr, name string) bool {
	switch typed := expr.(type) {
	case *ast.SelectorExpr:
		ident, ok := typed.X.(*ast.Ident)
		return ok && ident.Name == name
	case *ast.IndexExpr:
		return isWorkflowprofileRef(typed.X, name)
	case *ast.IndexListExpr:
		return isWorkflowprofileRef(typed.X, name)
	}
	return false
}

// G3: a core alias of a workflowprofile symbol means the code moved and its
// callers kept the old name.
func measureCoreAliases(m measurement, files []parsedFile) {
	aliases := []string{}
	for _, f := range files {
		if f.dir != "agent" {
			continue
		}
		name := importName(f.file, modulePrefix+"agent/workflowprofile")
		if name == "" {
			continue
		}
		for _, decl := range f.file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				switch typed := spec.(type) {
				case *ast.ValueSpec:
					for index, value := range typed.Values {
						if index < len(typed.Names) && typed.Names[index].Name != "_" && isWorkflowprofileRef(value, name) {
							aliases = append(aliases, filepath.Base(f.path)+": "+typed.Names[index].Name)
						}
					}
				case *ast.TypeSpec:
					if typed.Assign.IsValid() && isWorkflowprofileRef(typed.Type, name) {
						aliases = append(aliases, filepath.Base(f.path)+": type "+typed.Name.Name)
					}
				}
			}
		}
	}
	sort.Strings(aliases)
	m.values["core.workflowprofile_aliases"] = len(aliases)
	m.details["core.workflowprofile_aliases"] = aliases
}

type interfaceDecl struct {
	dir   string
	file  *ast.File
	iface *ast.InterfaceType
}

// G4: the widest interface, and how many are wider than the 8 methods rule
// M5 allows without a written reason. An embedded interface of the agent or
// toolhub trees counts with its methods; one declared elsewhere (a store
// contract, io.Closer) is that package's contract and counts as none, so a
// repository that only aggregates store contracts is not a wide interface.
func measureInterfaces(m measurement, files []parsedFile, internalDir string) error {
	decls := map[string]interfaceDecl{} // dir|Name
	loaded := map[string]bool{}
	collect := func(f parsedFile) {
		for _, decl := range f.file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				typeSpec, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if iface, ok := typeSpec.Type.(*ast.InterfaceType); ok {
					decls[f.dir+"|"+typeSpec.Name.Name] = interfaceDecl{dir: f.dir, file: f.file, iface: iface}
				}
			}
		}
	}
	for _, f := range files {
		loaded[f.dir] = true
		collect(f)
	}
	load := func(dir string) error {
		if loaded[dir] {
			return nil
		}
		loaded[dir] = true
		entries, err := os.ReadDir(filepath.Join(internalDir, dir))
		if err != nil {
			return nil
		}
		fset := token.NewFileSet()
		for _, entry := range entries {
			if entry.IsDir() || !isSourceFile(entry.Name()) {
				continue
			}
			path := filepath.Join(internalDir, dir, entry.Name())
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			collect(parsedFile{dir: dir, path: path, file: file})
		}
		return nil
	}
	var count func(decl interfaceDecl, depth int) (int, error)
	count = func(decl interfaceDecl, depth int) (int, error) {
		if depth > 8 {
			return 0, nil
		}
		total := 0
		for _, field := range decl.iface.Methods.List {
			if _, ok := field.Type.(*ast.FuncType); ok {
				total += len(field.Names)
				continue
			}
			var key string
			switch embedded := field.Type.(type) {
			case *ast.Ident:
				key = decl.dir + "|" + embedded.Name
			case *ast.SelectorExpr:
				pkg, ok := embedded.X.(*ast.Ident)
				if !ok {
					continue
				}
				for _, spec := range decl.file.Imports {
					path, _ := strconv.Unquote(spec.Path.Value)
					local := path[strings.LastIndex(path, "/")+1:]
					if spec.Name != nil {
						local = spec.Name.Name
					}
					if local != pkg.Name {
						continue
					}
					dir := strings.TrimPrefix(path, modulePrefix)
					if dir != path && (strings.HasPrefix(dir, "agent") || strings.HasPrefix(dir, "toolhub")) {
						if err := load(dir); err != nil {
							return 0, err
						}
						key = dir + "|" + embedded.Sel.Name
					}
				}
			default:
				continue // type-set terms of a constraint
			}
			if key == "" {
				continue
			}
			if inner, ok := decls[key]; ok {
				n, err := count(inner, depth+1)
				if err != nil {
					return 0, err
				}
				total += n
			}
		}
		return total, nil
	}
	keys := make([]string, 0, len(decls))
	for key, decl := range decls {
		if strings.HasPrefix(decl.dir, "agent") || strings.HasPrefix(decl.dir, "toolhub") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	largest, largestName := 0, ""
	sizes := []string{}
	for _, key := range keys {
		n, err := count(decls[key], 0)
		if err != nil {
			return err
		}
		if n > largest {
			largest, largestName = n, key
		}
		if n > 8 {
			sizes = append(sizes, fmt.Sprintf("%s: %d", strings.Replace(key, "|", ".", 1), n))
		}
	}
	m.values["interface.largest_methods"] = largest
	m.values["interface.over_8_methods"] = len(sizes)
	m.details["interface.over_8_methods"] = sizes
	m.details["interface.largest_methods"] = append([]string{"largest: " + strings.Replace(largestName, "|", ".", 1)}, sizes...)
	return nil
}

func measureLongFiles(m measurement, gatewayDir string) error {
	long := []string{}
	err := filepath.WalkDir(gatewayDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); name == "testdata" || name == "node_modules" || (strings.HasPrefix(name, ".") && path != gatewayDir) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSourceFile(entry.Name()) {
			return nil
		}
		n, err := countLines(path)
		if err != nil {
			return err
		}
		if n > 1000 {
			rel, _ := filepath.Rel(gatewayDir, path)
			long = append(long, fmt.Sprintf("%s: %d", filepath.ToSlash(rel), n))
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(long)
	m.values["files.over_1000_lines"] = len(long)
	m.details["files.over_1000_lines"] = long
	return nil
}

// G5.
func measureDomainNamedFiles(m measurement, files map[string][]string) {
	for _, tree := range []string{"agent", "toolhub"} {
		named := []string{}
		for _, path := range files[tree] {
			base := strings.TrimSuffix(filepath.Base(path), ".go")
			if strings.HasPrefix(base, "domains") {
				continue // composition files
			}
			for _, word := range strings.Split(base, "_") {
				if domainWords[word] {
					named = append(named, filepath.Base(path))
					break
				}
			}
		}
		sort.Strings(named)
		key := "domain_named_files." + tree
		m.values[key] = len(named)
		m.details[key] = named
	}
}

// G6.
func measureSharedLayerImports(m measurement, files []parsedFile) {
	edges := []string{}
	for _, f := range files {
		if !sharedPackages[f.dir] {
			continue
		}
		for _, spec := range f.file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			rel := strings.TrimPrefix(path, modulePrefix)
			if rel == path {
				continue
			}
			tree, rest, ok := strings.Cut(rel, "/")
			if !ok || (tree != "agent" && tree != "toolhub") {
				continue
			}
			pkg, _, _ := strings.Cut(rest, "/")
			if sharedPackages[tree+"/"+pkg] {
				continue
			}
			edges = append(edges, f.dir+"/"+filepath.Base(f.path)+" -> "+rel)
		}
	}
	sort.Strings(edges)
	m.values["shared_layer.domain_imports"] = len(edges)
	m.details["shared_layer.domain_imports"] = edges
}
