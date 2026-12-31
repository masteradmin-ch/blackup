package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The window gets the list of codes as text (tygo writes no Go maps); it must
// be the one the daemon uses.
func TestAlarmCodesForTheWindow(t *testing.T) {
	var b strings.Builder
	b.WriteString("export const AlarmCodes = {\n")
	for _, code := range slices.Sorted(maps.Keys(AlarmCodes)) {
		quoted := []string{}
		for _, a := range AlarmCodes[code] {
			quoted = append(quoted, "'"+a+"'")
		}
		b.WriteString("  '" + code + "': [" + strings.Join(quoted, ", ") + "],\n")
	}
	b.WriteString("} as const;\nexport type AlarmCode = keyof typeof AlarmCodes;")
	if alarmCodesTS != b.String() {
		t.Fatalf("alarmCodesTS must be\n%s", b.String())
	}
}

// No condition is made anywhere without a code.
func TestConditionsAreMadeWithACode(t *testing.T) {
	made := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		fields := func(l *ast.CompositeLit) {
			has := map[string]bool{}
			for _, e := range l.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok {
						has[k.Name] = true
					}
				}
			}
			if !has["Title"] {
				return
			}
			made++
			if !has["Code"] {
				t.Errorf("%s: a condition without a code", set.Position(l.Pos()))
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			l, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			switch typ := l.Type.(type) {
			case *ast.SelectorExpr:
				if typ.Sel.Name == "AlarmCondition" {
					fields(l)
				}
			case *ast.MapType: // its values may leave the type out
				if v, ok := typ.Value.(*ast.SelectorExpr); ok && v.Sel.Name == "AlarmCondition" {
					for _, e := range l.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							if v, ok := kv.Value.(*ast.CompositeLit); ok && v.Type == nil {
								fields(v)
							}
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if made < 10 {
		t.Fatalf("only %d places found", made)
	}
}
