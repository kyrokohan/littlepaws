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
	Hotkey  string
	NoReact bool // react = false
	Pets    []Pet
}

// Pet is one [[pet]] table.
type Pet struct {
	Kind, Color string
	Size        int
}

// key is a key a file may hold: where it goes, and the kind of its value.
type key struct {
	name string
	pet  bool
	kind valueKind
}

// valueKind is what a key's value is.
type valueKind uint8

const (
	str  valueKind = iota // a quoted string
	num                   // a whole number above 0
	flag                  // true or false
)

// keys are the keys a file may hold, the file's own first, then a pet's.
var keys = []key{{"hotkey", false, str}, {"react", false, flag}, {"kind", true, str}, {"color", true, str}, {"size", true, num}}

// Keys lists the keys a file may hold, in the order keys has them.
func Keys() []string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.name
	}
	return names
}

// Parse reads a file: comments, `key = value` lines whose value is a quoted string with no `\`,
// a whole number above 0, or true or false, and [[pet]] tables. Any other line, or a key it does not know or has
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
		s, num, err := parseValue(strings.TrimSpace(value), k.kind)
		if err != nil {
			return File{}, fmt.Errorf("line %d: %s %v", n, name, err)
		}
		switch {
		case name == "hotkey":
			f.Hotkey = s
		case name == "react":
			f.NoReact = num == 0
		default:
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

// parseValue reads a value of kind k and the comment it may end with: a quoted string; a whole
// number above 0; or true or false, as 1 or 0. The error reads after the key's name.
func parseValue(v string, k valueKind) (string, int, error) {
	if k == flag {
		word := v[:len(v)-len(strings.TrimLeft(v, "aeflrstu"))]
		if (word != "true" && word != "false") || !onlyComment(v[len(word):]) {
			return "", 0, errors.New("needs true or false")
		}
		if word == "true" {
			return "", 1, nil
		}
		return "", 0, nil
	}
	if k == str {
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
