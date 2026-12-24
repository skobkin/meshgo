package ui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	updates "github.com/skobkin/go4updates"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
)

// stubUpdater scripts Apply for the install guard tests.
type stubUpdater struct {
	apply func(ctx context.Context, onProgress func(fyneupdate.Progress)) (fyneupdate.Applied, error)
}

func (s stubUpdater) Check(context.Context, updates.Result) (string, error) {
	return "asset", nil
}

func (s stubUpdater) Apply(
	ctx context.Context, _ updates.Result, onProgress func(fyneupdate.Progress),
) (fyneupdate.Applied, error) {
	return s.apply(ctx, onProgress)
}

func testInstallGuard(
	apply func(ctx context.Context, onProgress func(fyneupdate.Progress)) (fyneupdate.Applied, error),
) *installGuard {
	return &installGuard{Updater: stubUpdater{apply: apply}, logger: slog.New(slog.DiscardHandler)}
}

func applyGuard(guard *installGuard) (fyneupdate.Applied, error) {
	return guard.Apply(context.Background(), updates.Result{}, nil)
}

func TestInstallGuardTracksInstalling(t *testing.T) {
	var (
		guard *installGuard
		seen  []bool
	)

	guard = testInstallGuard(func(_ context.Context, onProgress func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
		for _, stage := range []fyneupdate.Stage{
			fyneupdate.StageDownloading,
			fyneupdate.StageInstalling,
			fyneupdate.StageCompleted,
		} {
			onProgress(fyneupdate.Progress{Stage: stage})

			seen = append(seen, guard.installing())
		}

		return fyneupdate.Applied{Version: "2.0.0"}, nil
	})

	var forwarded int

	applied, err := guard.Apply(context.Background(), updates.Result{}, func(fyneupdate.Progress) { forwarded++ })
	if err != nil || applied.Version != "2.0.0" {
		t.Fatalf("Apply = %+v, %v; want the stub's outcome", applied, err)
	}

	if forwarded != 3 {
		t.Fatalf("forwarded progress reports = %d, want 3", forwarded)
	}

	want := []bool{false, true, true}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("installing after report %d = %v, want %v", i, seen[i], want[i])
		}
	}

	if guard.installing() {
		t.Fatal("installing must clear once Apply returns")
	}
}

func TestInstallGuardAllowsOneApplyAtATime(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})

	var calls int

	guard := testInstallGuard(func(context.Context, func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
		calls++
		if calls == 1 {
			close(entered)
			<-release

			return fyneupdate.Applied{}, errors.New("download failed")
		}

		return fyneupdate.Applied{}, nil
	})

	done := make(chan struct{})

	go func() {
		defer close(done)

		_, _ = applyGuard(guard)
	}()

	<-entered

	_, err := applyGuard(guard)

	var updateErr *fyneupdate.Error
	if !errors.As(err, &updateErr) || !updateErr.Retryable {
		t.Fatalf("concurrent Apply error = %v, want a retryable update error", err)
	}

	close(release)
	<-done

	if _, err := applyGuard(guard); err != nil {
		t.Fatalf("Apply after the first finished: %v", err)
	}

	if calls != 2 {
		t.Fatalf("inner Apply calls = %d, want 2", calls)
	}
}

func TestInstallGuardOffersNothingAfterInstall(t *testing.T) {
	var calls int

	guard := testInstallGuard(func(context.Context, func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
		calls++

		return fyneupdate.Applied{Version: "2.0.0"}, nil
	})

	if _, err := applyGuard(guard); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	_, checkErr := guard.Check(context.Background(), updates.Result{})
	_, applyErr := applyGuard(guard)

	for name, err := range map[string]error{"Check": checkErr, "Apply": applyErr} {
		var updateErr *fyneupdate.Error
		if !errors.As(err, &updateErr) || updateErr.Retryable || !strings.Contains(updateErr.Summary, "restart") {
			t.Fatalf("%s error = %v, want a final advice to restart", name, err)
		}
	}

	if calls != 1 {
		t.Fatalf("inner Apply calls = %d, want 1", calls)
	}
}

