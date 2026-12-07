// Command surface writes the exported names of the alsoasked and alsoaskedtest
// packages as the surface file the conformance names check reads
// (conformance/tools/surface.py): types, functions, methods, struct fields,
// constants, variables and function parameters, with embedded SDK types as
// parents. Run it from the module root.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const modulePath = "github.com/AlsoAsked/also-asked-go"

// surface is the document surface.py reads.
type surface struct {
	Language string            `json:"language"`
	Entries  []entry           `json:"entries"`
	Parents  map[string]string `json:"parents"`
}

// entry is one exported name under its owner path.
type entry struct {
	Owner  []string `json:"owner"`
	Symbol string   `json:"symbol"`
	Kind   string   `json:"kind"`
}

func main() {
	out, err := extract([]string{".", "alsoaskedtest"})
	if err == nil {
		err = write(out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "surface:", err)
		os.Exit(1)
	}
}

func write(out *surface) error {
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the surface: %w", err)
	}
	if _, err := os.Stdout.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write the surface: %w", err)
	}
	return nil
}

func extract(dirs []string) (*surface, error) {
	out := &surface{Language: "go", Entries: []entry{}, Parents: map[string]string{}}
	for _, dir := range dirs {
		pkg, err := load(dir)
		if err != nil {
			return nil, err
		}
		if dir != "." {
			out.add(nil, path.Join(modulePath, dir), "package")
		}
		out.addPackage(pkg)
	}
	slices.SortFunc(out.Entries, func(a, b entry) int {
		return cmp.Or(
			cmp.Compare(strings.Join(a.Owner, "\x00"), strings.Join(b.Owner, "\x00")),
			cmp.Compare(a.Symbol, b.Symbol),
		)
	})
	return out, nil
}

// load parses a directory's non-test Go files into its exported documentation.
func load(dir string) (*doc.Package, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s: %w", name, parseErr)
		}
		files = append(files, file)
	}
	pkg, err := doc.NewFromFiles(fset, files, path.Join(modulePath, dir))
	if err != nil {
		return nil, fmt.Errorf("read the documentation of %s: %w", dir, err)
	}
	return pkg, nil
}

func (s *surface) add(owner []string, symbol, kind string) {
	s.Entries = append(s.Entries, entry{Owner: append([]string{}, owner...), Symbol: symbol, Kind: kind})
}

func (s *surface) addPackage(pkg *doc.Package) {
	qualify := func(name string) string { return pkg.Name + "." + name }
	s.addValues(pkg.Consts, qualify, "constant")
	s.addValues(pkg.Vars, qualify, "variable")
	for _, fn := range pkg.Funcs {
		s.addFunc(nil, qualify(fn.Name), "function", fn.Decl)
	}
	for _, typ := range pkg.Types {
		name := qualify(typ.Name)
		s.addType(pkg, typ, name)
		s.addValues(typ.Consts, qualify, "constant")
		s.addValues(typ.Vars, qualify, "variable")
		for _, fn := range typ.Funcs {
			s.addFunc(nil, qualify(fn.Name), "function", fn.Decl)
		}
		for _, method := range typ.Methods {
			s.addFunc([]string{name}, method.Name, "method", method.Decl)
		}
	}
}

// addValues adds exported constants and variables. An Err variable is a
// sentinel error; surface.py's vocabulary has no variable kind, so any other
// variable is reported as a constant, the same category.
func (s *surface) addValues(values []*doc.Value, qualify func(string) string, kind string) {
	for _, value := range values {
		for _, spec := range value.Decl.Specs {
			valueSpec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, ident := range valueSpec.Names {
				if !ident.IsExported() {
					continue
				}
				specKind := "constant"
				if kind == "variable" && strings.HasPrefix(ident.Name, "Err") {
					specKind = "sentinel error"
				}
				s.add(nil, qualify(ident.Name), specKind)
			}
		}
	}
}

// addType adds a type and, for a struct, its exported fields; an embedded type
// of the package is its parent.
func (s *surface) addType(pkg *doc.Package, typ *doc.Type, name string) {
	spec := typeSpec(typ)
	structType, isStruct := spec.Type.(*ast.StructType)
	if !isStruct {
		s.add(nil, name, "type")
		return
	}
	s.add(nil, name, "struct")
	for _, field := range structType.Fields.List {
		if len(field.Names) == 0 {
			if parent, ok := embeddedName(field.Type); ok && slices.ContainsFunc(pkg.Types, func(t *doc.Type) bool {
				return t.Name == parent
			}) {
				s.Parents[name] = pkg.Name + "." + parent
			}
			continue
		}
		for _, ident := range field.Names {
			if ident.IsExported() {
				s.add([]string{name}, ident.Name, "field")
			}
		}
	}
}

func typeSpec(typ *doc.Type) *ast.TypeSpec {
	for _, spec := range typ.Decl.Specs {
		if typeSpec, ok := spec.(*ast.TypeSpec); ok && typeSpec.Name.Name == typ.Name {
			return typeSpec
		}
	}
	panic("surface: go/doc returned a type without its spec: " + typ.Name)
}

func embeddedName(expr ast.Expr) (string, bool) {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	ident, ok := expr.(*ast.Ident)
	if !ok {
		return "", false
	}
	return ident.Name, true
}

// addFunc adds a function or method and its named parameters, owned by the
// function's path.
func (s *surface) addFunc(owner []string, symbol, kind string, decl *ast.FuncDecl) {
	s.add(owner, symbol, kind)
	funcPath := append(slices.Clone(owner), symbol)
	for _, field := range decl.Type.Params.List {
		for _, ident := range field.Names {
			s.add(funcPath, ident.Name, "parameter")
		}
	}
}
