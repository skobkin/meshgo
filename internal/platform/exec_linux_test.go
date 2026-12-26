//go:build linux

package platform

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestQuoteDesktopExecArg(t *testing.T) {
	for _, tc := range []struct{ name, arg, want string }{
		{"plain", "/opt/meshgo", `"/opt/meshgo"`},
		{"space", "/a b/meshgo", `"/a b/meshgo"`},
		{"quote", `/a"b`, `"/a\\"b"`},
		{"backslash", `/a\b`, `"/a\\\\b"`},
		{"dollar", `/a$b`, `"/a\\$b"`},
		{"backtick", "/a`b", "\"/a\\\\`b\""},
		{"percent", `/a%b`, `"/a%%b"`},
		{"field code", `/%f/%%`, `"/%%f/%%%%"`},
		{"combined", `/a \"$ %`, `"/a \\\\\\"\\$ %%"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := quoteDesktopExecArg(tc.arg); got != tc.want {
				t.Fatalf("quote %q: got %s, want %s", tc.arg, got, tc.want)
			}
		})
	}
}

func TestQuoteDesktopExecArgRoundTrip(t *testing.T) {
	alphabet := []string{"a", " ", "\t", `"`, "'", `\`, "$", "`", "%", "f", "s", "n", "=", "~", ";", "é"}
	args := []string{"", `\s`, `\\n`, "%%", "%%%"}
	for _, a := range alphabet {
		for _, b := range alphabet {
			for _, c := range alphabet {
				args = append(args, "/"+a+b+c)
			}
		}
	}

	for _, arg := range args {
		quoted := quoteDesktopExecArg(arg)
		got, ok := parseDesktopExecPath(quoted)
		if !ok || got != arg {
			t.Fatalf("inverse of %q (from %q): got %q, ok=%v", quoted, arg, got, ok)
		}
		decoded, err := specDecodeExec(quoted + " " + quoted)
		if err != nil {
			t.Fatalf("spec decode of %q (from %q): %v", quoted, arg, err)
		}
		if len(decoded) != 2 || decoded[0] != arg || decoded[1] != arg {
			t.Fatalf("spec decode of %q: got %q, want %q twice", quoted, decoded, arg)
		}
	}
}

func TestParseDesktopExecPathRejectsOtherForms(t *testing.T) {
	for _, value := range []string{
		"", `"`, `/opt/meshgo`, `"/a" "--start-hidden"`, `"/a`, `"/a%f"`, `"/a$b"`, `"/a\b"`, `"/a\\qb"`,
	} {
		if got, ok := parseDesktopExecPath(value); ok {
			t.Errorf("parse %q: expected rejection, got %q", value, got)
		}
	}
}

// specDecodeExec decodes an Exec value the way the Desktop Entry Specification
// describes it, independently from the code under test.
func specDecodeExec(value string) ([]string, error) {
	// 1. Escapes of values of type string.
	var unescaped strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' {
			unescaped.WriteByte(value[i])

			continue
		}
		i++
		if i == len(value) {
			return nil, errors.New("trailing backslash")
		}
		c, ok := map[byte]byte{'s': ' ', 'n': '\n', 't': '\t', 'r': '\r', '\\': '\\'}[value[i]]
		if !ok {
			return nil, fmt.Errorf("unknown string escape \\%c", value[i])
		}
		unescaped.WriteByte(c)
	}

	// 2. Quoting.
	var (
		args            []string
		arg             strings.Builder
		inArg, inQuotes bool
		line            = unescaped.String()
	)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inQuotes && c == '"':
			inQuotes = false
		case inQuotes && c == '\\':
			i++
			if i == len(line) || !strings.ContainsRune("\"`$\\", rune(line[i])) {
				return nil, errors.New("bad escape in quoted argument")
			}
			arg.WriteByte(line[i])
		case inQuotes && (c == '`' || c == '$'):
			return nil, fmt.Errorf("unescaped %c in quoted argument", c)
		case inQuotes:
			arg.WriteByte(c)
		case c == '"' && !inArg:
			inArg, inQuotes = true, true
		case c == ' ':
			if inArg {
				args = append(args, arg.String())
				arg.Reset()
				inArg = false
			}
		case strings.IndexByte("\t\n\"'\\><~|&;$*?#()`", c) >= 0:
			return nil, fmt.Errorf("reserved character %q outside quotes", c)
		default:
			inArg = true
			arg.WriteByte(c)
		}
	}
	if inQuotes {
		return nil, errors.New("unterminated quote")
	}
	if inArg {
		args = append(args, arg.String())
	}

	// 3. Field codes.
	for n, a := range args {
		if strings.Contains(strings.ReplaceAll(a, "%%", ""), "%") {
			return nil, fmt.Errorf("field code in %q", a)
		}
		args[n] = strings.ReplaceAll(a, "%%", "%")
	}

	return args, nil
}
