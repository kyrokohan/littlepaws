package config

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		want       File
		err        string // a part of the error; "" means none
	}{
		{"nothing", "", File{}, ""},
		{"a good file", "# my cat\nhotkey = \"ctrl-a\"\n\n[[pet]] # the one\nkind = \"cat\"\ncolor = \"black\"   # dark\r\nsize = 4\n",
			File{Hotkey: "ctrl-a", Pets: []Pet{{Kind: "cat", Color: "black", Size: 4}}}, ""},
		{"the hotkey in a pet", "[[pet]]\nhotkey = \"none\"\n", File{}, `line 2: unknown key "hotkey"`},
		{"a # in a string", "[[pet]]\ncolor = \"a#b\" # c\n", File{Pets: []Pet{{Color: "a#b"}}}, ""},
		{"two tables", "[[pet]]\ncolor = \"black\"\n[[pet]]\ncolor = \"grey\"\n",
			File{Pets: []Pet{{Color: "black"}, {Color: "grey"}}}, ""},
		{"an unknown key", "[[pet]]\ncolour = \"black\"\n", File{}, `line 2: unknown key "colour"`},
		{"a pet's key above the tables", "color = \"black\"\n", File{}, `line 1: unknown key "color"`},
		{"an odd key", "[[pet]]\n\"a b\" = 1\n", File{}, "line 2: unknown key (not shown)"},
		{"a string for a number", "[[pet]]\nsize = \"3\"\n", File{}, "line 2: size needs a whole number"},
		{"a number for a string", "[[pet]]\ncolor = 3\n", File{}, "line 2: color needs a quoted string"},
		{"a zero", "[[pet]]\nsize = 0\n", File{}, "line 2: size needs a whole number above 0"},
		{"a sign", "[[pet]]\nsize = -4\n", File{}, "line 2: size needs"},
		{"text after a number", "[[pet]]\nsize = 4x\n", File{}, "line 2: size needs"},
		{"a backslash", "[[pet]]\ncolor = \"bl\\ack\"\n", File{}, "line 2: color is empty, or holds"},
		{"a control character", "[[pet]]\ncolor = \"bl\x07ack\"\n", File{}, "line 2: color is empty"},
		{"an empty string", "[[pet]]\ncolor = \"\"\n", File{}, "line 2: color is empty"},
		{"no closing quote", "[[pet]]\ncolor = \"black\n", File{}, "line 2: color has text after"},
		{"text after a string", "[[pet]]\ncolor = \"black\" grey\n", File{}, "line 2: color has text after"},
		{"another table", "[pet]\n", File{}, "line 1: the one table is [[pet]]"},
		{"a key twice", "[[pet]]\nsize = 3\nsize = 4\n", File{}, "line 3: size is set twice"},
		{"no value", "[[pet]]\nsize =\n", File{}, "line 2: size needs"},
		{"no =", "[[pet]]\nsize\n", File{}, "line 2: not a key = value line"},
		{"react off", "react = false # quiet\n", File{NoReact: true}, ""},
		{"react on", "react = true\n[[pet]]\n", File{Pets: []Pet{{}}}, ""},
		{"react quoted", "react = \"false\"\n", File{}, "line 1: react needs true or false"},
		{"react a number", "react = 1\n", File{}, "line 1: react needs true or false"},
		{"react capitalised", "react = False\n", File{}, "line 1: react needs true or false"},
		{"react with text after", "react = falsey\n", File{}, "line 1: react needs true or false"},
		{"react in a pet", "[[pet]]\nreact = false\n", File{}, `line 2: unknown key "react"`},
	} {
		got, err := Parse([]byte(tc.file))
		switch {
		case tc.err == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("%s: error %v, want one with %q", tc.name, err, tc.err)
		case !reflect.DeepEqual(got, tc.want):
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// Keys are the keys Parse takes: each one, set alone in its place, parses.
func TestKeys(t *testing.T) {
	for _, k := range keys {
		value := map[valueKind]string{str: `"x"`, num: "1", flag: "false"}[k.kind]
		file := k.name + " = " + value + "\n"
		if k.pet {
			file = "[[pet]]\n" + file
		}
		if _, err := Parse([]byte(file)); err != nil {
			t.Errorf("%s: %v", k.name, err)
		}
	}
	if got := Keys(); len(got) != len(keys) {
		t.Errorf("Keys() = %v", got)
	}
}

// Whatever a file holds, Parse returns, and an error is one short line that prints as it is.
func FuzzParse(f *testing.F) {
	f.Add([]byte("[[pet]]\nkind = \"cat\"\ncolor = \"black\"\nsize = 4\n"))
	f.Add([]byte("[[pet]]\ncolour = \"x\x1b[2J\"\n"))
	f.Add([]byte("\xff = \"\xfe\"\n[x"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, err := Parse(b)
		if err == nil {
			return
		}
		msg := err.Error()
		if len(msg) > 100 || strings.IndexFunc(msg, func(r rune) bool { return !strconv.IsPrint(r) }) >= 0 {
			t.Errorf("error %q is long or does not print", msg)
		}
	})
}