func TestInstallGuardShutdown(t *testing.T) {
	tests := []struct {
		name         string
		installing   bool
		wantCanceled bool
	}{
		{name: "cancels a download", wantCanceled: true},
		{name: "waits for an installation", installing: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var runCtx context.Context

				release := make(chan struct{})
				guard := testInstallGuard(func(ctx context.Context, onProgress func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
					if tc.installing {
						onProgress(fyneupdate.Progress{Stage: fyneupdate.StageInstalling})
					}

					runCtx = ctx

					<-release

					return fyneupdate.Applied{}, ctx.Err()
				})

				go func() { _, _ = applyGuard(guard) }()

				synctest.Wait()

				stopped := make(chan struct{})

				go func() {
					defer close(stopped)

					guard.shutdown()
				}()

				synctest.Wait()

				if isClosed(stopped) {
					t.Fatal("shutdown returned while Apply was still running")
				}

				if got := runCtx.Err() != nil; got != tc.wantCanceled {
					t.Fatalf("canceled = %v, want %v", got, tc.wantCanceled)
				}

				close(release)
				<-stopped

				if _, err := applyGuard(guard); !errors.Is(err, context.Canceled) {
					t.Fatalf("Apply after shutdown = %v, want it refused", err)
				}
			})
		})
	}
}

// The installer may already be past its last look at the context when the
// shutdown cancels it.
func TestInstallGuardCountsSuccessDespiteShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		guard := testInstallGuard(func(context.Context, func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
			<-release

			return fyneupdate.Applied{Version: "2.0.0"}, nil
		})

		go func() { _, _ = applyGuard(guard) }()

		synctest.Wait()

		go guard.shutdown()

		synctest.Wait()
		close(release)
		synctest.Wait()

		_, err := guard.Check(context.Background(), updates.Result{})

		var updateErr *fyneupdate.Error
		if !errors.As(err, &updateErr) || updateErr.Retryable {
			t.Fatalf("Check = %v, want the update counted as installed", err)
		}
	})
}

// blockingHandler holds every record back until release is closed.
type blockingHandler struct {
	slog.Handler

	release <-chan struct{}
}

func (h blockingHandler) Handle(ctx context.Context, record slog.Record) error {
	<-h.release

	return h.Handler.Handle(ctx, record)
}

// The log may be closed as soon as shutdown returns.
func TestInstallGuardLogsOutcomeBeforeShutdownReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf bytes.Buffer

		release := make(chan struct{})
		guard := testInstallGuard(func(ctx context.Context, _ func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
			<-ctx.Done()

			return fyneupdate.Applied{}, ctx.Err()
		})
		guard.logger = slog.New(blockingHandler{Handler: slog.NewTextHandler(&buf, nil), release: release})

		go func() { _, _ = applyGuard(guard) }()

		synctest.Wait()

		stopped := make(chan struct{})

		go func() {
			defer close(stopped)

			guard.shutdown()
		}()

		synctest.Wait()

		if isClosed(stopped) {
			t.Fatal("shutdown returned before the outcome was logged")
		}

		close(release)
		<-stopped

		if !strings.Contains(buf.String(), "self-update canceled") {
			t.Fatalf("log = %q, want the outcome", buf.String())
		}
	})
}

func TestInstallGuardRestoresMissingExecutable(t *testing.T) {
	errInstall := errors.New("replacement failed")

	tests := []struct {
		name         string
		present      bool
		cleanupFails bool
		wantCleanups int
		wantRestored bool
	}{
		{name: "missing", wantCleanups: 1, wantRestored: true},
		{name: "missing and not restorable", cleanupFails: true, wantCleanups: cleanupAttempts},
		// Cleanup would retire the backup of an unconfirmed version.
		{name: "present", present: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "meshgo")
			writeExecutable := func() error { return os.WriteFile(path, []byte("binary"), 0o600) }

			if tc.present {
				if err := writeExecutable(); err != nil {
					t.Fatalf("write executable: %v", err)
				}
			}

			synctest.Test(t, func(t *testing.T) {
				guard := testInstallGuard(func(context.Context, func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
					return fyneupdate.Applied{Path: path}, errInstall
				})

				var cleanups int

				guard.cleanup = func(ctx context.Context) error {
					cleanups++

					if ctx.Err() != nil {
						t.Error("cleanup must not be canceled with the update")
					}

					if tc.cleanupFails {
						return errors.New("locked")
					}

					return writeExecutable()
				}

				ctx, cancel := context.WithCancel(context.Background())
				cancel()

				applied, err := guard.Apply(ctx, updates.Result{}, nil)
				if !errors.Is(err, errInstall) {
					t.Fatalf("Apply error = %v, want the installation failure", err)
				}

				if cleanups != tc.wantCleanups {
					t.Fatalf("cleanups = %d, want %d", cleanups, tc.wantCleanups)
				}

				var updateErr *fyneupdate.Error

				restored := errors.As(err, &updateErr) && updateErr.Retryable && applied.Path == ""
				if restored != tc.wantRestored {
					t.Fatalf("Apply = %+v, %v; want restored = %v", applied, err, tc.wantRestored)
				}
			})
		})
	}
}

