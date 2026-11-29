package db_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ecommerce-be/common/db"
)

// TestIsInTransaction_BareContext documents the baseline the dispatch logic
// depends on: an ordinary context is never transactional, so DB(ctx) returns the
// root connection pool and WithTransaction may safely open a real transaction.
func TestIsInTransaction_BareContext(t *testing.T) {
	if db.IsInTransaction(context.Background()) {
		t.Fatal("a bare context must not report an ambient transaction")
	}
}

// TestNoAdHocTransactions guards against the pattern that caused the outage
// coming back: hand-rolled Begin/Commit/Rollback outside common/db.
//
// Repositories must go through db.DB(ctx) and db.WithTransaction. Calling
// .Begin() on a handle from db.DB(ctx) fails with gorm.ErrInvalidTransaction
// whenever the caller already opened a transaction — which is exactly what made
// POST /api/inventory/location return 500 for a seller's first address.
//
// (The behavioural counterpart — that WithTransaction reuses instead of nesting —
// lives in test/integration/db because it needs a live Postgres.)
func TestNoAdHocTransactions(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	var offences []string
	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// common/db is the one package allowed to manage transactions directly.
		if strings.HasPrefix(rel, filepath.Join("common", "db")) {
			return nil
		}

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return nil // let the compiler report syntax errors
		}
		if usesAdHocTransaction(file) {
			offences = append(offences, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}

	if len(offences) > 0 {
		t.Fatalf("hand-rolled transactions found (use db.DB(ctx) + db.WithTransaction):\n  %s",
			strings.Join(offences, "\n  "))
	}
}

// TestRepositoriesUseTransactionAwareDB guards the second class of the same bug:
// a repository calling db.GetDB() instead of db.DB(ctx) silently escapes the
// caller's transaction. Its writes commit immediately and can never be rolled
// back, so a multi-step operation can leave partial data behind.
func TestRepositoriesUseTransactionAwareDB(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	var offences []string
	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if !strings.Contains(rel, string(filepath.Separator)+"repository"+string(filepath.Separator)) {
			return nil
		}

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return nil
		}
		if callsGetDB(file) {
			offences = append(offences, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}

	if len(offences) > 0 {
		t.Fatalf("repositories must use db.DB(ctx), not db.GetDB():\n  %s",
			strings.Join(offences, "\n  "))
	}
}

// TestRepositoriesDoNotCaptureDBHandle guards the third class of the same bug:
// a repository struct with a `db *gorm.DB` field. The field is populated once, so
// it holds the root connection pool forever and every query escapes the caller's
// transaction. Repositories must resolve db.DB(ctx) per call instead.
func TestRepositoriesDoNotCaptureDBHandle(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	var offences []string
	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if !strings.Contains(rel, string(filepath.Separator)+"repository"+string(filepath.Separator)) {
			return nil
		}

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return nil
		}
		if hasCapturedDBField(file) {
			offences = append(offences, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}

	if len(offences) > 0 {
		t.Fatalf("repositories must not capture *gorm.DB (use db.DB(ctx) per call):\n  %s",
			strings.Join(offences, "\n  "))
	}
}

// hasCapturedDBField reports whether any struct in the file declares a field of
// type *gorm.DB. Lambda parameters in GORM preload callbacks are fine — those are
// function arguments, not struct fields — so only ast.StructType is inspected.
func hasCapturedDBField(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		st, ok := n.(*ast.StructType)
		if !ok || st.Fields == nil {
			return true
		}
		for _, field := range st.Fields.List {
			star, ok := field.Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			sel, ok := star.X.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "gorm" && sel.Sel.Name == "DB" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// usesAdHocTransaction reports whether the file calls .Begin(), .Commit() or
// .Rollback(). Comments and string literals are not ast.Selectors, so SQL text
// and documentation never produce false positives.
func usesAdHocTransaction(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "Begin", "Commit", "Rollback":
			found = true
			return false
		}
		return true
	})
	return found
}

// callsGetDB reports whether the file references db.GetDB().
func callsGetDB(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name != "GetDB" {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "db" {
			found = true
			return false
		}
		return true
	})
	return found
}
