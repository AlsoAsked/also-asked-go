package alsoasked_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestExportedNamesHaveDocComments fails for any exported identifier, and any
// exported field of an exported type, without a doc comment, in every non-test
// file of the shipped packages, generated files included (plan section 3:
// struct fields have no linter, and revive skips generated files).
func TestExportedNamesHaveDocComments(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{".", "alsoaskedtest"} {
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			for _, missing := range undocumented(file) {
				t.Errorf("%s: %s has no doc comment", name, missing)
			}
		}
	}
}

func undocumented(file *ast.File) []string {
	var missing []string
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Name.IsExported() && decl.Doc == nil && exportedReceiver(decl) {
				missing = append(missing, decl.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				missing = append(missing, undocumentedSpec(spec, decl.Doc != nil && len(decl.Specs) == 1)...)
			}
		}
	}
	return missing
}

func undocumentedSpec(spec ast.Spec, declDoc bool) []string {
	var missing []string
	switch spec := spec.(type) {
	case *ast.TypeSpec:
		if !spec.Name.IsExported() {
			return nil
		}
		if spec.Doc == nil && !declDoc {
			missing = append(missing, spec.Name.Name)
		}
		if structType, ok := spec.Type.(*ast.StructType); ok {
			missing = append(missing, undocumentedFields(spec.Name.Name, structType)...)
		}
	case *ast.ValueSpec:
		for _, ident := range spec.Names {
			if ident.IsExported() && spec.Doc == nil && spec.Comment == nil && !declDoc {
				missing = append(missing, ident.Name)
			}
		}
	}
	return missing
}

// undocumentedFields returns the exported fields of a struct type without a doc
// or line comment.
func undocumentedFields(typeName string, structType *ast.StructType) []string {
	var missing []string
	for _, field := range structType.Fields.List {
		if field.Doc == nil && field.Comment == nil && fieldExported(field) {
			missing = append(missing, typeName+"."+fieldName(field))
		}
	}
	return missing
}

func exportedReceiver(decl *ast.FuncDecl) bool {
	if decl.Recv == nil {
		return true
	}
	expr := decl.Recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	ident, ok := expr.(*ast.Ident)
	return ok && ident.IsExported()
}

func fieldExported(field *ast.Field) bool {
	name := fieldName(field)
	return name != "" && ast.IsExported(name)
}

func fieldName(field *ast.Field) string {
	if len(field.Names) > 0 {
		return field.Names[0].Name
	}
	expr := field.Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}
