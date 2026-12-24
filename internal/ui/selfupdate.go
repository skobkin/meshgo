package ui

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	updates "github.com/skobkin/go4updates"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
)

const (
	// cleanupAttempts and cleanupRetryDelay cover a just-restarted
	// application: the previous process may still be exiting while the
	// backup of the replaced executable is being retired.
	cleanupAttempts   = 5
	cleanupRetryDelay = 2 * time.Second
)

// selfUpdateSetup is what the application needs to offer self-update.
type selfUpdateSetup struct {
	selfUpdate fyneupdate.SelfUpdate
	// guard is nil when nothing can be updated.
	guard *installGuard
	// cleanup retires the version replaced by an earlier update.
	cleanup func(context.Context) error
}

// setupSelfUpdate builds the self-update wiring of this build. executable is
// the path resolved at startup; empty lets the library resolve it. Failures
// leave the update action disabled and never stop startup.
func setupSelfUpdate(executable string, logger *slog.Logger) selfUpdateSetup {
	selfUpdate, cleanup, err := newSelfUpdate(executable)
	if err != nil {
		logger.Warn("set up self-update", "path", executable, "error", err)
	}

	setup := selfUpdateSetup{selfUpdate: selfUpdate, cleanup: cleanup}

	if selfUpdate.Updater != nil {
		setup.guard = &installGuard{Updater: selfUpdate.Updater, cleanup: cleanup, logger: logger}
		setup.selfUpdate.Updater = setup.guard
	}

	return setup
}

// installGuard lets one update run at a time, as several update dialogs
// can be open, offers nothing more once one is installed, and keeps the
// application from exiting halfway through replacing its executable.
type installGuard struct {
	fyneupdate.Updater

	// cleanup restores the previous version if a failed Apply left the
	// executable missing.
	cleanup func(context.Context) error
	logger  *slog.Logger

	replacing atomic.Bool
	installed atomic.Bool

	mu sync.Mutex
	// cancel stops the running Apply and done is closed once it returns;
	// both are nil while none runs.
	cancel context.CancelFunc
	done   chan struct{}
	// closed is set once the application is shutting down.
	closed bool
}

// Check implements fyneupdate.Updater.
func (g *installGuard) Check(ctx context.Context, result updates.Result) (string, error) {
	if g.installed.Load() {
		// The library would only find the backup and advise recovery.
		return "", errUpdateInstalled()
	}

	return g.Updater.Check(ctx, result)
}

// Apply implements fyneupdate.Updater. It logs the outcome itself, because
// the log may be closed as soon as shutdown stops waiting for it.
func (g *installGuard) Apply(
	ctx context.Context, result updates.Result, onProgress func(fyneupdate.Progress),
) (fyneupdate.Applied, error) {
	ctx, finish, err := g.begin(ctx)
	if err != nil {
		// A canceled refusal means shutdown, when the log may be gone.
		if !errors.Is(err, context.Canceled) {
			logUpdateOutcome(g.logger, fyneupdate.Applied{}, err)
		}

		return fyneupdate.Applied{}, err
	}

	defer finish()

	applied, err := g.Updater.Apply(ctx, result, func(p fyneupdate.Progress) {
		if p.Stage == fyneupdate.StageInstalling {
			g.markInstalling()
		}

		if onProgress != nil {
			onProgress(p)
		}
	})
	// Success counts even if shutdown canceled the run meanwhile: the
	// executable has been replaced.
	if err == nil {
		g.installed.Store(true)
	}

	logUpdateOutcome(g.logger, applied, err)

	if err != nil && g.restoreMissing(ctx, applied.Path) {
		return fyneupdate.Applied{}, &fyneupdate.Error{
			Summary:   "The update could not be installed; the previous version was restored",
			Retryable: true,
			Err:       err,
		}
	}

	return applied, err
}

// restoreMissing puts the previous version back if a failed Apply left no
// executable at path, which can happen on Windows. The next start could not
// do it, as there would be nothing to start.
func (g *installGuard) restoreMissing(ctx context.Context, path string) bool {
	if path == "" {
		return false
	}

	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return false
	}

	// Has to run even if a shutdown canceled the update.
	err := retryCleanup(context.WithoutCancel(ctx), g.cleanup, cleanupAttempts, cleanupRetryDelay)
	if _, statErr := os.Lstat(path); statErr != nil {
		g.logger.Error("restore the previous version", "path", path, "error", errors.Join(err, statErr))

		return false
	}

	g.logger.Info("previous version restored", "path", path)

	return true
}

// installing reports whether the executable is being replaced.
func (g *installGuard) installing() bool {
	return g != nil && g.replacing.Load()
}

// shutdown cancels an update that is not installing yet, waits for the
// running one to return, and refuses later ones.
func (g *installGuard) shutdown() {
	if g == nil {
		return
	}

	g.mu.Lock()
	g.closed = true

	if g.cancel != nil && !g.replacing.Load() {
		g.cancel()
	}

	done := g.done
	g.mu.Unlock()

	if done != nil {
		<-done
	}
}

// begin claims the single Apply slot. The returned function releases it.
func (g *installGuard) begin(ctx context.Context) (context.Context, func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	switch {
	case g.closed:
		return nil, nil, context.Canceled
	case g.installed.Load():
		return nil, nil, errUpdateInstalled()
	case g.done != nil:
		return nil, nil, &fyneupdate.Error{
			Summary:   "Another update attempt is still running; try again in a moment",
			Retryable: true,
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	g.cancel, g.done = cancel, done

	return ctx, func() {
		cancel()

		g.mu.Lock()
		defer g.mu.Unlock()

		g.replacing.Store(false)

		g.cancel, g.done = nil, nil

		close(done)
	}, nil
}

// markInstalling records that the executable is about to be replaced.
// During a shutdown the run is already canceled, which the installer
// honors.
func (g *installGuard) markInstalling() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.closed {
		g.replacing.Store(true)
	}
}

func errUpdateInstalled() error {
	return &fyneupdate.Error{Summary: "An update is already installed; restart the application to use it"}
}

func logUpdateOutcome(logger *slog.Logger, applied fyneupdate.Applied, err error) {
	// A canceled run that may have changed the executable is still a
	// failure.
	if errors.Is(err, context.Canceled) && applied.Path == "" {
		logger.Info("self-update canceled")

		return
	}

	if err != nil {
		// The paths are set only when the executable may have changed.
		logger.Warn("self-update failed", "error", err, "path", applied.Path, "backup", applied.Backup)

		return
	}

	logger.Info("update installed", "version", applied.Version, "path", applied.Path, "backup", applied.Backup)
}

// cleanUpThen retires the version replaced by an earlier update and then
// calls then, unless ctx has ended. Cleanup retires whatever backup it
// finds, so nothing that can install an update may start before it is over.
func cleanUpThen(ctx context.Context, logger *slog.Logger, cleanup func(context.Context) error, then func()) {
	err := retryCleanup(ctx, cleanup, cleanupAttempts, cleanupRetryDelay)
	if ctx.Err() != nil {
		return
	}

	if err != nil {
		logger.Warn("clean up after an earlier update", "error", err)
	}

	then()
}

// retryCleanup runs cleanup until it succeeds, attempts run out, or ctx
// ends.
func retryCleanup(
	ctx context.Context, cleanup func(context.Context) error, attempts int, delay time.Duration,
) error {
	var err error

	for attempt := 1; ; attempt++ {
		if err = cleanup(ctx); err == nil || attempt >= attempts {
			return err
		}

		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(delay):
		}
	}
}
