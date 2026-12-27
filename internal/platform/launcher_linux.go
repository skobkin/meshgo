//go:build linux

package platform

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

type linuxLauncherManager struct {
	env launcherEnv
	// beforeCommit lets tests change a target right before it is written.
	beforeCommit func(path string)
	// link replaces os.Link in tests. nil means os.Link.
	link func(oldname, newname string) error
	// iconChanged tells running programs to look for icons again. nil skips it.
	iconChanged func() error
}

func newLauncherManager() LauncherManager {
	// Without a home directory the decision skips.
	home, _ := os.UserHomeDir()

	return linuxLauncherManager{iconChanged: announceIconChange, env: launcherEnv{
		Getenv:      os.Getenv,
		Home:        home,
		UID:         os.Geteuid(),
		FlatpakInfo: "/.flatpak-info",
		// The specification's default of XDG_DATA_DIRS.
		SystemDataDirs: []string{"/usr/local/share", "/usr/share"},
	}}
}

// launcherTarget is the state of one of the two files.
type launcherTarget struct {
	path    string
	exists  bool
	regular bool
	data    []byte
}

func (m linuxLauncherManager) Sync(req LauncherRequest) (LauncherResult, error) {
	facts := gatherLauncherFacts(req, m.env)
	if reason := decideLauncher(facts); reason != "" {
		return LauncherResult{Skipped: reason}, nil
	}

	entry, err := readLauncherTarget(filepath.Join(facts.DataDir, launcherEntryFile))
	if err != nil {
		return LauncherResult{}, fmt.Errorf("read menu entry: %w", err)
	}
	icon, err := readLauncherTarget(filepath.Join(facts.DataDir, launcherIconFile))
	if err != nil {
		return LauncherResult{}, fmt.Errorf("read menu icon: %w", err)
	}

	// Both files are checked before either of them is written.
	recorded, reason := checkLauncherEntry(entry, facts.Executable)
	if reason == "" {
		reason = checkLauncherIcon(icon, req, recorded.iconSHA)
	}
	if reason != "" {
		return LauncherResult{Skipped: reason}, nil
	}

	var result LauncherResult
	// The icon goes first, so that the entry never names a missing one.
	if !icon.exists || !bytes.Equal(icon.data, req.Icon) {
		result.IconWritten, err = m.write(icon, req.Icon)
		if err != nil {
			return result, fmt.Errorf("write menu icon: %w", err)
		}
		if !result.IconWritten {
			result.Skipped = LauncherSkipTargetChanged

			return result, nil
		}
		if !icon.exists {
			// An old GTK icon cache hides new icons while the theme folder looks
			// unchanged. Failing to touch it only delays the icon.
			now := time.Now()
			_ = os.Chtimes(filepath.Join(facts.DataDir, "icons", "hicolor"), now, now)
		}
		// Before the entry, so that the desktop finds the icon it names.
		if m.iconChanged != nil {
			if err := m.iconChanged(); err != nil {
				slog.Debug("announce menu icon change", "path", icon.path, "error", err)
			}
		}
	}

	// The entry records the icon which is installed now.
	want := renderLauncherEntry(facts.Executable, sha256Hex(req.Icon))
	if entry.exists && bytes.Equal(entry.data, want) {
		return result, nil
	}
	result.EntryWritten, err = m.write(entry, want)
	if err != nil {
		return result, fmt.Errorf("write menu entry: %w", err)
	}
	if !result.EntryWritten {
		result.Skipped = LauncherSkipTargetChanged
	}

	return result, nil
}

// checkLauncherEntry returns what an existing entry records, or why it has to
// be left alone.
func checkLauncherEntry(target launcherTarget, executable string) (launcherEntry, LauncherSkipReason) {
	if !target.exists {
		return launcherEntry{}, ""
	}
	if !target.regular {
		return launcherEntry{}, LauncherSkipForeignEntry
	}
	entry, state := parseLauncherEntry(target.data)
	switch state {
	case launcherEntryForeign:
		return entry, LauncherSkipForeignEntry
	case launcherEntryEdited:
		return entry, LauncherSkipEditedEntry
	}

	other, ok := parseDesktopExecPath(entry.exec)
	if !ok {
		return entry, LauncherSkipOtherCopyUnknown
	}
	if other == executable {
		return entry, ""
	}
	info, err := os.Stat(other)
	// Gone, or turned into a folder or a part of a longer path: take over.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && !info.Mode().IsRegular() {
		return entry, ""
	}
	if err != nil {
		return entry, LauncherSkipOtherCopyUnknown
	}
	// The old path may have become a link to us.
	if resolved, err := filepath.EvalSymlinks(other); err == nil && resolved == executable {
		return entry, ""
	}

	return entry, LauncherSkipOtherCopy
}

func checkLauncherIcon(target launcherTarget, req LauncherRequest, recordedSHA string) LauncherSkipReason {
	if !target.exists {
		return ""
	}
	isTarget := func(icon []byte) bool { return bytes.Equal(icon, target.data) }
	if target.regular &&
		(isTarget(req.Icon) || slices.ContainsFunc(req.KnownIcons, isTarget) || sha256Hex(target.data) == recordedSHA) {
		return ""
	}

	return LauncherSkipForeignIcon
}

// readLauncherTarget does not follow a symlink and does not open special files.
func readLauncherTarget(path string) (launcherTarget, error) {
	target := launcherTarget{path: path}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return target, nil
	}
	if err != nil {
		return target, err
	}
	target.exists, target.regular = true, info.Mode().IsRegular()
	if !target.regular {
		return target, nil
	}
	// #nosec G304 -- fixed file name below the checked data directory.
	target.data, err = os.ReadFile(path)

	return target, err
}

// write stores data if the target is still as it was read, and reports whether
// it did. A missing target is created with a hard link, which never replaces a
// file. Where the file system has no hard links, it is checked again and renamed
// like an existing one.
func (m linuxLauncherManager) write(old launcherTarget, data []byte) (bool, error) {
	tmpPath, err := writeTempFile(old.path, data, 0o644)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = os.Remove(tmpPath)
	}()
	if m.beforeCommit != nil {
		m.beforeCommit(old.path)
	}

	if !old.exists {
		link := m.link
		if link == nil {
			link = os.Link
		}
		err := link(tmpPath, old.path)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		slog.Debug("link menu file, renaming instead", "path", old.path, "error", err)
	}

	current, err := readLauncherTarget(old.path)
	if err != nil {
		return false, err
	}
	if current.exists != old.exists || current.regular != old.regular || !bytes.Equal(current.data, old.data) {
		return false, nil
	}
	if err := os.Rename(tmpPath, old.path); err != nil {
		return false, fmt.Errorf("rename temp file: %w", err)
	}

	return true, nil
}
