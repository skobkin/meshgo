# Repository Guidelines

## Project Structure & Module Organization
- `cmd/gui`: desktop app entrypoint (Fyne UI).
- `cmd/debug`: CLI debug tool for connecting to a node and inspecting frames/events.
- `internal/app`: runtime wiring, app constants, path resolution.
- `internal/ui`: tabs, widgets, and UI behavior tests.
- `internal/radio`, `internal/transport`, `internal/connectors`: protocol decode, transport, and bus topics.
- `internal/bluez`: BlueZ (D-Bus) Bluetooth client for Linux.
- `internal/winble`: Bluetooth LE client for Windows (WinRT). Files without a build tag hold the decisions and are tested on any system.
- `internal/domain`: in-memory stores/models and sync orchestration.
- `internal/persistence`: SQLite schema, migrations, repositories, writer queue.
- `internal/resources`: embedded icons.
- `packaging/linux`: sample desktop entry and icon for distro packagers.
- `internal/radio/meshtasticpb`: generated protobuf bindings used by codec logic.

## Build, Test, and Development Commands
- `go build ./...`: build all binaries and packages.
- `go test ./...`: run all unit tests.
- `-tags no_selfupdate`: variant without the self-update code, for package-manager builds.
- `go run ./cmd/gui`: start the desktop app.
- `go run ./cmd/debug --host <node-ip> --no-subscribe`: run one-shot initial config/debug flow.
- `go run ./cmd/debug --host <node-ip> --listen-for 30s`: subscribe for a bounded session.

## Experimental Features
- A feature without enough testing in practice is marked with `newExperimentalMark`, next to the control which starts or turns it on. Declare it in the `var` block of `internal/ui/experimental_mark.go`.
- Once it is proven, delete its variable, remove the marks the compiler then reports, and update the tests and `README.md`.

## Adding an App Icon
- Put `app-{dark,light}.svg`, `tray-{dark,light}.svg` and `launcher.svg` into `internal/resources/ui/app_icons/<id>/`.
- Run `sh internal/resources/outline-icons.sh internal/resources/ui/app_icons/<id>` (needs Inkscape): Fyne doesn't scale `stroke-width` with the viewBox, so strokes must be converted to filled outlines.
- Add one constant and one table line in `internal/config/application_icon.go`.
- Extend the list in `TestApplicationIcons_Table`: it pins the order on purpose.
- When redrawing a shipped `launcher.svg`, keep its old bytes among `KnownIcons` (`cmd/gui/menu_entry.go`), or an installed icon whose menu entry was deleted is taken for a foreign one.

## Windows Icon Regeneration
- Source artwork: `internal/resources/ui/app_icons/receiver` (the default icon). The EXE icon doesn't follow the in-app setting.
- Regenerate the multi-size ICO with `sh cmd/gui/render-ico.sh` (needs Inkscape and ImageMagick 7).
- Regenerate the Windows resource object from the repository root: `go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico cmd/gui/icon_windows.ico -o cmd/gui/icon_windows_amd64.syso`
- Commit both files together when icon changes: `cmd/gui/icon_windows.ico` and `cmd/gui/icon_windows_amd64.syso`.

## Coding Style & Naming Conventions
- Language: Go (`go 1.26` in `go.mod`). `toolchain go1.27.5` is a minimum only where `GOTOOLCHAIN=auto` (as in the release image); the `golang` CI images set `local` and use their own Go version.
- Linux GUI builds use Fyne 2.8 with both X11 and Wayland support and need these development packages (Debian/Ubuntu names): `pkg-config libgl1-mesa-dev libx11-dev libxrandr-dev libxinerama-dev libxcursor-dev libxi-dev libxxf86vm-dev libwayland-dev libxkbcommon-dev`.
- Import `go4updates/selfupdate`, directly or through `go4updates/ui/fyne/update/selfupdater`, only in files built without the `no_selfupdate` tag (`internal/ui/selfupdate_enabled.go` and its test).
- `internal/app` must not import Fyne or `go4updates/ui/fyne`: `cmd/debug` uses it and is released with `CGO_ENABLED=0`.
- The archive `name_template`, the binary name and `checksums.txt` in `.goreleaser.yml` are a contract with already installed versions: changing any of them breaks their self-update.
- Formatting is mandatory: run `gofmt -w` on changed Go files.
- Package names are short lowercase nouns (`ui`, `domain`, `persistence`).
- Exported identifiers: `PascalCase`; internal helpers: `camelCase`.
- Keep UI updates on Fyne’s UI thread (`fyne.Do`/`fyne.DoAndWait`) when triggered from goroutines.
- Use structured logging (`slog`) for runtime/platform operations and failures; include actionable context fields (for example operation trigger, mode, target path/key).
- Use graceful degradation pattern where appropriate. If some information is missing, but it's not an obstacle, then it should be shown as missing and app should not crash.
- Proactively suggest refactoring when code shows weak technical depth, poor readability, or unclear structure; call out concrete improvement options.

