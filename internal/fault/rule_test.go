package fault

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Enforce centralized error construction and logging. See docs/development.md.
func TestOneWayToHandleErrors(t *testing.T) {
	allowed := map[string][]string{
		"errors.New":           {"internal/wire/fault.go"},
		"connect.NewError":     {"internal/wire/fault.go"},
		"connect.NewWireError": nil,
		"http.Error":           nil,
		"http.NotFound":        nil,
		"slog.Error":           nil,
		"slog.Warn":            nil,
		"slog.Log":             {"internal/fault/fault.go"},
		"os.Exit":              {"cmd/hub/main.go", "cmd/hubd/main.go"},
		"log.Fatal":            nil,
		"log.Fatalf":           nil,
		"log.Print":            nil,
		"log.Printf":           nil,
		"log.Println":          nil,
		// Log-only causes; non-fault errors are masked as Internal at the boundary.
		"fmt.Errorf": {"internal/fault/fault.go", "internal/playlist/service.go", "internal/store/store.go"},
	}
	root := filepath.Join("..", "..")
	files := 0
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// Skip fakephone: it is a standalone test client with its own logging.
			if d.Name() == "fakephone" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files++
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				s, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := s.X.(*ast.Ident)
				if !ok {
					return true
				}
				call := pkg.Name + "." + s.Sel.Name
				where, watched := allowed[call]
				if !watched {
					return true
				}
				for _, w := range where {
					if w == filepath.ToSlash(name) {
						return true
					}
				}
				t.Errorf("%s: %s; return a fault.New or fault.Wrap instead", set.Position(s.Pos()), call)
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 20 {
		t.Errorf("only %d files were checked", files)
	}
}