func TestInstallGuardNil(t *testing.T) {
	var guard *installGuard

	if guard.installing() {
		t.Fatal("no updater, nothing can be installing")
	}

	guard.shutdown()
}

func TestLogUpdateOutcome(t *testing.T) {
	applied := fyneupdate.Applied{Version: "2.0.0", Path: "/opt/app", Backup: "/opt/app.old"}

	tests := []struct {
		name    string
		applied fyneupdate.Applied
		err     error
		want    []string
	}{
		{
			name: "installed", applied: applied,
			want: []string{"level=INFO", "update installed", "version=2.0.0", "path=/opt/app", "backup=/opt/app.old"},
		},
		{
			name: "failed", applied: applied, err: errors.New("boom"),
			want: []string{"level=WARN", "self-update failed", "error=boom", "path=/opt/app", "backup=/opt/app.old"},
		},
		// With paths set the executable may have changed, canceled or not.
		{
			name: "canceled after a change", applied: applied, err: context.Canceled,
			want: []string{"level=WARN", "self-update failed", "path=/opt/app"},
		},
		{
			name: "canceled", err: &fyneupdate.Error{Summary: "Update canceled", Err: context.Canceled},
			want: []string{"level=INFO", "self-update canceled"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer

			logUpdateOutcome(slog.New(slog.NewTextHandler(&buf, nil)), tc.applied, tc.err)

			for _, want := range tc.want {
				if !strings.Contains(buf.String(), want) {
					t.Fatalf("log = %q, want %q", buf.String(), want)
				}
			}
		})
	}
}

func TestRetryCleanup(t *testing.T) {
	errBusy := errors.New("busy")

	tests := []struct {
		name      string
		failures  int
		wantCalls int
		wantErr   error
	}{
		{name: "succeeds at once", failures: 0, wantCalls: 1},
		{name: "succeeds after retries", failures: 2, wantCalls: 3},
		{name: "gives up", failures: 10, wantCalls: 3, wantErr: errBusy},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls int

				err := retryCleanup(context.Background(), func(context.Context) error {
					calls++
					if calls <= tc.failures {
						return errBusy
					}

					return nil
				}, 3, time.Second)

				if calls != tc.wantCalls {
					t.Fatalf("calls = %d, want %d", calls, tc.wantCalls)
				}

				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			})
		})
	}
}

func TestRetryCleanupStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	var calls int

	err := retryCleanup(ctx, func(context.Context) error {
		calls++

		cancel()

		return errors.New("busy")
	}, 3, time.Hour)

	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
}

func TestCleanUpThen(t *testing.T) {
	tests := []struct {
		name      string
		failures  int
		cancel    bool
		wantCalls int
		wantThen  bool
		wantWarn  bool
	}{
		{name: "cleanup succeeded", wantCalls: 1, wantThen: true},
		{name: "cleanup succeeded late", failures: 2, wantCalls: 3, wantThen: true},
		// A leftover backup must not stop update checks for good.
		{name: "cleanup failed", failures: 100, wantCalls: cleanupAttempts, wantThen: true, wantWarn: true},
		{name: "ended during cleanup", cancel: true, wantCalls: 1},
		{name: "ended while cleanup was failing", failures: 100, cancel: true, wantCalls: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				var (
					buf    bytes.Buffer
					calls  int
					thened bool
				)

				cleanUpThen(ctx, slog.New(slog.NewTextHandler(&buf, nil)), func(context.Context) error {
					if thened {
						t.Error("then ran before cleanup was over")
					}

					calls++

					if tc.cancel {
						cancel()
					}

					if calls <= tc.failures {
						return errors.New("locked")
					}

					return nil
				}, func() { thened = true })

				if calls != tc.wantCalls {
					t.Fatalf("calls = %d, want %d", calls, tc.wantCalls)
				}

				if thened != tc.wantThen {
					t.Fatalf("then ran = %v, want %v", thened, tc.wantThen)
				}

				if got := strings.Contains(buf.String(), "level=WARN"); got != tc.wantWarn {
					t.Fatalf("warned = %v, want %v; log = %q", got, tc.wantWarn, buf.String())
				}
			})
		})
	}
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
