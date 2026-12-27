//go:build linux

package platform

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	testIconA = []byte("<svg>receiver</svg>\n")
	testIconB = []byte("<svg>antenna</svg>\n")
	testIconC = []byte("<svg>wave</svg>\n")
)

type launcherFixture struct {
	home, data, system string
	defaultDir         string // stands for /usr/share
	entry, icon        string
	env                launcherEnv
	req                LauncherRequest
}

// testUID is the user the tests pretend to be. CI runs them as root, which the
// launcher refuses, so root hands its test files to an ordinary user.
func testUID() int {
	if uid := os.Getuid(); uid != 0 {
		return uid
	}

	return 1000
}

func giveToTestUser(t *testing.T, path string) {
	t.Helper()
	if os.Getuid() != 0 {
		return
	}
	if err := os.Lchown(path, testUID(), testUID()); err != nil {
		t.Fatal(err)
	}
}

// newLauncherFixture isolates HOME and the XDG variables, with a release binary
// in ~/app/meshgo.
func newLauncherFixture(t *testing.T) *launcherFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &launcherFixture{home: filepath.Join(root, "home"), system: filepath.Join(root, "system")}
	f.defaultDir = filepath.Join(root, "default")
	f.data = filepath.Join(f.home, ".local", "share")
	f.entry = filepath.Join(f.data, "applications", "meshgo.desktop")
	f.icon = filepath.Join(f.data, "icons", "hicolor", "scalable", "apps", "meshgo.svg")
	for _, dir := range []string{f.data, f.system, f.defaultDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	giveToTestUser(t, f.home)
	for name, value := range map[string]string{
		"HOME": f.home, "XDG_DATA_HOME": "", "XDG_DATA_DIRS": f.system,
		"XDG_CONFIG_HOME": filepath.Join(f.home, ".config"), "XDG_CACHE_HOME": filepath.Join(f.home, ".cache"),
		"XDG_STATE_HOME": filepath.Join(f.home, ".state"), "XDG_RUNTIME_DIR": filepath.Join(root, "run"),
		"FLATPAK_ID": "", "SNAP": "", "APPIMAGE": "", "APPDIR": "",
	} {
		t.Setenv(name, value)
	}
	f.env = launcherEnv{Getenv: os.Getenv, Home: f.home, UID: testUID(), FlatpakInfo: filepath.Join(root, ".flatpak-info")}
	f.env.SystemDataDirs = []string{f.defaultDir}
	f.req = LauncherRequest{
		Executable: f.executable(t, "app/meshgo/meshgo"),
		Release:    true,
		Icon:       testIconA,
		KnownIcons: [][]byte{testIconA, testIconB, testIconC},
	}

	return f
}

func (f *launcherFixture) executable(t *testing.T, rel string) string {
	t.Helper()
	path := filepath.Join(f.home, rel)
	writeTestFile(t, path, "binary", 0o700)

	return path
}

func (f *launcherFixture) sync(t *testing.T) LauncherResult {
	t.Helper()
	result, err := linuxLauncherManager{env: f.env}.Sync(f.req)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	f.assertNoLeftovers(t)

	return result
}

