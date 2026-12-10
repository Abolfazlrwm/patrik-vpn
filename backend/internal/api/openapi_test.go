package api

import (
	"bufio"
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var (
	specPath   = regexp.MustCompile(`^  (/\S*):$`)
	specMethod = regexp.MustCompile(`^    (get|put|post|patch|delete):$`)
	routeLit   = regexp.MustCompile(`^(GET|PUT|POST|PATCH|DELETE) (/\S*)$`)
)

// documentedRoutes lists "METHOD /path" for every operation in openapi.yaml.
func documentedRoutes(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	inPaths := false
	current := ""
	sc := bufio.NewScanner(bytes.NewReader(OpenAPISpec()))
	for sc.Scan() {
		line := sc.Text()
		if line == "paths:" {
			inPaths = true
			continue
		}
		if inPaths && line != "" && !strings.HasPrefix(line, " ") {
			break // next top-level key
		}
		if !inPaths {
			continue
		}
		if m := specPath.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if m := specMethod.FindStringSubmatch(line); m != nil && current != "" {
			out[strings.ToUpper(m[1])+" "+current] = true
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// registeredRoutes finds every mux.Handle/HandleFunc("METHOD /path", ...) call
// in the backend's internal packages by parsing the Go sources.
func registeredRoutes(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil || !routeLit.MatchString(pattern) {
				return true
			}
			out[pattern] = fset.Position(lit.Pos()).String()
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenAPICoversEveryRoute(t *testing.T) {
	documented := documentedRoutes(t)
	registered := registeredRoutes(t)
	if len(registered) < 80 {
		t.Fatalf("route discovery found only %d routes; the scanner is probably broken", len(registered))
	}
	var missing, stale []string
	for route, where := range registered {
		if !documented[route] {
			missing = append(missing, route+" ("+where+")")
		}
	}
	for route := range documented {
		if _, ok := registered[route]; !ok {
			stale = append(stale, route)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("routes missing from openapi.yaml:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("openapi.yaml documents routes that are not registered:\n  %s", strings.Join(stale, "\n  "))
	}
}

func TestOpenAPIReferencesResolve(t *testing.T) {
	spec := string(OpenAPISpec())
	refs := regexp.MustCompile(`\$ref: "?#/components/(schemas|responses)/(\w+)"?`).FindAllStringSubmatch(spec, -1)
	if len(refs) == 0 {
		t.Fatal("no $ref found")
	}
	for _, r := range refs {
		// Component definitions are emitted as "    Name:" under their section.
		if !strings.Contains(spec, "\n    "+r[2]+":\n") {
			t.Errorf("unresolved reference #/components/%s/%s", r[1], r[2])
		}
	}
}
