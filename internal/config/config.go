// Package config reads littlepaws' config file, a small strict part of TOML, from bytes it is
// handed: it opens no file and reads no environment.
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// File is what a config file says. A key it leaves out is the zero value.
type File struct {
	Hotkey string
	Pets   []Pet
}

// Pet is one [[pet]] table.
type Pet struct {
	Kind, Color string
	Size        int
}

// key is a key a file may hold: where it goes, and whether its value is a whole number or a
// quoted string.
type key struct {
	name string
	pet  bool
	num  bool
}

// keys are the keys a file may hold, the file's own first, then a pet's.
var keys = []key{{"hotkey", false, false}, {"kind", true, false}, {"color", true, false}, {"size", true, true}}

// Keys lists the keys a file may hold, in the order keys has them.
func Keys() []string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.name
	}
	return names
}

// Parse reads a file: comments, `key = value` lines whose value is a quoted string with no `\` or
// a whole number above 0, and [[pet]] tables. Any other line, or a key it does not know or has
// already seen in its table, is an error naming the line, and the File is then empty.
func Parse(b []byte) (File, error) {
	var f File
	seen := map[string]bool{}
	for n, line := range strings.Split(string(b), "\n") {
		n++
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			if head, _, _ := strings.Cut(line, "#"); strings.TrimSpace(head) != "[[pet]]" {
				return File{}, fmt.Errorf("line %d: the one table is [[pet]]", n)
			}
			f.Pets = append(f.Pets, Pet{})
			clear(seen)
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		k, known := lookup(name, len(f.Pets) > 0)
		switch {
		case !ok:
			return File{}, fmt.Errorf("line %d: not a key = value line", n)
		case !known:
			return File{}, fmt.Errorf("line %d: unknown key %s", n, shown(name))
		case seen[name]:
			return File{}, fmt.Errorf("line %d: %s is set twice", n, name)
		}
		seen[name] = true
		s, num, err := parseValue(strings.TrimSpace(value), k.num)
		if err != nil {
			return File{}, fmt.Errorf("line %d: %s %v", n, name, err)
		}
		if !k.pet {
			f.Hotkey = s
		} else {
			p := &f.Pets[len(f.Pets)-1]
			switch name {
			case "kind":
				p.Kind = s
			case "color":
				p.Color = s
			case "size":
				p.Size = num
			}
		}
	}
	return f, nil
}

// lookup finds the key called name where a line stands: in a pet's table, or above every table.
func lookup(name string, inPet bool) (key, bool) {
	for _, k := range keys {
		if k.name == name && k.pet == inPet {
			return k, true
		}
	}
	return key{}, false
}

// shown is a key fit to print in an error: quoted when it is a short bare key, else nothing of it.
func shown(name string) string {
	if name == "" || len(name) > 32 || strings.TrimLeft(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		return "(not shown)"
	}
	return strconv.Quote(name)
}

// parseValue reads a value and the comment it may end with: a quoted string, or with num a whole
// number above 0. The error reads after the key's name.
func parseValue(v string, num bool) (string, int, error) {
	if !num {
		if !strings.HasPrefix(v, `"`) {
			return "", 0, errors.New("needs a quoted string")
		}
		s, rest, ok := strings.Cut(v[1:], `"`)
		if !ok || !onlyComment(rest) {
			return "", 0, errors.New("has text after its value, or no closing quote")
		}
		if s == "" || strings.ContainsRune(s, '\\') || !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) >= 0 {
			return "", 0, errors.New("is empty, or holds a \\ or a character that does not print")
		}
		return s, 0, nil
	}
	digits := v[:len(v)-len(strings.TrimLeft(v, "0123456789"))]
	if !onlyComment(v[len(digits):]) || digits == "" || digits[0] == '0' || len(digits) > 6 {
		return "", 0, errors.New("needs a whole number above 0")
	}
	n, _ := strconv.Atoi(digits)
	return "", n, nil
}

// onlyComment reports whether what follows a value is nothing, or a comment.
func onlyComment(rest string) bool {
	rest = strings.TrimSpace(rest)
	return rest == "" || rest[0] == '#'
}
