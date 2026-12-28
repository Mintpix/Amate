package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// TestEnglishCatalogCoversAllTranslatedLiterals keeps the Chinese
// catalog in sync with every UI string passed through T or Tf. Missing
// entries would otherwise silently fall back to English in Chinese mode.
func TestEnglishCatalogCoversAllTranslatedLiterals(t *testing.T) {
	keys := collectTranslatedLiterals(t)
	if len(keys) == 0 {
		t.Fatal("no translated literals found")
	}
	var missing []string
	for key := range keys {
		if strings.IndexFunc(key, unicode.IsLetter) < 0 || strings.HasPrefix(key, "/") {
			continue
		}
		if _, ok := zhCN[key]; !ok {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("missing zh-CN translations (%d):\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

func TestChineseCatalogHasNoEmptyValues(t *testing.T) {
	for key, value := range zhCN {
		if strings.TrimSpace(value) == "" {
			t.Errorf("empty zh-CN translation for %q", key)
		}
	}
}

func collectTranslatedLiterals(t *testing.T) map[string]struct{} {
	t.Helper()
	keys := map[string]struct{}{}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(".", name)
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			for _, expr := range callTranslateKeys(callNode(n)) {
				if value, ok := literalString(expr); ok {
					keys[value] = struct{}{}
				}
			}
			return true
		})
	}
	return keys
}

func literalString(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

func callNode(n ast.Node) *ast.CallExpr {
	call, _ := n.(*ast.CallExpr)
	return call
}

func callTranslateKeys(call *ast.CallExpr) []ast.Expr {
	if call == nil {
		return nil
	}
	ident, ok := call.Fun.(*ast.Ident)
	if !ok {
		return nil
	}
	if ident.Name == "T" || ident.Name == "Tf" {
		return call.Args[:min(1, len(call.Args))]
	}
	idx, ok := translatedHelperArgs[ident.Name]
	if !ok {
		return nil
	}
	var out []ast.Expr
	for _, i := range idx {
		if i < len(call.Args) {
			out = append(out, call.Args[i])
		}
	}
	return out
}

var translatedHelperArgs = map[string][]int{
	"ghostButton":           {0},
	"primaryButton":         {0},
	"ghostPillButton":       {0},
	"ghostPillButtonNamed":  {0, 1},
	"ghostIconButton":       {1},
	"ghostIconButtonNarrow": {1},
	"iconButton":            {1},
	"narrowBarButton":       {1},
	"fieldLabel":            {0},
	"directoryField":        {0, 1, 2, 3},
	"workspaceParentField":  {0, 2, 3},
	"dialogHeader":          {0, 1},
	"gitSection":            {0},
	"modeSegment":           {0},
}
