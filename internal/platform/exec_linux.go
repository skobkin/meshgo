//go:build linux

package platform

import "strings"

// Characters which need a backslash inside a quoted Exec argument.
const desktopExecEscaped = "\"`$\\"

// quoteDesktopExecArg renders one argument of an Exec key. The file has two
// levels of escaping: the quoting of the Exec key, and on top of it the escapes
// of string values, which double every backslash. A % starts a field code.
func quoteDesktopExecArg(arg string) string {
	var quoted strings.Builder
	for i := range len(arg) {
		if strings.IndexByte(desktopExecEscaped, arg[i]) >= 0 {
			quoted.WriteByte('\\')
		}
		quoted.WriteByte(arg[i])
	}
	escaped := strings.ReplaceAll(quoted.String(), `\`, `\\`)

	return `"` + strings.ReplaceAll(escaped, "%", "%%") + `"`
}

// parseDesktopExecPath reads back an Exec value which holds exactly one argument
// written by quoteDesktopExecArg.
func parseDesktopExecPath(value string) (string, bool) {
	if len(value) < 2 {
		return "", false
	}
	quoted := strings.ReplaceAll(value[1:len(value)-1], "%%", "%")
	quoted = strings.ReplaceAll(quoted, `\\`, `\`)
	var arg strings.Builder
	for i := 0; i < len(quoted); i++ {
		if quoted[i] == '\\' && i+1 < len(quoted) {
			i++
		}
		arg.WriteByte(quoted[i])
	}

	// Anything written differently is not ours.
	if quoteDesktopExecArg(arg.String()) != value {
		return "", false
	}

	return arg.String(), true
}
