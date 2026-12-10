package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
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
