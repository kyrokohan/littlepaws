package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kyrokohan/littlepaws/internal/config"
)

// seesText are the packages that can see text or keys: what the terminal shows or what is typed.
// docs/DESIGN.md promises they cannot write it anywhere, so they import neither os nor log. Add a
// package here when it lands.
var seesText = []string{"screen", "overlay", "input"}

// imports lists each non-test Go file of the module with the paths it imports.
func imports(t *testing.T) map[string][]string {
	t.Helper()
	all := map[string][]string{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			all[path] = append(all[path], p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// littlepaws has no network code, as docs/DESIGN.md says: none of its own, and package net,
// which holds every socket, is not even linked in. Dependencies may parse URLs (net/url).
// NOTICES carries the licence of every module the program is built from, and every release
// archive ships it. A module the build gains must be named there, with its licence.
func TestNoticesNameEveryModule(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("the test was built with no record of its modules")
	}
	notices, err := os.ReadFile("NOTICES")
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Split(string(notices), "\n")
	var built []string
	for _, dep := range info.Deps {
		built = append(built, dep.Path)
		if !slices.Contains(names, dep.Path) {
			t.Errorf("NOTICES does not name %s, which littlepaws is built from: add it, with its licence", dep.Path)
		}
	}
	if !slices.Contains(built, "charm.land/cvt") {
		t.Errorf("wanted charm.land/cvt among the modules the test was built from, got %v", built)
	}
}

func TestNothingImportsNet(t *testing.T) {
	for file, paths := range imports(t) {
		for _, p := range paths {
			if p == "net" || strings.HasPrefix(p, "net/") {
				t.Errorf("%s imports %s", file, p)
			}
		}
	}
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	if slices.Contains(strings.Fields(string(out)), "net") {
		t.Error("package net is linked in")
	}
}

func TestWhatSeesTextCannotWriteIt(t *testing.T) {
	all := imports(t)
	for _, pkg := range seesText {
		dir := filepath.Join("internal", pkg)
		found := false
		for file, paths := range all {
			if filepath.Dir(file) != dir {
				continue
			}
			found = true
			for _, p := range paths {
				if p == "os" || p == "log" || strings.HasPrefix(p, "log/") {
					t.Errorf("%s imports %s", file, p)
				}
			}
		}
		if !found {
			t.Errorf("%s: no Go files found", dir)
		}
	}
}

// Only the overlay turns what the screen shows into bytes to write, to put back what a pet
// covers, as docs/DESIGN.md says.
func TestOnlyTheOverlayPutsBack(t *testing.T) {
	for file := range imports(t) {
		if dir := filepath.Dir(file); dir == filepath.Join("internal", "overlay") || dir == filepath.Join("internal", "screen") {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "AppendRestore") {
			t.Errorf("%s names AppendRestore", file)
		}
	}
}

// Pet code learns which cells are blank, text or unsure and never the text, as docs/DESIGN.md
// says: neither the pets nor their skins import the shadow or the overlay, and none of their
// types can hold text.
func TestPetsSeeNoText(t *testing.T) {
	all := imports(t)
	for _, pkg := range []string{"pet", "skin"} {
		petSeesNoText(t, all, filepath.Join("internal", pkg))
	}
}

// petSeesNoText checks the pet rules for the package in dir.
func petSeesNoText(t *testing.T, all map[string][]string, dir string) {
	t.Helper()
	found := false
	for file, paths := range all {
		if filepath.Dir(file) != dir {
			continue
		}
		found = true
		for _, p := range paths {
			if strings.HasSuffix(p, "/internal/screen") || strings.HasSuffix(p, "/internal/overlay") {
				t.Errorf("%s imports %s", file, p)
			}
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			st, ok := n.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range st.Fields.List {
				// Also inside slices, maps, arrays and pointers.
				ast.Inspect(field.Type, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok && (id.Name == "string" || id.Name == "byte" || id.Name == "rune") {
						t.Errorf("%s: a struct field holds %s", file, id.Name)
					}
					return true
				})
			}
			return true
		})
	}
	if !found {
		t.Errorf("%s: no Go files found", dir)
	}
}

// The input filter hands out a count of the keys it passed on and nothing else about them, as
// docs/DESIGN.md says: its exported names are these and no more.
func TestInputHandsOutACount(t *testing.T) {
	want := []string{"Filter", "Filter.Asked", "Filter.Keys", "Filter.To", "Filter.Write", "New"}
	var got []string
	files, err := filepath.Glob(filepath.Join("internal", "input", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				name := d.Name.Name
				if d.Recv != nil {
					typ := d.Recv.List[0].Type
					if star, ok := typ.(*ast.StarExpr); ok {
						typ = star.X
					}
					name = typ.(*ast.Ident).Name + "." + name
				}
				got = append(got, name)
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch sp := sp.(type) {
					case *ast.TypeSpec:
						got = append(got, sp.Name.Name)
					case *ast.ValueSpec:
						for _, n := range sp.Names {
							got = append(got, n.Name)
						}
					}
				}
			}
		}
	}
	// A method counts only when it and its type are exported.
	got = slices.DeleteFunc(got, func(name string) bool {
		for part := range strings.SplitSeq(name, ".") {
			if !ast.IsExported(part) {
				return true
			}
		}
		return false
	})
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("internal/input exports %v, want %v", got, want)
	}
}

// tableRows returns the rows of the first table under the heading "## " + section in the markdown
// file at path, header and divider left out.
func tableRows(t *testing.T, path, section string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), "\n## "+section+"\n")
	if !ok {
		t.Fatalf("%s: no section %q", path, section)
	}
	var rows []string
	for _, line := range strings.Split(rest, "\n") {
		switch {
		case strings.HasPrefix(line, "|"):
			rows = append(rows, line)
		case len(rows) > 0, strings.HasPrefix(line, "## "):
			if len(rows) < 3 {
				t.Fatalf("%s: no table under %q", path, section)
			}
			return rows[2:]
		}
	}
	t.Fatalf("%s: no end to the table under %q", path, section)
	return nil
}

// The README's config table names the keys the reader takes, in its order, and no others.
func TestReadmeNamesEveryConfigKey(t *testing.T) {
	var got []string
	for _, row := range tableRows(t, "README.md", "Config") {
		cell, _, _ := strings.Cut(strings.TrimPrefix(row, "| "), " |")
		got = append(got, strings.Trim(cell, "`"))
	}
	if want := config.Keys(); !slices.Equal(got, want) {
		t.Errorf("README.md's config keys are %q; the reader takes %q", got, want)
	}
}

// "What littlepaws reads" is the same table, word for word, in the README and docs/DESIGN.md.
func TestReadmeTableMatchesDesign(t *testing.T) {
	readme, design := tableRows(t, "README.md", "What littlepaws reads"), tableRows(t, filepath.Join("docs", "DESIGN.md"), "What littlepaws reads")
	if !slices.Equal(readme, design) {
		t.Errorf("the tables differ:\nREADME.md:\n%s\ndocs/DESIGN.md:\n%s", strings.Join(readme, "\n"), strings.Join(design, "\n"))
	}
}
