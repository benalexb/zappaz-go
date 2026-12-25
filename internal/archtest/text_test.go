package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/testutil/capture"
)

// portugueseAllowed may hold Portuguese text, with the reason.
var portugueseAllowed = map[string]string{
	"internal/wa/normalize/":     "stored message placeholders, which issue #32 converts",
	"internal/testutil/capture/": "the word list this test uses",
}

// codeArg is the position of the apperr.Code in the functions that write an error.
var codeArg = map[string]int{"New": 1, "ackErr": 0, "writeMsg": 2}

var errorCode = regexp.MustCompile(`^[A-Z]+(_[A-Z]+)*$`)

// API, realtime and webhook text is in English, and the web UI translates errors by their code.
func TestServerTextIsEnglish(t *testing.T) {
	t.Parallel()
	seen := 0
	walkSource(t, func(rel string, file *ast.File, fset *token.FileSet) {
		for prefix := range portugueseAllowed {
			if strings.HasPrefix(rel, prefix) {
				return
			}
		}
		for _, lit := range stringLiterals(t, file) {
			seen++
			if got := capture.Portuguese([]byte(lit.text)); got != "" {
				t.Errorf("%s:%d has Portuguese text: %s", rel, fset.Position(lit.pos).Line, got)
			}
		}
	})
	if seen < 1000 {
		t.Fatalf("read %d string literals; the walk is broken", seen)
	}
}

// The web catalogs are compared with the constants in apperr.go, so a code written anywhere else would have no translation.
func TestErrorCodesAreDeclared(t *testing.T) {
	t.Parallel()
	calls := 0
	walkSource(t, func(rel string, file *ast.File, fset *token.FileSet) {
		names := importNames(file)
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				at, ok := codeArg[calleeName(node, names)]
				if !ok || len(node.Args) <= at {
					return true
				}
				calls++
				if _, literal := node.Args[at].(*ast.BasicLit); literal {
					t.Errorf("%s:%d writes an error code as text; declare it in internal/apperr", rel, fset.Position(node.Pos()).Line)
				}
			case *ast.KeyValueExpr:
				// {Code: "X"} and {"code": "X"}. Issue codes are lower case.
				key := ""
				switch k := node.Key.(type) {
				case *ast.Ident:
					key = k.Name
				case *ast.BasicLit:
					key, _ = strconv.Unquote(k.Value)
				}
				lit, literal := node.Value.(*ast.BasicLit)
				if !literal || !strings.EqualFold(key, "code") {
					return true
				}
				if value, err := strconv.Unquote(lit.Value); err == nil && errorCode.MatchString(value) {
					t.Errorf("%s:%d writes the error code %s as text; declare it in internal/apperr", rel, fset.Position(node.Pos()).Line, value)
				}
			}
			return true
		})
	})
	if calls < 100 {
		t.Fatalf("found %d error calls; the walk is broken", calls)
	}
}

// calleeName is the function name when the call is apperr.New or one of this repository's own error writers.
func calleeName(call *ast.CallExpr, names map[string]string) string {
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		if pkg, ok := fun.X.(*ast.Ident); ok && names[pkg.Name] == modulePath+"/internal/apperr" {
			return fun.Sel.Name
		}
	case *ast.Ident:
		if fun.Name != "New" {
			return fun.Name
		}
	}
	return ""
}

type stringLiteral struct {
	pos  token.Pos
	text string
}

func stringLiterals(t *testing.T, file *ast.File) []stringLiteral {
	t.Helper()
	var out []stringLiteral
	ast.Inspect(file, func(n ast.Node) bool {
		if _, ok := n.(*ast.ImportSpec); ok {
			return false
		}
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, stringLiteral{lit.Pos(), text})
		return true
	})
	return out
}

// walkSource parses every Go file that ends up in the binary.
func walkSource(t *testing.T, visit func(rel string, file *ast.File, fset *token.FileSet)) {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(here)))
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			visit(filepath.ToSlash(rel), file, fset)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
