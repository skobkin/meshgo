//go:build linux

package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

const (
	launcherEntryFile = "applications/meshgo.desktop"
	launcherIconFile  = "icons/hicolor/scalable/apps/meshgo.svg"
	// Suffix of the binary which self-update keeps until the next start.
	updateBackupSuffix = ".go4updates.old"
)

var (
	// Folders below home where manual installations are expected.
	launcherRoots = []string{"app", "apps", "Applications", "opt", ".local/opt", "bin", ".local/bin"}
	// Folder names which hold downloads, caches, temporary files or builds.
	launcherTemporaryDirs = []string{
		"downloads", "download", "cache", ".cache", "tmp", "temp",
		"build", "dist", "target", "out", "node_modules", ".trash", "trash",
	}
	launcherTemporaryPrefixes = []string{"go-build", ".mount_"}
)

// launcherEnv is what the facts are gathered from.
type launcherEnv struct {
	Getenv      func(string) string
	Home        string
	UID         int
	FlatpakInfo string
	// SystemDataDirs are searched for a package's entry besides XDG_DATA_DIRS.
	SystemDataDirs []string
}

// launcherFacts is the input of the decision. Paths have their symlinks
// resolved; an empty one could not be determined.
type launcherFacts struct {
	Release, Managed        bool
	UID                     int
	Flatpak, Snap, AppImage bool
	Executable              string
	ExecutableRegular       bool // regular file with an executable bit
	ExecutableUID           int
	Home                    string
	HomeUID                 int
	Roots                   []string
	DataDir                 string
	TargetDirs              []string // parents of the entry and the icon
	SystemEntry             bool
	SystemEntryUnknown      bool
}

func gatherLauncherFacts(req LauncherRequest, env launcherEnv) launcherFacts {
	facts := launcherFacts{
		Release:  req.Release,
		Managed:  req.Managed,
		UID:      env.UID,
		Snap:     env.Getenv("SNAP") != "",
		AppImage: env.Getenv("APPIMAGE") != "" || env.Getenv("APPDIR") != "",
	}
	_, err := os.Stat(env.FlatpakInfo)
	facts.Flatpak = env.Getenv("FLATPAK_ID") != "" || !errors.Is(err, fs.ErrNotExist)

	if filepath.IsAbs(req.Executable) {
		if path, info, uid, ok := statResolved(req.Executable); ok {
			facts.Executable, facts.ExecutableUID = path, uid
			facts.ExecutableRegular = info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
		}
	}

	if !filepath.IsAbs(env.Home) {
		return facts
	}
	home, _, uid, ok := statResolved(env.Home)
	if !ok {
		return facts
	}
	facts.Home, facts.HomeUID = home, uid
	for _, root := range launcherRoots {
		// A root which is a link to home or above it would allow everything.
		if path, err := resolveExisting(filepath.Join(home, root)); err == nil && !pathWithin(path, home) {
			facts.Roots = append(facts.Roots, path)
		}
	}

	dataDir := env.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(env.Home, ".local", "share")
	}
	facts.DataDir, _ = resolveExisting(dataDir)
	if facts.DataDir == "" {
		return facts
	}
	for _, target := range []string{launcherEntryFile, launcherIconFile} {
		dir, _ := resolveExisting(filepath.Join(facts.DataDir, filepath.Dir(target)))
		facts.TargetDirs = append(facts.TargetDirs, dir)
	}
	// The defaults count even if XDG_DATA_DIRS leaves them out, as under
	// nix-shell or direnv: the menu's own environment may well have them.
	systemDirs := append(filepath.SplitList(env.Getenv("XDG_DATA_DIRS")), env.SystemDataDirs...)
	facts.SystemEntry, facts.SystemEntryUnknown = findSystemEntry(systemDirs, facts.DataDir)

	return facts
}

