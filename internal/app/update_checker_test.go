package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/bus"
)

type stubUpdateSource func(ctx context.Context, opts updates.FetchOptions) (updates.Feed, error)

func (s stubUpdateSource) Fetch(ctx context.Context, opts updates.FetchOptions) (updates.Feed, error) {
	return s(ctx, opts)
}

func newerReleaseFeed() updates.Feed {
	return updates.Feed{Releases: []updates.Release{{Version: "0.7.0"}}}
}

// startTestUpdateChecker must be called inside a synctest bubble, which also
// fails the test if the checker leaves goroutines behind.
func startTestUpdateChecker(t *testing.T, dep UpdateCheckerDependencies) (bus.Subscription, context.CancelFunc) {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	sub := messageBus.Subscribe(bus.TopicUpdateSnapshot)
	dep.MessageBus = messageBus
	dep.Logger = logger

	checker, err := NewUpdateChecker(dep)
	if err != nil {
		t.Fatalf("NewUpdateChecker() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		synctest.Wait()
		messageBus.Close()
	})
	checker.Start(ctx)
	checker.Start(ctx)
	synctest.Wait()

	return sub, cancel
}

func receiveUpdateResult(t *testing.T, sub bus.Subscription) updates.Result {
	t.Helper()

	select {
	case raw := <-sub:
		result, ok := raw.(updates.Result)
		if !ok {
			t.Fatalf("expected updates.Result payload, got %T", raw)
		}

		return result
	default:
		t.Fatalf("expected update result to be published to bus")

		return updates.Result{}
	}
}

func assertNoUpdateResult(t *testing.T, sub bus.Subscription) {
	t.Helper()

	select {
	case raw := <-sub:
		t.Fatalf("expected nothing to be published, got %#v", raw)
	default:
	}
}

func TestUpdateCheckerPublishesResultToBus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		var fetchOpts updates.FetchOptions
		var timeout time.Duration
		sub, _ := startTestUpdateChecker(t, UpdateCheckerDependencies{
			CurrentVersion: "0.6.0",
			Source: stubUpdateSource(func(ctx context.Context, opts updates.FetchOptions) (updates.Feed, error) {
				if calls.Add(1) == 1 {
					fetchOpts = opts
					if deadline, ok := ctx.Deadline(); ok {
						timeout = time.Until(deadline)
					}
				}

				return newerReleaseFeed(), nil
			}),
		})

		result := receiveUpdateResult(t, sub)
		if result.CurrentVersion != "0.6.0" {
			t.Fatalf("unexpected current version: %q", result.CurrentVersion)
		}
		if result.Latest == nil || result.Latest.Version != "0.7.0" {
			t.Fatalf("unexpected latest release: %#v", result.Latest)
		}
		if result.Status != updates.StatusUpdateAvailable {
			t.Fatalf("expected update available, got %s", result.Status)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected one check after repeated Start, got %d", calls.Load())
		}
		if fetchOpts != (updates.FetchOptions{Limit: 5}) {
			t.Fatalf("unexpected fetch options: %#v", fetchOpts)
		}
		if timeout != 15*time.Second {
			t.Fatalf("unexpected check timeout: %s", timeout)
		}

		time.Sleep(12*time.Hour - time.Second)
		synctest.Wait()
		assertNoUpdateResult(t, sub)
		time.Sleep(time.Second)
		synctest.Wait()
		receiveUpdateResult(t, sub)
	})
}

func TestUpdateCheckerRecoversAfterFailedCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		sub, _ := startTestUpdateChecker(t, UpdateCheckerDependencies{
			CurrentVersion: "0.6.0",
			Interval:       time.Hour,
			Source: stubUpdateSource(func(context.Context, updates.FetchOptions) (updates.Feed, error) {
				if calls.Add(1) == 2 {
					return newerReleaseFeed(), nil
				}

				return updates.Feed{}, errors.New("boom")
			}),
		})
		assertNoUpdateResult(t, sub)

		time.Sleep(time.Hour)
		synctest.Wait()
		if result := receiveUpdateResult(t, sub); result.Latest.Version != "0.7.0" {
			t.Fatalf("unexpected latest version after recovery: %q", result.Latest.Version)
		}

		// A later failure must not repeat the last successful result.
		time.Sleep(time.Hour)
		synctest.Wait()
		if calls.Load() != 3 {
			t.Fatalf("expected three checks, got %d", calls.Load())
		}
		assertNoUpdateResult(t, sub)
	})
}

func TestUpdateCheckerSkipsResultWithoutRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sub, _ := startTestUpdateChecker(t, UpdateCheckerDependencies{
			CurrentVersion: "0.6.0",
			Source: stubUpdateSource(func(context.Context, updates.FetchOptions) (updates.Feed, error) {
				return updates.Feed{}, nil
			}),
		})
		assertNoUpdateResult(t, sub)
	})
}

func TestUpdateCheckerSkipsDevBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		sub, _ := startTestUpdateChecker(t, UpdateCheckerDependencies{
			CurrentVersion: DevBuildVersion,
			Source: stubUpdateSource(func(context.Context, updates.FetchOptions) (updates.Feed, error) {
				calls.Add(1)

				return newerReleaseFeed(), nil
			}),
		})
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if calls.Load() != 0 {
			t.Fatalf("expected no checks in dev build, got %d", calls.Load())
		}
		assertNoUpdateResult(t, sub)
	})
}

func TestUpdateCheckerStopsWithContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		sub, cancel := startTestUpdateChecker(t, UpdateCheckerDependencies{
			CurrentVersion: "0.6.0",
			Interval:       time.Hour,
			Source: stubUpdateSource(func(context.Context, updates.FetchOptions) (updates.Feed, error) {
				calls.Add(1)

				return newerReleaseFeed(), nil
			}),
		})
		receiveUpdateResult(t, sub)

		cancel()
		time.Sleep(3 * time.Hour)
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatalf("expected no checks after stop, got %d", calls.Load())
		}
		assertNoUpdateResult(t, sub)
	})
}

func TestUpdateCheckerDoesNotPublishAfterContextEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sub, cancel := startTestUpdateChecker(t, UpdateCheckerDependencies{
			CurrentVersion: "0.6.0",
			Source: stubUpdateSource(func(ctx context.Context, _ updates.FetchOptions) (updates.Feed, error) {
				<-ctx.Done()

				return newerReleaseFeed(), nil
			}),
		})

		cancel()
		synctest.Wait()
		assertNoUpdateResult(t, sub)
	})
}

func TestNewUpdateCheckerDefaultSource(t *testing.T) {
	if _, err := NewUpdateChecker(UpdateCheckerDependencies{CurrentVersion: "0.6.0"}); err != nil {
		t.Fatalf("NewUpdateChecker() error = %v", err)
	}
}

func TestUpdateCheckerNilStart(t *testing.T) {
	var checker *UpdateChecker
	checker.Start(context.Background())
}