## Testing Guidelines
- If you need to build binaries for interactive testing, build them in `dist` which is ignored by Git.
- Place tests next to code using `*_test.go` (example: `internal/ui/chats_tab_test.go`).
- Prefer table-driven tests for codec/domain logic.
- Run focused tests during iteration, then `go test ./...` before opening a PR.
- Coverage target is pragmatic: new logic paths should include tests, especially decode/migration/store behavior.
- When fixing the bug, try to cover it and similar cases with tests to avoid regressions in the future.
- Fyne race-detector rule: tests that drive real GUI interactions (`fynetest.NewTempWindow`, `fynetest.Tap`, async UI state checks) are flaky under `go test -race`; guard only those tests with `if raceDetectorEnabled { t.Skip("Fyne GUI interaction tests are not stable under the race detector") }` and keep pure logic/UI formatting tests runnable under `-race`.
- Reuse existing race flag wiring in `internal/ui/race_enabled_test.go` and `internal/ui/race_disabled_test.go`; do not add ad-hoc race checks in individual tests.

## Completion Checklist
- Before finishing work and saying it is done, run the same baseline checks as CI:
  - `go fmt ./...` (and ensure changed files are formatted)
  - `CGO_ENABLED=0 go vet -tags ci ./...`
  - `CGO_ENABLED=0 go vet -tags ci,no_selfupdate ./...`
  - `GOOS=windows CGO_ENABLED=0 go vet -tags ci ./...`
  - `CGO_ENABLED=0 golangci-lint run --build-tags ci ./...`
  - `CGO_ENABLED=0 golangci-lint run --build-tags ci,no_selfupdate ./...`
  - `GOOS=windows CGO_ENABLED=0 golangci-lint run --build-tags ci ./...`
  - `CGO_ENABLED=0 go test -tags ci ./...`
  - `CGO_ENABLED=0 go test -tags ci,no_selfupdate ./internal/ui/...`
  - `go build ./...` (with CGO and without the `ci` tag, to compile the real GUI driver)
- The `GOOS=windows` commands matter: the other checks skip Windows files, and nothing else compiles them before a release.
- Fyne's `ci` build tag replaces its OpenGL driver with the software one, so these checks need no C compiler or graphics headers. `CGO_ENABLED=0` fails without the tag. `go test -race` needs CGO, so run it without `CGO_ENABLED=0`.
- If `PLAN.md` exists in the repository root and is relevant to the current task, update implementation progress there before finishing:
  - Mark completed items by checking relevant task checkboxes.
  - And/or update the `Current Status` section at the beginning with a short written progress summary.
- Do not state that work is done if any of the checks above fail.
- When writing work summary when the task is completed, also provide recommended commit message.

## Commit & Pull Request Guidelines
- Follow Conventional Commits used in history: `feat(ui): ...`, `fix(ui): ...`, `chore: ...`.
- Keep commits scoped and explain behavioral impact in the subject.
- PRs should include a clear summary of user-visible changes.
- PRs should include testing performed (`go test ./...`, manual GUI/debug steps).
- PRs should include screenshots/GIFs for UI changes.
- If a PR changes database schema, it must include corresponding migrations in the same PR.
- PR description should include migration notes only when users may lose data or must perform manual actions (for example backup/cleanup/migration commands).

## Configuration & Data Paths
- Runtime files are stored under `os.UserConfigDir()/meshgo`: `config.json`, `app.db`, `app.log`.
- Avoid hard-coding node IPs in code; pass host via config or `--host` for debug runs.
