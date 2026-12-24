package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	updates "github.com/skobkin/go4updates"
	"github.com/skobkin/go4updates/source/forgejo"
	"github.com/skobkin/go4updates/watch"

	"github.com/skobkin/meshgo/internal/bus"
)

const (
	defaultUpdateCheckInterval  = 12 * time.Hour
	defaultUpdateRequestTimeout = 15 * time.Second
	updateServerURL             = "https://git.skobk.in"
	updateRepository            = "skobkin/meshgo"
	updateReleaseLimit          = 5
)

// UpdateCheckerDependencies describes external dependencies and options for UpdateChecker.
type UpdateCheckerDependencies struct {
	CurrentVersion string
	// Source overrides the application release feed.
	Source     updates.Source
	Interval   time.Duration
	MessageBus bus.MessageBus
	Logger     *slog.Logger
}

// UpdateChecker periodically checks releases and publishes updates.Result to the bus.
type UpdateChecker struct {
	currentVersion string
	interval       time.Duration
	watcher        *watch.Watcher
	messageBus     bus.MessageBus
	logger         *slog.Logger

	startOnce sync.Once
}

func NewUpdateChecker(dep UpdateCheckerDependencies) (*UpdateChecker, error) {
	source := dep.Source
	if source == nil {
		forgejoSource, err := forgejo.New(updateServerURL, updateRepository)
		if err != nil {
			return nil, fmt.Errorf("configure update source: %w", err)
		}
		source = forgejoSource
	}

	interval := dep.Interval
	if interval <= 0 {
		interval = defaultUpdateCheckInterval
	}

	logger := dep.Logger
	if logger == nil {
		logger = slog.Default()
	}

	currentVersion := strings.TrimSpace(dep.CurrentVersion)
	watcher := watch.New(nil, watch.Options{Interval: interval, Timeout: defaultUpdateRequestTimeout})
	if err := watcher.Add(updateRepository, updates.Target{
		CurrentVersion: currentVersion,
		Source:         source,
		Fetch:          updates.FetchOptions{Limit: updateReleaseLimit},
	}); err != nil {
		return nil, fmt.Errorf("register update target: %w", err)
	}

	return &UpdateChecker{
		currentVersion: currentVersion,
		interval:       interval,
		watcher:        watcher,
		messageBus:     dep.MessageBus,
		logger:         logger,
	}, nil
}

// Start begins periodic checks until ctx ends. It does not block.
func (c *UpdateChecker) Start(ctx context.Context) {
	if c == nil {
		return
	}

	c.startOnce.Do(func() {
		if c.currentVersion == DevBuildVersion {
			c.logger.Info("update checker disabled in dev build", "current_version", c.currentVersion)

			return
		}

		c.logger.Info("update checker started", "repository", updateRepository, "interval", c.interval.String(), "current_version", c.currentVersion)

		// Subscribe before running so that the first check is not missed.
		events, unsubscribe := c.watcher.Subscribe()
		go func() {
			defer unsubscribe()
			for event := range events {
				c.handleEvent(ctx, event)
			}
			c.logger.Info("update checker stopped")
		}()
		go func() {
			if err := c.watcher.Run(ctx); err != nil {
				c.logger.Warn("run update checker", "error", err)
			}
		}()
	})
}

func (c *UpdateChecker) handleEvent(ctx context.Context, event watch.Event) {
	// The bus is closed after ctx ends, and publishing to a closed bus blocks forever.
	if ctx.Err() != nil {
		return
	}
	if event.State.LastError != nil {
		c.logger.Warn("check for updates", "error", event.State.LastError)

		return
	}

	result := event.State.Result
	if result == nil || result.Latest == nil {
		c.logger.Debug("update check completed: no releases found")

		return
	}

	c.publishToBus(*result)
	c.logger.Info(
		"update check completed",
		"checked_at", result.CheckedAt.UTC().Format(time.RFC3339),
		"current_version", result.CurrentVersion,
		"latest_version", result.Latest.Version,
		"update_available", result.Status == updates.StatusUpdateAvailable,
		"release_count", len(result.Feed.Releases),
	)
}

func (c *UpdateChecker) publishToBus(result updates.Result) {
	if c.messageBus == nil {
		c.logger.Debug("update snapshot publish skipped: message bus is nil")

		return
	}
	c.messageBus.Publish(bus.TopicUpdateSnapshot, result)
	c.logger.Debug("published update snapshot to bus", "topic", bus.TopicUpdateSnapshot)
}