func decideLauncher(f launcherFacts) LauncherSkipReason {
	switch {
	case !f.Release:
		return LauncherSkipNotRelease
	case f.Managed:
		return LauncherSkipManagedBuild
	case f.UID == 0:
		return LauncherSkipRoot
	case f.Flatpak:
		return LauncherSkipFlatpak
	case f.Snap:
		return LauncherSkipSnap
	case f.AppImage:
		return LauncherSkipAppImage
	case f.Executable == "":
		return LauncherSkipExecutableMissing
	case !f.ExecutableRegular:
		return LauncherSkipNotExecutable
	case f.ExecutableUID != f.UID:
		return LauncherSkipExecutableOwner
	case f.Home == "":
		return LauncherSkipHomeUnknown
	case f.HomeUID != f.UID:
		return LauncherSkipHomeOwner
	case strings.HasSuffix(f.Executable, updateBackupSuffix):
		return LauncherSkipUpdateBackup
	case !pathWithin(f.Home, f.Executable):
		return LauncherSkipOutsideHome
	case inTemporaryDir(f.Home, f.Executable):
		return LauncherSkipTemporaryLocation
	case !slices.ContainsFunc(f.Roots, func(root string) bool { return pathWithin(root, f.Executable) }):
		return LauncherSkipLocation
	case !desktopEntryPathAllowed(f.Executable):
		return LauncherSkipUnsupportedPath
	case f.DataDir == "" || slices.Contains(f.TargetDirs, ""):
		return LauncherSkipDataUncertain
	case !pathWithin(f.Home, f.DataDir) ||
		slices.ContainsFunc(f.TargetDirs, func(dir string) bool { return !pathWithin(f.Home, dir) }):
		return LauncherSkipDataOutsideHome
	case f.SystemEntry:
		return LauncherSkipSystemEntry
	case f.SystemEntryUnknown:
		return LauncherSkipSystemEntryUncertain
	default:
		return ""
	}
}

// pathWithin compares by path components; a directory is within itself.
func pathWithin(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)

	return err == nil && filepath.IsLocal(rel)
}

func inTemporaryDir(home, executable string) bool {
	rel, err := filepath.Rel(home, filepath.Dir(executable))
	if err != nil {
		return true
	}

	return slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), func(name string) bool {
		name = strings.ToLower(name)

		return slices.Contains(launcherTemporaryDirs, name) ||
			slices.ContainsFunc(launcherTemporaryPrefixes, func(prefix string) bool {
				return strings.HasPrefix(name, prefix)
			})
	})
}

func desktopEntryPathAllowed(path string) bool {
	return utf8.ValidString(path) && !strings.Contains(path, "=") && !strings.ContainsFunc(path, unicode.IsControl)
}

func statResolved(path string) (string, os.FileInfo, int, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, 0, false
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", nil, 0, false
	}

	return resolved, info, int(stat.Uid), true
}

// resolveExisting resolves the symlinks of a path which may not exist yet, by
// way of its nearest existing parent. A dangling link is an error.
func resolveExisting(path string) (string, error) {
	path = filepath.Clean(path)
	missing := ""
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(resolved, missing), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, lstatErr := os.Lstat(path); !errors.Is(lstatErr, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		missing = filepath.Join(filepath.Base(path), missing)
		path = parent
	}
}

// findSystemEntry looks for a menu entry which ours would shadow.
func findSystemEntry(dirs []string, dataDir string) (found, unknown bool) {
	own, _ := resolveExisting(filepath.Join(dataDir, filepath.Dir(launcherEntryFile)))
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		// Our own directory may be listed too, directly or through links.
		if resolved, err := resolveExisting(filepath.Join(dir, filepath.Dir(launcherEntryFile))); err == nil && resolved == own {
			continue
		}
		switch _, err := os.Lstat(filepath.Join(dir, launcherEntryFile)); {
		case err == nil:
			return true, unknown
		case !errors.Is(err, fs.ErrNotExist):
			unknown = true
		}
	}

	return false, unknown
}
