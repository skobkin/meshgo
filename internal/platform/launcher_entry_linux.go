//go:build linux

package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// Later versions have to recognize entries written by this one: the marker and
// both checksum keys must keep their meaning.
const (
	launcherManagedLine = "X-MeshGo-Managed=true"
	launcherIconSHAKey  = "X-MeshGo-Icon-SHA256="
	launcherEntrySHAKey = "X-MeshGo-Entry-SHA256="
)

type launcherEntryState int

const (
	launcherEntryOwn launcherEntryState = iota
	launcherEntryForeign
	launcherEntryEdited
)

type launcherEntry struct {
	exec    string // raw value of the Exec key
	iconSHA string
}

func renderLauncherEntry(executable, iconSHA string) []byte {
	body := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=MeshGo
Comment=Desktop client for Meshtastic networks
Exec=%s
Icon=meshgo
Terminal=false
Categories=Network;InstantMessaging;
%s
%s%s
`, quoteDesktopExecArg(executable), launcherManagedLine, launcherIconSHAKey, iconSHA)

	return []byte(body + launcherEntrySHAKey + sha256Hex([]byte(body)) + "\n")
}

// parseLauncherEntry tells whether an entry is ours and unchanged. Its checksum
// covers all bytes of the file but the checksum line.
func parseLauncherEntry(data []byte) (launcherEntry, launcherEntryState) {
	var (
		entry launcherEntry
		body  strings.Builder
		sums  []string
	)
	lines := strings.SplitAfter(string(data), "\n")
	for _, line := range lines {
		value := strings.TrimSuffix(line, "\n")
		if sum, ok := strings.CutPrefix(value, launcherEntrySHAKey); ok {
			sums = append(sums, sum)

			continue
		}
		body.WriteString(line)
		if exec, ok := strings.CutPrefix(value, "Exec="); ok {
			entry.exec = exec
		}
		if sum, ok := strings.CutPrefix(value, launcherIconSHAKey); ok {
			entry.iconSHA = sum
		}
	}

	switch {
	case !slices.Contains(lines, launcherManagedLine+"\n"):
		return launcherEntry{}, launcherEntryForeign
	case len(sums) != 1 || sums[0] != sha256Hex([]byte(body.String())):
		return launcherEntry{}, launcherEntryEdited
	default:
		return entry, launcherEntryOwn
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}
