//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func allowedLauncherFacts() launcherFacts {
	return launcherFacts{
		Release:           true,
		UID:               1000,
		Executable:        "/home/u/app/meshgo/meshgo",
		ExecutableRegular: true,
		ExecutableUID:     1000,
		Home:              "/home/u",
		HomeUID:           1000,
		Roots:             []string{"/home/u/app", "/home/u/.local/bin"},
		DataDir:           "/home/u/.local/share",
		TargetDirs:        []string{"/home/u/.local/share/applications", "/home/u/.local/share/icons"},
	}
}

func TestDecideLauncher(t *testing.T) {
	exe := func(path string) func(*launcherFacts) {
		return func(f *launcherFacts) { f.Executable = path }
	}
	for _, tc := range []struct {
		name   string
		change func(*launcherFacts)
		want   LauncherSkipReason
	}{
		{"allowed", func(*launcherFacts) {}, ""},
		{"local bin", exe("/home/u/.local/bin/meshgo"), ""},
		{"nested", exe("/home/u/app/a/b/c/meshgo"), ""},
		{"file named like a build folder", exe("/home/u/app/target"), ""},
		{"not a release", func(f *launcherFacts) { f.Release = false }, LauncherSkipNotRelease},
		{"managed", func(f *launcherFacts) { f.Managed = true }, LauncherSkipManagedBuild},
		{"root", func(f *launcherFacts) { f.UID = 0 }, LauncherSkipRoot},
		{"flatpak", func(f *launcherFacts) { f.Flatpak = true }, LauncherSkipFlatpak},
		{"snap", func(f *launcherFacts) { f.Snap = true }, LauncherSkipSnap},
		{"appimage", func(f *launcherFacts) { f.AppImage = true }, LauncherSkipAppImage},
		{"executable missing", exe(""), LauncherSkipExecutableMissing},
		{"not executable", func(f *launcherFacts) { f.ExecutableRegular = false }, LauncherSkipNotExecutable},
		{"foreign executable", func(f *launcherFacts) { f.ExecutableUID = 1001 }, LauncherSkipExecutableOwner},
		{"no home", func(f *launcherFacts) { f.Home = "" }, LauncherSkipHomeUnknown},
		{"foreign home", func(f *launcherFacts) { f.HomeUID = 0 }, LauncherSkipHomeOwner},
		{"backup", exe("/home/u/app/meshgo.go4updates.old"), LauncherSkipUpdateBackup},
		{"system path", exe("/usr/bin/meshgo"), LauncherSkipOutsideHome},
		{"home prefix is not home", exe("/home/u2/app/meshgo"), LauncherSkipOutsideHome},
		{"home root", exe("/home/u/meshgo"), LauncherSkipLocation},
		{"other folder", exe("/home/u/src/meshgo"), LauncherSkipLocation},
		{"root prefix is not root", exe("/home/u/application/meshgo"), LauncherSkipLocation},
		{"downloads", exe("/home/u/Downloads/meshgo"), LauncherSkipTemporaryLocation},
		{"download", exe("/home/u/app/download/meshgo"), LauncherSkipTemporaryLocation},
		{"cache", exe("/home/u/app/Cache/meshgo"), LauncherSkipTemporaryLocation},
		{"dot cache", exe("/home/u/.cache/meshgo"), LauncherSkipTemporaryLocation},
		{"tmp", exe("/home/u/app/tmp/meshgo"), LauncherSkipTemporaryLocation},
		{"temp", exe("/home/u/app/TEMP/x/meshgo"), LauncherSkipTemporaryLocation},
		{"build", exe("/home/u/app/build/meshgo"), LauncherSkipTemporaryLocation},
		{"dist", exe("/home/u/app/meshgo/dist/meshgo"), LauncherSkipTemporaryLocation},
		{"target", exe("/home/u/app/target/meshgo"), LauncherSkipTemporaryLocation},
		{"out", exe("/home/u/app/out/meshgo"), LauncherSkipTemporaryLocation},
		{"node modules", exe("/home/u/app/node_modules/meshgo"), LauncherSkipTemporaryLocation},
		{"trash", exe("/home/u/.local/share/Trash/files/meshgo"), LauncherSkipTemporaryLocation},
		{"dot trash", exe("/home/u/.Trash/meshgo"), LauncherSkipTemporaryLocation},
		{"go build", exe("/home/u/app/go-build123/meshgo"), LauncherSkipTemporaryLocation},
		{"mount", exe("/home/u/app/.mount_abc/meshgo"), LauncherSkipTemporaryLocation},
		{"equals sign", exe("/home/u/app/a=b/meshgo"), LauncherSkipUnsupportedPath},
		{"line feed", exe("/home/u/app/a\nb/meshgo"), LauncherSkipUnsupportedPath},
		{"carriage return", exe("/home/u/app/a\rb/meshgo"), LauncherSkipUnsupportedPath},
		{"tab", exe("/home/u/app/a\tb/meshgo"), LauncherSkipUnsupportedPath},
		{"C1 control", exe("/home/u/app/a\u0085b/meshgo"), LauncherSkipUnsupportedPath},
		{"delete", exe("/home/u/app/a\x7fb/meshgo"), LauncherSkipUnsupportedPath},
		{"invalid utf-8", exe("/home/u/app/a\xffb/meshgo"), LauncherSkipUnsupportedPath},
		{"data outside home", func(f *launcherFacts) { f.DataDir = "/srv/data" }, LauncherSkipDataOutsideHome},
		{"target outside home", func(f *launcherFacts) { f.TargetDirs[1] = "/srv/icons" }, LauncherSkipDataOutsideHome},
		{"data unknown", func(f *launcherFacts) { f.DataDir = "" }, LauncherSkipDataUncertain},
		{"target unknown", func(f *launcherFacts) { f.TargetDirs[0] = "" }, LauncherSkipDataUncertain},
		{"system entry", func(f *launcherFacts) { f.SystemEntry = true }, LauncherSkipSystemEntry},
		{"system entry unknown", func(f *launcherFacts) { f.SystemEntryUnknown = true }, LauncherSkipSystemEntryUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := allowedLauncherFacts()
			tc.change(&facts)
			if got := decideLauncher(facts); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGatherLauncherFacts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *launcherFixture)
		want  LauncherSkipReason
	}{
		{name: "app folder"},
		{name: "local bin", setup: func(t *testing.T, f *launcherFixture) {
			f.req.Executable = f.executable(t, ".local/bin/meshgo")
		}},
		{name: "managed build", want: LauncherSkipManagedBuild, setup: func(_ *testing.T, f *launcherFixture) {
			f.req.Managed = true
		}},
		{name: "executable behind a link", setup: func(t *testing.T, f *launcherFixture) {
			link := filepath.Join(f.home, "Downloads", "meshgo")
			symlink(t, f.req.Executable, link)
			f.req.Executable = link
		}},
		{name: "home behind a link", setup: func(t *testing.T, f *launcherFixture) {
			link := filepath.Join(t.TempDir(), "home")
			symlink(t, f.home, link)
			f.env.Home = link
		}},
		{name: "allowed root linked inside home", setup: func(t *testing.T, f *launcherFixture) {
			real := filepath.Dir(f.executable(t, "stuff/meshgo"))
			symlink(t, real, filepath.Join(f.home, "opt"))
			f.req.Executable = filepath.Join(f.home, "opt", "meshgo")
		}},
		{name: "allowed root linked to downloads", want: LauncherSkipTemporaryLocation, setup: func(t *testing.T, f *launcherFixture) {
			real := filepath.Dir(f.executable(t, "Downloads/meshgo"))
			symlink(t, real, filepath.Join(f.home, "opt"))
			f.req.Executable = filepath.Join(f.home, "opt", "meshgo")
		}},
		{name: "allowed root linked to home", want: LauncherSkipLocation, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, f.home, filepath.Join(f.home, "bin"))
			f.req.Executable = f.executable(t, "src/meshgo")
		}},
		{name: "allowed root linked above home", want: LauncherSkipLocation, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, filepath.Dir(f.home), filepath.Join(f.home, "bin"))
			f.req.Executable = f.executable(t, "src/meshgo")
		}},
		{name: "executable linked out of home", want: LauncherSkipOutsideHome, setup: func(t *testing.T, f *launcherFixture) {
			outside := filepath.Join(t.TempDir(), "meshgo")
			writeTestFile(t, outside, "bin", 0o700)
			link := filepath.Join(f.home, "app", "linked")
			symlink(t, outside, link)
			f.req.Executable = link
		}},
		{name: "executable missing", want: LauncherSkipExecutableMissing, setup: func(_ *testing.T, f *launcherFixture) {
			f.req.Executable += " (deleted)"
		}},
		{name: "executable path empty", want: LauncherSkipExecutableMissing, setup: func(_ *testing.T, f *launcherFixture) {
			f.req.Executable = ""
		}},
		{name: "executable is a folder", want: LauncherSkipNotExecutable, setup: func(_ *testing.T, f *launcherFixture) {
			f.req.Executable = filepath.Dir(f.req.Executable)
		}},
		{name: "no executable bit", want: LauncherSkipNotExecutable, setup: func(t *testing.T, f *launcherFixture) {
			if err := os.Chmod(f.req.Executable, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "other uid", want: LauncherSkipExecutableOwner, setup: func(_ *testing.T, f *launcherFixture) { f.env.UID++ }},
		{name: "root", want: LauncherSkipRoot, setup: func(_ *testing.T, f *launcherFixture) { f.env.UID = 0 }},
		{name: "relative home", want: LauncherSkipHomeUnknown, setup: func(_ *testing.T, f *launcherFixture) { f.env.Home = "home" }},
		{name: "flatpak variable", want: LauncherSkipFlatpak, setup: func(t *testing.T, _ *launcherFixture) { t.Setenv("FLATPAK_ID", "x") }},
		{name: "flatpak file", want: LauncherSkipFlatpak, setup: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, f.env.FlatpakInfo, "", 0o600)
		}},
		{name: "snap", want: LauncherSkipSnap, setup: func(t *testing.T, _ *launcherFixture) { t.Setenv("SNAP", "/snap/x") }},
		{name: "appimage", want: LauncherSkipAppImage, setup: func(t *testing.T, _ *launcherFixture) { t.Setenv("APPIMAGE", "/x.AppImage") }},
		{name: "appdir", want: LauncherSkipAppImage, setup: func(t *testing.T, _ *launcherFixture) { t.Setenv("APPDIR", "/x") }},
		{name: "relative data home is ignored", setup: func(t *testing.T, _ *launcherFixture) { t.Setenv("XDG_DATA_HOME", "data") }},
		{name: "custom data home", setup: func(t *testing.T, f *launcherFixture) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(f.home, "not", "yet"))
		}},
		{name: "data home outside", want: LauncherSkipDataOutsideHome, setup: func(t *testing.T, _ *launcherFixture) {
			t.Setenv("XDG_DATA_HOME", t.TempDir())
		}},
		{name: "data home linked outside", want: LauncherSkipDataOutsideHome, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, t.TempDir(), filepath.Join(f.home, "data"))
			t.Setenv("XDG_DATA_HOME", filepath.Join(f.home, "data", "share"))
		}},
		{name: "applications linked outside", want: LauncherSkipDataOutsideHome, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, t.TempDir(), filepath.Join(f.data, "applications"))
		}},
		{name: "icons linked outside", want: LauncherSkipDataOutsideHome, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, t.TempDir(), filepath.Join(f.data, "icons"))
		}},
		{name: "dangling applications link", want: LauncherSkipDataUncertain, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, filepath.Join(t.TempDir(), "gone"), filepath.Join(f.data, "applications"))
		}},
		{name: "data home below a file", want: LauncherSkipDataUncertain, setup: func(t *testing.T, f *launcherFixture) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(f.req.Executable, "share"))
		}},
		{name: "system entry", want: LauncherSkipSystemEntry, setup: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, filepath.Join(f.system, "applications", "meshgo.desktop"), "x", 0o600)
		}},
		{name: "system entry link", want: LauncherSkipSystemEntry, setup: func(t *testing.T, f *launcherFixture) {
			symlink(t, "/nonexistent", filepath.Join(f.system, "applications", "meshgo.desktop"))
		}},
		{name: "second system folder", want: LauncherSkipSystemEntry, setup: func(t *testing.T, f *launcherFixture) {
			other := t.TempDir()
			writeTestFile(t, filepath.Join(other, "applications", "meshgo.desktop"), "x", 0o600)
			t.Setenv("XDG_DATA_DIRS", f.system+":"+other)
		}},
		{name: "default folder besides the listed ones", want: LauncherSkipSystemEntry, setup: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, filepath.Join(f.defaultDir, "applications", "meshgo.desktop"), "x", 0o600)
		}},
		{name: "default folder without a list", want: LauncherSkipSystemEntry, setup: func(t *testing.T, f *launcherFixture) {
			t.Setenv("XDG_DATA_DIRS", "")
			writeTestFile(t, filepath.Join(f.defaultDir, "applications", "meshgo.desktop"), "x", 0o600)
		}},
		{name: "relative system folder is ignored", setup: func(t *testing.T, _ *launcherFixture) {
			t.Chdir(t.TempDir())
			writeTestFile(t, filepath.Join("rel", "applications", "meshgo.desktop"), "x", 0o600)
			t.Setenv("XDG_DATA_DIRS", "rel")
		}},
		{name: "own data folder in system folders", setup: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, filepath.Join(f.data, "applications", "meshgo.desktop"), "x", 0o600)
			link := filepath.Join(t.TempDir(), "link")
			symlink(t, f.data, link)
			t.Setenv("XDG_DATA_DIRS", f.data+"/:"+link+":"+f.system)
		}},
		{name: "system folder sharing our applications", setup: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, filepath.Join(f.data, "applications", "meshgo.desktop"), "x", 0o600)
			symlink(t, filepath.Join(f.data, "applications"), filepath.Join(f.system, "applications"))
		}},
		{name: "unreadable system folder", want: LauncherSkipSystemEntryUncertain, setup: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, filepath.Join(f.system, "applications"), "a file", 0o600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLauncherFixture(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			if got := decideLauncher(gatherLauncherFacts(f.req, f.env)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGatherLauncherFactsAllowsEveryRoot(t *testing.T) {
	for _, root := range []string{"app", "apps", "Applications", "opt", ".local/opt", "bin", ".local/bin"} {
		t.Run(root, func(t *testing.T) {
			f := newLauncherFixture(t)
			f.req.Executable = f.executable(t, root+"/x/meshgo")
			if got := decideLauncher(gatherLauncherFacts(f.req, f.env)); got != "" {
				t.Fatalf("skipped: %q", got)
			}
		})
	}
}

// "/" stands for a home of another user: tests can't give a folder away. The
// facts are only read from it.
func TestGatherLauncherFactsHomeOwner(t *testing.T) {
	info, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) == testUID() {
		t.Skip("the root folder belongs to the test user")
	}
	f := newLauncherFixture(t)
	f.env.Home = "/"

	facts := gatherLauncherFacts(f.req, f.env)

	if facts.HomeUID != int(stat.Uid) {
		t.Fatalf("home uid %d, want %d", facts.HomeUID, stat.Uid)
	}
	if got := decideLauncher(facts); got != LauncherSkipHomeOwner {
		t.Fatalf("got %q", got)
	}
}

// The real folders are only compared, never read.
func TestLauncherSystemDataDirs(t *testing.T) {
	manager, ok := newLauncherManager().(linuxLauncherManager)
	want := []string{"/usr/local/share", "/usr/share"}
	if !ok || !slices.Equal(manager.env.SystemDataDirs, want) {
		t.Fatalf("got %q, want %q", manager.env.SystemDataDirs, want)
	}
}