func (f *launcherFixture) expect(t *testing.T, want LauncherResult) {
	t.Helper()
	if got := f.sync(t); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func (f *launcherFixture) assertNoLeftovers(t *testing.T) {
	t.Helper()
	err := filepath.WalkDir(f.home, func(path string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".tmp") {
			t.Errorf("temp file left behind: %s", path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// age moves both targets into the past, so that any write shows in the mtime.
func (f *launcherFixture) age(t *testing.T) {
	t.Helper()
	old := time.Unix(1_000_000, 0)
	for _, path := range []string{f.entry, f.icon} {
		if err := os.Chtimes(path, old, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func written(t *testing.T, path string) bool {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	return info.ModTime().Unix() != 1_000_000
}

func writeTestFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	giveToTestUser(t, path)
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	// #nosec G304 -- test paths are below a temporary directory.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func removeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

var launcherCreated = LauncherResult{IconWritten: true, EntryWritten: true}

// The golden file pins the format: later versions must recognize these entries.
func TestLauncherEntryGolden(t *testing.T) {
	got := renderLauncherEntry("/home/alex/My Apps/meshgo/meshgo", sha256Hex(testIconA))
	want := readTestFile(t, filepath.Join("testdata", "launcher.desktop"))
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	entry, state := parseLauncherEntry([]byte(want))
	if state != launcherEntryOwn || entry.iconSHA != sha256Hex(testIconA) {
		t.Fatalf("golden entry: state %v, %+v", state, entry)
	}
	if path, ok := parseDesktopExecPath(entry.exec); !ok || path != "/home/alex/My Apps/meshgo/meshgo" {
		t.Fatalf("golden exec: %q, %v", path, ok)
	}
}

func TestLauncherCreatesAndKeepsFiles(t *testing.T) {
	for _, rel := range []string{"app/meshgo/meshgo", ".local/bin/meshgo"} {
		t.Run(rel, func(t *testing.T) {
			f := newLauncherFixture(t)
			f.req.Executable = f.executable(t, rel)
			hicolor := filepath.Join(f.data, "icons", "hicolor")
			// The theme folders exist, so only an explicit touch changes the time.
			if err := os.MkdirAll(filepath.Dir(f.icon), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(hicolor, time.Unix(1_000_000, 0), time.Unix(1_000_000, 0)); err != nil {
				t.Fatal(err)
			}

			f.expect(t, launcherCreated)

			if got := readTestFile(t, f.icon); got != string(testIconA) {
				t.Fatalf("icon: %q", got)
			}
			if got := readTestFile(t, f.entry); !strings.Contains(got, "\nExec=\""+f.req.Executable+"\"\n") {
				t.Fatalf("entry: %q", got)
			}
			for _, path := range []string{f.entry, f.icon} {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o644 {
					t.Fatalf("mode of %s: %v %v", path, info.Mode(), err)
				}
			}
			if !written(t, hicolor) {
				t.Fatal("hicolor mtime was not updated")
			}

			f.age(t)
			f.expect(t, LauncherResult{})
			if written(t, f.entry) || written(t, f.icon) {
				t.Fatal("unchanged files were rewritten")
			}
		})
	}
}

func TestLauncherOwnership(t *testing.T) {
	edit := func(path func(*launcherFixture) string, change func(string) string) func(*testing.T, *launcherFixture) {
		return func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, path(f), change(readTestFile(t, path(f))), 0o644)
		}
	}
	entry := func(f *launcherFixture) string { return f.entry }
	icon := func(f *launcherFixture) string { return f.icon }
	replaceWithLink := func(path func(*launcherFixture) string) func(*testing.T, *launcherFixture) {
		return func(t *testing.T, f *launcherFixture) {
			moved := filepath.Join(f.home, "moved")
			if err := os.Rename(path(f), moved); err != nil {
				t.Fatal(err)
			}
			symlink(t, moved, path(f))
		}
	}
	replaceWithDir := func(path func(*launcherFixture) string) func(*testing.T, *launcherFixture) {
		return func(t *testing.T, f *launcherFixture) {
			removeTestFile(t, path(f))
			if err := os.Mkdir(path(f), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	moveBinary := func(t *testing.T, f *launcherFixture) {
		old := f.req.Executable
		f.req.Executable = f.executable(t, "bin/meshgo")
		removeTestFile(t, old)
	}

	for _, tc := range []struct {
		name   string
		change func(*testing.T, *launcherFixture)
		want   LauncherResult
	}{
		{name: "both unchanged"},
		{
			name:   "icon change writes the svg and the entry",
			change: func(_ *testing.T, f *launcherFixture) { f.req.Icon = testIconB },
			want:   launcherCreated,
		},
		{name: "move writes only the entry", change: moveBinary, want: LauncherResult{EntryWritten: true}},
		{name: "move and icon change", change: func(t *testing.T, f *launcherFixture) {
			moveBinary(t, f)
			f.req.Icon = testIconB
		}, want: launcherCreated},
		{name: "old path now links to us", change: func(t *testing.T, f *launcherFixture) {
			old := f.req.Executable
			f.req.Executable = f.executable(t, "bin/meshgo")
			removeTestFile(t, old)
			symlink(t, f.req.Executable, old)
		}, want: LauncherResult{EntryWritten: true}},
		{name: "binary moved one folder up", change: func(t *testing.T, f *launcherFixture) {
			if err := os.RemoveAll(filepath.Dir(f.req.Executable)); err != nil {
				t.Fatal(err)
			}
			f.req.Executable = f.executable(t, "app/meshgo")
		}, want: LauncherResult{EntryWritten: true}},
		{name: "binary moved one folder down", change: func(t *testing.T, f *launcherFixture) {
			removeTestFile(t, f.req.Executable)
			f.req.Executable = f.executable(t, "app/meshgo/meshgo/meshgo")
		}, want: LauncherResult{EntryWritten: true}},
		{name: "hard-linked copy", change: func(t *testing.T, f *launcherFixture) {
			link := filepath.Join(f.home, "bin", "meshgo")
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(f.req.Executable, link); err != nil {
				t.Fatal(err)
			}
			f.req.Executable = link
		}, want: LauncherResult{Skipped: LauncherSkipOtherCopy}},
		{name: "duplicate checksum line", change: edit(entry, func(s string) string {
			_, sum, _ := strings.Cut(s, launcherEntrySHAKey)

			return s + launcherEntrySHAKey + sum
		}), want: LauncherResult{Skipped: LauncherSkipEditedEntry}},
		{name: "missing icon is restored", change: func(t *testing.T, f *launcherFixture) {
			removeTestFile(t, f.icon)
		}, want: LauncherResult{IconWritten: true}},
		{name: "missing entry is restored", change: func(t *testing.T, f *launcherFixture) {
			removeTestFile(t, f.entry)
		}, want: LauncherResult{EntryWritten: true}},
		{name: "another built-in icon is ours", change: edit(icon, func(string) string { return string(testIconB) }),
			want: LauncherResult{IconWritten: true}},
		{name: "second copy", change: func(t *testing.T, f *launcherFixture) {
			f.req.Executable = f.executable(t, "bin/meshgo")
			f.req.Icon = testIconB
		}, want: LauncherResult{Skipped: LauncherSkipOtherCopy}},
		{name: "other copy cannot be checked", change: func(t *testing.T, f *launcherFixture) {
			old := f.req.Executable
			f.req.Executable = f.executable(t, "bin/meshgo")
			removeTestFile(t, old)
			symlink(t, old, old)
		}, want: LauncherResult{Skipped: LauncherSkipOtherCopyUnknown}},
		{name: "edited entry", change: edit(entry, func(s string) string {
			return strings.Replace(s, "Name=MeshGo", "Name=Mine", 1)
		}), want: LauncherResult{Skipped: LauncherSkipEditedEntry}},
		{name: "hidden entry", change: edit(entry, func(s string) string { return s + "Hidden=true\n" }),
			want: LauncherResult{Skipped: LauncherSkipEditedEntry}},
		{name: "entry without checksum", change: edit(entry, func(s string) string {
			body, _, _ := strings.Cut(s, "X-MeshGo-Entry-SHA256=")

			return body
		}), want: LauncherResult{Skipped: LauncherSkipEditedEntry}},
		{name: "foreign entry", change: edit(entry, func(string) string { return "[Desktop Entry]\nName=MeshGo\n" }),
			want: LauncherResult{Skipped: LauncherSkipForeignEntry}},
		{name: "foreign entry without icon", change: func(t *testing.T, f *launcherFixture) {
			writeTestFile(t, f.entry, "[Desktop Entry]\n", 0o644)
			removeTestFile(t, f.icon)
		}, want: LauncherResult{Skipped: LauncherSkipForeignEntry}},
		{name: "edited icon", change: edit(icon, func(s string) string { return s + "mine" }),
			want: LauncherResult{Skipped: LauncherSkipForeignIcon}},
		{name: "foreign icon without entry", change: func(t *testing.T, f *launcherFixture) {
			removeTestFile(t, f.entry)
			writeTestFile(t, f.icon, "mine", 0o644)
		}, want: LauncherResult{Skipped: LauncherSkipForeignIcon}},
		{name: "entry link", change: replaceWithLink(entry), want: LauncherResult{Skipped: LauncherSkipForeignEntry}},
		{name: "icon link", change: replaceWithLink(icon), want: LauncherResult{Skipped: LauncherSkipForeignIcon}},
		{name: "entry folder", change: replaceWithDir(entry), want: LauncherResult{Skipped: LauncherSkipForeignEntry}},
		{name: "icon folder", change: replaceWithDir(icon), want: LauncherResult{Skipped: LauncherSkipForeignIcon}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLauncherFixture(t)
			f.expect(t, launcherCreated)
			if tc.change != nil {
				tc.change(t, f)
			}
			before := map[string]string{}
			for _, path := range []string{f.entry, f.icon} {
				if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
					before[path] = readTestFile(t, path)
				}
			}
			f.age(t)

			f.expect(t, tc.want)

			if tc.want.Skipped != "" {
				for path, data := range before {
					if readTestFile(t, path) != data || written(t, path) {
						t.Fatalf("%s was touched", path)
					}
				}

				return
			}
			if got := readTestFile(t, f.icon); got != string(f.req.Icon) {
				t.Fatalf("icon: %q", got)
			}
			if got := readTestFile(t, f.entry); !strings.Contains(got, "Exec=\""+f.req.Executable+"\"") {
				t.Fatalf("entry: %q", got)
			}
			if !tc.want.IconWritten && written(t, f.icon) || !tc.want.EntryWritten && written(t, f.entry) {
				t.Fatal("unexpected write")
			}
		})
	}
}

func TestLauncherIconChangeKeepsOtherEntryLines(t *testing.T) {
	f := newLauncherFixture(t)
	f.expect(t, launcherCreated)
	before := strings.Split(readTestFile(t, f.entry), "\n")

	f.req.Icon = testIconB
	f.expect(t, launcherCreated)

	after := strings.Split(readTestFile(t, f.entry), "\n")
	if len(after) != len(before) {
		t.Fatalf("line count changed: %q", after)
	}
	for i, line := range after {
		isSum := strings.HasPrefix(line, launcherIconSHAKey) || strings.HasPrefix(line, launcherEntrySHAKey)
		if (line != before[i]) != isSum {
			t.Errorf("line %d: %q, was %q", i, line, before[i])
		}
	}
	if !slices.Contains(after, launcherIconSHAKey+sha256Hex(testIconB)) {
		t.Fatalf("entry does not record the installed icon: %q", after)
	}

	f.age(t)
	f.expect(t, LauncherResult{})
	if written(t, f.entry) || written(t, f.icon) {
		t.Fatal("unchanged files were rewritten")
	}
}

// A later release redraws an icon and lists only the new artwork.
func TestLauncherUpdatesRedrawnIcon(t *testing.T) {
	f := newLauncherFixture(t)
	f.expect(t, launcherCreated)
	f.req.Icon = testIconB
	f.expect(t, launcherCreated)
	redrawn := []byte("<svg>antenna, redrawn</svg>\n")
	f.req.Icon, f.req.KnownIcons = redrawn, [][]byte{redrawn}

	f.expect(t, launcherCreated)

	if got := readTestFile(t, f.icon); got != string(redrawn) {
		t.Fatalf("icon: %q", got)
	}
	if got := readTestFile(t, f.entry); !strings.Contains(got, sha256Hex(redrawn)) {
		t.Fatalf("entry: %q", got)
	}
}

func TestLauncherPolicySkipWritesNothing(t *testing.T) {
	f := newLauncherFixture(t)
	f.req.Release = false

	f.expect(t, LauncherResult{Skipped: LauncherSkipNotRelease})

	if _, err := os.Stat(filepath.Join(f.data, "applications")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected no applications folder: %v", err)
	}
}

func TestLauncherOwnDataDirInSystemDirs(t *testing.T) {
	f := newLauncherFixture(t)
	t.Setenv("XDG_DATA_DIRS", f.data+":"+f.system)
	f.expect(t, launcherCreated)
	f.expect(t, LauncherResult{})
}

// Running desktops see a new or replaced icon only when told about it.
func TestLauncherAnnouncesWrittenIcon(t *testing.T) {
	f := newLauncherFixture(t)
	calls := 0
	var iconThen string
	var entryThen []byte
	manager := linuxLauncherManager{env: f.env, iconChanged: func() error {
		calls++
		iconThen = readTestFile(t, f.icon)
		// #nosec G304 -- test paths are below a temporary directory.
		entryThen, _ = os.ReadFile(f.entry)

		return nil
	}}
	run := func(want LauncherResult, wantCalls int) {
		t.Helper()
		calls = 0
		if got, err := manager.Sync(f.req); err != nil || got != want {
			t.Fatalf("got %+v, %v, want %+v", got, err, want)
		}
		if calls != wantCalls {
			t.Fatalf("got %d notifications, want %d", calls, wantCalls)
		}
	}

	run(launcherCreated, 1)
	if iconThen != string(testIconA) || entryThen != nil {
		t.Fatalf("at creation: icon %q, entry %q", iconThen, entryThen)
	}
	run(LauncherResult{}, 0)

	f.req.Icon = testIconB
	run(launcherCreated, 1)
	if iconThen != string(testIconB) {
		t.Fatalf("at replacement: icon %q", iconThen)
	}

	removeTestFile(t, f.req.Executable)
	f.req.Executable = f.executable(t, "bin/meshgo")
	run(LauncherResult{EntryWritten: true}, 0)

	f.req.Release = false
	f.req.Icon = testIconC
	run(LauncherResult{Skipped: LauncherSkipNotRelease}, 0)

	f.req.Release = true
	writeTestFile(t, f.icon, "mine", 0o644)
	run(LauncherResult{Skipped: LauncherSkipForeignIcon}, 0)
}

func TestLauncherFailedIconNotificationKeepsEntry(t *testing.T) {
	f := newLauncherFixture(t)
	manager := linuxLauncherManager{env: f.env, iconChanged: func() error { return errors.New("no bus") }}

	result, err := manager.Sync(f.req)

	if err != nil || result != launcherCreated {
		t.Fatalf("got %+v, %v", result, err)
	}
	if got := readTestFile(t, f.entry); got != string(renderLauncherEntry(f.req.Executable, sha256Hex(testIconA))) {
		t.Fatalf("entry: %q", got)
	}
}

// A failed entry write is the same state as a crash between the two writes.
func TestLauncherRepairsAfterFailedEntryWrite(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	for _, tc := range []struct {
		name     string
		existing bool // a pair is installed before the failed run
		move     bool
		next     []byte // icon asked for by the run after the failure
		want     LauncherResult
	}{
		{name: "first run", next: testIconA, want: LauncherResult{EntryWritten: true}},
		{name: "first run, then another icon", next: testIconC, want: launcherCreated},
		{name: "icon change", existing: true, next: testIconB, want: LauncherResult{EntryWritten: true}},
		{name: "icon change, then another icon", existing: true, next: testIconC, want: launcherCreated},
		{name: "icon change, then back", existing: true, next: testIconA, want: LauncherResult{IconWritten: true}},
		{name: "move and icon change", existing: true, move: true, next: testIconB, want: LauncherResult{EntryWritten: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLauncherFixture(t)
			apps := filepath.Dir(f.entry)
			if tc.existing {
				f.expect(t, launcherCreated)
				f.req.Icon = testIconB
			} else if err := os.Mkdir(apps, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.move {
				removeTestFile(t, f.req.Executable)
				f.req.Executable = f.executable(t, "bin/meshgo")
			}
			chmod := func(mode os.FileMode) {
				// #nosec G302 -- test folder.
				if err := os.Chmod(apps, mode); err != nil {
					t.Fatal(err)
				}
			}
			chmod(0o500)
			t.Cleanup(func() { chmod(0o700) })

			result, err := linuxLauncherManager{env: f.env}.Sync(f.req)
			if err == nil || result != (LauncherResult{IconWritten: true}) {
				t.Fatalf("expected a failed entry write, got %+v, %v", result, err)
			}
			f.assertNoLeftovers(t)

			chmod(0o700)
			f.req.Icon = tc.next
			f.expect(t, tc.want)
			if got := readTestFile(t, f.icon); got != string(tc.next) {
				t.Fatalf("icon: %q", got)
			}
			want := renderLauncherEntry(f.req.Executable, sha256Hex(tc.next))
			if got := readTestFile(t, f.entry); got != string(want) {
				t.Fatalf("entry: %q, want %q", got, want)
			}
			f.expect(t, LauncherResult{})
		})
	}
}

func TestLauncherFailedIconWriteKeepsEntryAway(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	f := newLauncherFixture(t)
	icons := filepath.Dir(f.icon)
	if err := os.MkdirAll(icons, 0o700); err != nil {
		t.Fatal(err)
	}
	// #nosec G302 -- test folder.
	if err := os.Chmod(icons, 0o500); err != nil {
		t.Fatal(err)
	}
	// #nosec G302 -- test folder.
	t.Cleanup(func() { _ = os.Chmod(icons, 0o700) })

	manager := linuxLauncherManager{env: f.env, iconChanged: func() error {
		t.Error("announced an icon which was not written")

		return nil
	}}

	result, err := manager.Sync(f.req)

	if err == nil || result != (LauncherResult{}) {
		t.Fatalf("expected a failed icon write, got %+v, %v", result, err)
	}
	f.assertNoLeftovers(t)
	if _, err := os.Stat(f.entry); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected no entry: %v", err)
	}
}

func TestLauncherKeepsFilesWhichAppearMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
		target   func(*launcherFixture) string
		want     LauncherResult
	}{
		{"icon created", false, func(f *launcherFixture) string { return f.icon }, LauncherResult{}},
		{"entry created", false, func(f *launcherFixture) string { return f.entry }, LauncherResult{IconWritten: true}},
		{"icon replaced", true, func(f *launcherFixture) string { return f.icon }, LauncherResult{}},
		{"entry replaced", true, func(f *launcherFixture) string { return f.entry }, LauncherResult{IconWritten: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLauncherFixture(t)
			if tc.existing {
				f.expect(t, launcherCreated)
				removeTestFile(t, f.req.Executable)
				f.req.Executable = f.executable(t, "bin/meshgo")
				f.req.Icon = testIconB
			}
			target := tc.target(f)
			announced := false
			manager := linuxLauncherManager{env: f.env, beforeCommit: func(path string) {
				if path == target {
					writeTestFile(t, path, "theirs", 0o644)
				}
			}, iconChanged: func() error {
				announced = true

				return nil
			}}

			result, err := manager.Sync(f.req)

			tc.want.Skipped = LauncherSkipTargetChanged
			if err != nil || result != tc.want {
				t.Fatalf("got %+v, %v, want %+v", result, err, tc.want)
			}
			if announced != tc.want.IconWritten {
				t.Fatalf("announced: %v", announced)
			}
			if got := readTestFile(t, target); got != "theirs" {
				t.Fatalf("replaced a file which appeared meanwhile: %q", got)
			}
			f.assertNoLeftovers(t)
		})
	}
}

func TestLauncherIsIndependentFromAutostart(t *testing.T) {
	f := newLauncherFixture(t)
	f.expect(t, launcherCreated)
	entry := readTestFile(t, f.entry)
	f.age(t)

	for _, cfg := range []AutostartConfig{
		{Enabled: true, Mode: AutostartModeNormal},
		{Enabled: true, Mode: AutostartModeBackground},
		{},
	} {
		if err := newAutostartManager().Sync(cfg); err != nil {
			t.Fatalf("sync autostart %+v: %v", cfg, err)
		}
		f.expect(t, LauncherResult{})
		if written(t, f.entry) || written(t, f.icon) || readTestFile(t, f.entry) != entry {
			t.Fatalf("launcher touched with autostart %+v", cfg)
		}
	}
	if bytes.Contains([]byte(entry), []byte(startHiddenArg)) ||
		!strings.Contains(entry, "\nExec="+quoteDesktopExecArg(f.req.Executable)+"\n") {
		t.Fatalf("Exec must have no arguments: %q", entry)
	}
}

func TestLauncherWithoutHardLinks(t *testing.T) {
	noLinks := func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EPERM}
	}

	t.Run("creates both files", func(t *testing.T) {
		f := newLauncherFixture(t)
		result, err := linuxLauncherManager{env: f.env, link: noLinks}.Sync(f.req)
		if err != nil || result != launcherCreated {
			t.Fatalf("got %+v, %v", result, err)
		}
		f.assertNoLeftovers(t)
		f.expect(t, LauncherResult{})
	})

	t.Run("keeps a file which appears meanwhile", func(t *testing.T) {
		f := newLauncherFixture(t)
		manager := linuxLauncherManager{env: f.env, link: noLinks, beforeCommit: func(path string) {
			writeTestFile(t, path, "theirs", 0o644)
		}}
		result, err := manager.Sync(f.req)
		if err != nil || result != (LauncherResult{Skipped: LauncherSkipTargetChanged}) {
			t.Fatalf("got %+v, %v", result, err)
		}
		if got := readTestFile(t, f.icon); got != "theirs" {
			t.Fatalf("icon: %q", got)
		}
		f.assertNoLeftovers(t)
	})
}
