package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/benalexb/zappaz-go"

// allow is the only list of exceptions. Each prefix is a directory that may break the rule, with the plan section that says why.
var allow = []struct {
	rule    string
	prefix  string
	section string
}{
	{"net/http client or transport literal", "internal/outbound/", "§18"},
	{"net/http client or transport literal", "cmd/zappaz/", "§25.1"},
	{"os/exec", "internal/media/", "§16.6"},
	{"go.mau.fi/whatsmeow", "internal/wa/", "§12"},
	{"go.mau.fi/whatsmeow", "internal/app/", "§12"},
	{"internal/httpapi", "internal/app/", "§4"},
}

func TestArchitecture(t *testing.T) {
	t.Parallel()
	for _, item := range allow {
		if item.rule == "" || item.prefix == "" || item.section == "" {
			t.Fatalf("allow entry missing a field: %+v", item)
		}
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			checkFile(t, root, path)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func checkFile(t *testing.T, root, path string) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(rel)
	names := importNames(file)
	for _, imp := range file.Imports {
		pathValue, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case pathValue == "os/exec":
			if !permitted(rel, "os/exec") {
				t.Errorf("%s imports os/exec; only internal/media (§16.6)", rel)
			}
		case pathValue == "go.mau.fi/whatsmeow":
			if !permitted(rel, "go.mau.fi/whatsmeow") {
				t.Errorf("%s imports go.mau.fi/whatsmeow; only internal/wa and internal/app (§12)", rel)
			}
		case pathValue == modulePath+"/internal/httpapi" || strings.HasPrefix(pathValue, modulePath+"/internal/httpapi/"):
			if !permitted(rel, "internal/httpapi") {
				t.Errorf("%s imports internal/httpapi; only internal/app (§4)", rel)
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if names[pkg.Name] != "net/http" {
			return true
		}
		if sel.Sel.Name != "Client" && sel.Sel.Name != "Transport" {
			return true
		}
		if !permitted(rel, "net/http client or transport literal") {
			t.Errorf("%s builds http.%s; only internal/outbound and cmd/zappaz (§18, §25.1)", rel, sel.Sel.Name)
		}
		return true
	})
}

func permitted(rel, rule string) bool {
	for _, item := range allow {
		if item.rule == rule && strings.HasPrefix(rel, item.prefix) {
			return true
		}
	}
	return false
}

func importNames(file *ast.File) map[string]string {
	names := map[string]string{}
	for _, imp := range file.Imports {
		pathValue, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		local := defaultImportName(pathValue)
		if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
			local = imp.Name.Name
		}
		names[local] = pathValue
	}
	return names
}

func defaultImportName(path string) string {
	base := path[strings.LastIndex(path, "/")+1:]
	if len(base) > 1 && base[0] == 'v' && digits(base[1:]) && strings.Contains(path, "/") {
		rest := path[:strings.LastIndex(path, "/")]
		return rest[strings.LastIndex(rest, "/")+1:]
	}
	return base
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
