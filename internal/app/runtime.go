package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/logging"
	"github.com/skobkin/meshgo/internal/mqttproxy"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/platform"
	"github.com/skobkin/meshgo/internal/projections"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// Runtime wires app services, persistence, transport, and UI-facing stores together.
type Runtime struct {
	mu sync.RWMutex
	// saveMu keeps the check, the clearing and the write of one save together.
	// It isn't mu, which a queued write may wait for.
	saveMu sync.Mutex

	Ctx    context.Context
	cancel context.CancelFunc

	Core         RuntimeCore
	Persistence  RuntimePersistence
	Domain       RuntimeDomain
	Connectivity RuntimeConnectivity

	// selectedRevision is the chat revision of the saved chat key. It is not
	// saved: revisions restart with the app, and the saved key is right for the
	// store as loaded.
	selectedRevision uint64

	connStatusMu    sync.RWMutex
	connStatus      busmsg.ConnectionStatus
	connStatusKnown bool
}

// RuntimeCore contains app-level configuration, paths, logging, and startup integrations.
type RuntimeCore struct {
	Paths            Paths
	Config           config.AppConfig
	LogManager       *logging.Manager
	AutostartManager platform.AutostartManager
	UpdateChecker    *UpdateChecker
}

// RuntimePersistence contains database handles, repositories, and write projection queue.
type RuntimePersistence struct {
	DB                  *sql.DB
	NodeCoreRepo        *persistence.NodeCoreRepo
	NodePositionRepo    *persistence.NodePositionRepo
	NodeTelemetryRepo   *persistence.NodeTelemetryRepo
	NodeIdentityHistory *persistence.NodeIdentityHistoryRepo
	ChatRepo            *persistence.ChatRepo
	MessageRepo         *persistence.MessageRepo
	ChannelRepo         *persistence.ChannelRepo
	TracerouteRepo      *persistence.TracerouteRepo
	WaypointRepo        *persistence.WaypointRepo
	NodeLinkRepo        *persistence.NodeLinkRepo
	WriterQueue         *persistence.WriterQueue
}

// RuntimeDomain contains in-memory stores and message bus projections used by the app/UI.
type RuntimeDomain struct {
	Bus           *bus.PubSubBus
	NodeStore     *domain.NodeStore
	ChatStore     *domain.ChatStore
	WaypointStore *domain.WaypointStore
	NodeLinkStore *domain.NodeLinkStore
	NodeDiscovery *projections.NodeDiscoveryProjection
	NodeMetadata  *projections.NodeMetadataProjection
	Capabilities  *NodeCapabilitiesTracker
	LocalPosition *LocalPositionTracker
	Notices       *FirmwareNoticeCollector
}

// RuntimeConnectivity contains transport and radio services used for device communication.
type RuntimeConnectivity struct {
	ConnectionTransport *SwitchableTransport
	Radio               *radio.Service
	Traceroute          *TracerouteService
	Waypoints           *WaypointService
	Links               *NodeLinkService
	MQTTProxy           *mqttproxy.Service
}

func Initialize(parent context.Context) (*Runtime, error) {
	paths, err := ResolvePaths()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parent)
	rt := &Runtime{
		Ctx:    ctx,
		cancel: cancel,
		Core: RuntimeCore{
			Paths:            paths,
			Config:           cfg,
			AutostartManager: platform.NewAutostartManager(),
		},
	}

	logMgr := logging.NewManager()
	if err := configureStartupLogging(logMgr, cfg.Logging, paths.LogFile); err != nil {
		_ = logMgr.Close()
		cancel()

		return nil, fmt.Errorf("configure logging: %w", err)
	}
	rt.Core.LogManager = logMgr
	slog.Info("starting meshgo runtime", "version", BuildVersion(), "build_date", BuildDateYMD())
	if err := rt.syncAutostart(cfg, "startup"); err != nil {
		slog.Warn("sync autostart on startup", "error", err)
	}

	db, err := persistence.Open(ctx, paths.DBFile)
	if err != nil {
		_ = rt.Close()

		return nil, err
	}
	rt.Persistence.DB = db

	rt.Persistence.NodeCoreRepo = persistence.NewNodeCoreRepo(db)
	rt.Persistence.NodePositionRepo = persistence.NewNodePositionRepo(db)
	rt.Persistence.NodeTelemetryRepo = persistence.NewNodeTelemetryRepo(db)
	rt.Persistence.NodeIdentityHistory = persistence.NewNodeIdentityHistoryRepo(db)
	rt.Persistence.ChatRepo = persistence.NewChatRepo(db)
	rt.Persistence.MessageRepo = persistence.NewMessageRepo(db)
	rt.Persistence.ChannelRepo = persistence.NewChannelRepo(db)
	rt.Persistence.TracerouteRepo = persistence.NewTracerouteRepo(db)
	rt.Persistence.WaypointRepo = persistence.NewWaypointRepo(db)
	rt.Persistence.NodeLinkRepo = persistence.NewNodeLinkRepo(db)

	nodeStore := domain.NewNodeStore()
	chatStore := domain.NewChatStore()
	if err := domain.LoadStoresFromRepositories(
		ctx,
		nodeStore,
		chatStore,
		rt.Persistence.NodeCoreRepo,
		rt.Persistence.NodePositionRepo,
		rt.Persistence.NodeTelemetryRepo,
		rt.Persistence.ChatRepo,
		rt.Persistence.MessageRepo,
	); err != nil {
		_ = rt.Close()

		return nil, err
	}
	rt.Domain.NodeStore = nodeStore
	rt.Domain.ChatStore = chatStore
	rt.Domain.WaypointStore = domain.NewWaypointStore()
	if err := LoadWaypoints(ctx, rt.Domain.WaypointStore, rt.Persistence.WaypointRepo); err != nil {
		_ = rt.Close()

		return nil, err
	}

	rt.Domain.NodeLinkStore = domain.NewNodeLinkStore()
	if err := LoadNodeLinks(ctx, rt.Domain.NodeLinkStore, rt.Persistence.NodeLinkRepo); err != nil {
		_ = rt.Close()

		return nil, err
	}

	b := bus.New(logMgr.Logger("bus"))
	rt.Domain.Bus = b
	connSub := b.Subscribe(bus.TopicConnStatus)
	go rt.captureConnStatus(ctx, connSub)
	nodeStore.Start(ctx, b)
	chatStore.Start(ctx, b)
	nodeDiscovery := projections.NewNodeDiscoveryProjection(nodeStore, logMgr.Logger("node_discovery"))
	nodeDiscovery.Start(ctx, b)
	rt.Domain.NodeDiscovery = nodeDiscovery
	nodeMetadata := projections.NewNodeMetadataProjection()
	nodeMetadata.Start(ctx, b)
	rt.Domain.NodeMetadata = nodeMetadata
	rt.Domain.Capabilities = NewNodeCapabilitiesTracker()
	rt.Domain.Capabilities.Start(ctx, b)
	rt.Domain.LocalPosition = NewLocalPositionTracker()
	rt.Domain.LocalPosition.Start(ctx, b)
	rt.Domain.Notices = NewFirmwareNoticeCollector()
	rt.Domain.Notices.Start(ctx, b)

	writerQueue := persistence.NewWriterQueue(logMgr.Logger("persistence"), 512)
	writerQueue.Start(ctx)
	rt.Persistence.WriterQueue = writerQueue
	projections.StartPersistenceProjection(
		ctx,
		b,
		writerQueue,
		rt.Persistence.NodeCoreRepo,
		rt.Persistence.NodePositionRepo,
		rt.Persistence.NodeTelemetryRepo,
		newHistoryLimitsProvider(rt.CurrentConfig),
		rt.Persistence.ChatRepo,
		rt.Persistence.MessageRepo,
		chatStore,
		rt.Persistence.TracerouteRepo,
	)

	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		_ = rt.Close()

		return nil, fmt.Errorf("initialize meshtastic codec: %w", err)
	}

	connTransport, err := NewConnectionTransport(cfg.Connection)
	if err != nil {
		_ = rt.Close()

		return nil, fmt.Errorf("initialize transport: %w", err)
	}
	rt.Connectivity.ConnectionTransport = connTransport

	channelSync := NewChannelSync(logMgr.Logger("channels"), writerQueue, rt.Persistence.ChannelRepo, chatStore)
	channelSync.FollowSelection(rt)
	rt.Connectivity.Radio = radio.NewService(
		logMgr.Logger("radio"), b, rt.Connectivity.ConnectionTransport, codec, radio.WithChannelSync(channelSync),
	)
	// Before the radio, so that it doesn't miss what the node asks for.
	rt.Connectivity.MQTTProxy = mqttproxy.NewService(logMgr.Logger("mqtt_proxy"), rt.Connectivity.Radio, cfg.MQTT.AllowProxy)
	rt.Connectivity.MQTTProxy.Start(ctx, b)
	rt.Connectivity.Waypoints = NewWaypointService(
		logMgr.Logger("waypoints"), b, rt.Domain.WaypointStore, rt.Persistence.WaypointRepo, writerQueue, chatStore,
		rt.Connectivity.Radio,
	)
	rt.Connectivity.Waypoints.Start(ctx)
	rt.Connectivity.Links = NewNodeLinkService(
		logMgr.Logger("node_links"), b, rt.Domain.NodeLinkStore, rt.Persistence.NodeLinkRepo, writerQueue,
	)
	rt.Connectivity.Links.Start(ctx)
	rt.Connectivity.Radio.Start(ctx)
	rt.Connectivity.Traceroute = NewTracerouteService(
		b,
		rt.Connectivity.Radio,
		rt.Domain.NodeStore,
		rt.CurrentConnStatus,
		logMgr.Logger("traceroute"),
		DefaultTracerouteRequestTimeout,
	)
	rt.Connectivity.Traceroute.Start(ctx)

	updatesLogger := logMgr.Logger("updates")
	updateChecker, err := NewUpdateChecker(UpdateCheckerDependencies{
		CurrentVersion: BuildVersion(),
		MessageBus:     b,
		Logger:         updatesLogger,
	})
	if err != nil {
		updatesLogger.Warn("initialize update checker", "error", err)
	}
	rt.Core.UpdateChecker = updateChecker

	return rt, nil
}

// configureStartupLogging is Configure for the start of the app, which a log
// file that can't be opened must not stop. It then logs to stdout only.
func configureStartupLogging(logMgr *logging.Manager, cfg config.LoggingConfig, path string) error {
	fileErr := logMgr.Configure(cfg, path)
	if fileErr == nil {
		return nil
	}
	cfg.LogToFile = false
	if err := logMgr.Configure(cfg, path); err != nil {
		return err
	}
	slog.Warn("configure logging on startup, logging to stdout only", "log_file", path, "error", fileErr)

	return nil
}

func (r *Runtime) captureConnStatus(ctx context.Context, sub bus.Subscription) {
	for {
		select {
		case <-ctx.Done():
			return
		case raw, ok := <-sub:
			if !ok {
				return
			}
			status, ok := raw.(busmsg.ConnectionStatus)
			if !ok {
				continue
			}
			r.setConnStatus(status)
		}
	}
}

func (r *Runtime) setConnStatus(status busmsg.ConnectionStatus) {
	r.connStatusMu.Lock()
	r.connStatus = status
	r.connStatusKnown = true
	r.connStatusMu.Unlock()
}

func (r *Runtime) CurrentConnStatus() (busmsg.ConnectionStatus, bool) {
	r.connStatusMu.RLock()
	status := r.connStatus
	known := r.connStatusKnown
	r.connStatusMu.RUnlock()

	return status, known
}

func (r *Runtime) StartUpdateChecker() {
	if r == nil || r.Core.UpdateChecker == nil || r.Ctx == nil {
		return
	}

	r.Core.UpdateChecker.Start(r.Ctx)
}

func (r *Runtime) CurrentConfig() config.AppConfig {
	if r == nil {
		return config.Default()
	}

	r.mu.RLock()
	cfg := r.Core.Config
	r.mu.RUnlock()
	cfg.FillMissingDefaults()

	return cfg
}

// LoggingWarning signals that the config was saved and applied, but not the
// logging settings.
type LoggingWarning struct {
	Err error
}

func (w *LoggingWarning) Error() string {
	return "logging settings not applied: " + w.Err.Error()
}

func (w *LoggingWarning) Unwrap() error {
	return w.Err
}

func (r *Runtime) SaveAndApplyConfig(cfg config.AppConfig) (err error) {
	cfg.FillMissingDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}

	r.saveMu.Lock()
	defer r.saveMu.Unlock()

	r.mu.RLock()
	prevConnection := r.Core.Config.Connection
	r.mu.RUnlock()
	// Without an address yet, everything else can still be saved.
	if missing := cfg.Connection.MissingTarget(); missing != nil && prevConnection.MissingTarget() == nil {
		return missing
	}
	// The data of one node doesn't belong to the next. It is cleared before the
	// config is written, so that a failure changes nothing.
	transportChanged := cfg.Connection.Transport != prevConnection.Transport
	if transportChanged {
		if err := r.clearDatabaseTables(); err != nil {
			return err
		}
	}

	r.mu.Lock()
	// Read only now, as they are remembered while the database is cleared.
	cfg.UI.LastSelectedChat = r.Core.Config.UI.LastSelectedChat
	cfg.UI.MapViewport = r.Core.Config.UI.MapViewport
	cfg.UI.MapLayers = r.Core.Config.UI.MapLayers
	if err := config.Save(r.Core.Paths.ConfigFile, cfg); err != nil {
		r.mu.Unlock()
		if transportChanged {
			// The connection stays, and so has to load what was cleared.
			r.reloadAfterClear()

			return fmt.Errorf("the local history was cleared, but the settings were not saved: %w", err)
		}

		return err
	}
	r.Core.Config = cfg
	if r.Connectivity.MQTTProxy != nil {
		r.Connectivity.MQTTProxy.SetAllowed(cfg.MQTT.AllowProxy)
	}
	r.mu.Unlock()

	// A log file which can't be opened must not keep the connection from being
	// applied, so this is reported at the end.
	if logErr := r.Core.LogManager.Configure(cfg.Logging, r.Core.Paths.LogFile); logErr != nil {
		slog.Warn("configure logging after save", "log_file", r.Core.Paths.LogFile, "error", logErr)
		defer func() {
			err = errors.Join(&LoggingWarning{Err: logErr}, err)
		}()
	}

	connectionChanged := cfg.Connection != prevConnection
	if connectionChanged && r.Connectivity.ConnectionTransport != nil {
		if err := r.Connectivity.ConnectionTransport.Apply(cfg.Connection); err != nil {
			return err
		}
	} else if !connectionChanged {
		slog.Debug("transport apply skipped: connection config unchanged")
	}
	if transportChanged {
		// The old connection delivered until it was replaced, and what came since
		// the first clear would show up with the new node. The settings are applied
		// by now, so a failure is only logged.
		if err := r.clearDatabaseTables(); err != nil {
			slog.Warn("clear data of the previous connection", "from", prevConnection.Transport,
				"to", cfg.Connection.Transport, "error", err)
		}
		r.resetInMemoryStores()
		slog.Info(
			"cleared in-memory stores after transport switch",
			"from", prevConnection.Transport,
			"to", cfg.Connection.Transport,
		)
	}
	// After the reset, which would otherwise wipe what the new connection has loaded.
	if connectionChanged && r.Connectivity.ConnectionTransport != nil && r.Connectivity.Radio != nil {
		// The radio may have connected on its own by now, and then the reset has
		// wiped what the new node sent. A connection which is still to be made
		// makes its own request and drops this one.
		if transportChanged {
			r.Connectivity.Radio.RequestFullConfig()
		}
		r.Connectivity.Radio.RetryNow()
	}
	if err := r.syncAutostart(cfg, "settings_save"); err != nil {
		var devWarning *AutostartDevBuildSkipWarning
		if errors.As(err, &devWarning) {
			slog.Info("autostart sync skipped after save in dev build", "enabled", devWarning.Enabled)

			return devWarning
		}
		slog.Warn("sync autostart after save", "error", err)

		return &AutostartSyncWarning{Err: err}
	}

	return nil
}

// RetryConnection connects again at the user's request, also after
// DisconnectNode. Unlike an automatic attempt, it may ask for a Bluetooth PIN.
func (r *Runtime) RetryConnection() {
	if r.Connectivity.ConnectionTransport == nil || r.Connectivity.Radio == nil {
		return
	}
	// The radio calls it when it can't be used up by an earlier attempt which is
	// still being canceled.
	r.Connectivity.Radio.Connect(r.Connectivity.ConnectionTransport.AllowPairing)
}

// DisconnectNode ends the connection to the node and keeps it that way until
// RetryConnection or the next start. It doesn't wait for the connection to close.
func (r *Runtime) DisconnectNode() {
	if r.Connectivity.Radio == nil {
		return
	}
	slog.Info("node disconnect requested", "trigger", "user_action")
	r.Connectivity.Radio.Disconnect()
}

// SelectedChat is the saved chat and the revision its key belongs to.
func (r *Runtime) SelectedChat() (string, uint64) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.Core.Config.UI.LastSelectedChat, r.selectedRevision
}

// RememberSelectedChat saves the chat which the user picked on a screen showing
// the given chat revision.
func (r *Runtime) RememberSelectedChat(chatKey string, revision uint64) {
	normalized := strings.TrimSpace(chatKey)

	r.mu.Lock()
	defer r.mu.Unlock()

	// The screen may be behind the store. No later sync has to happen, so the key
	// is brought up to date here. The revision can't grow while the lock is held.
	if store := r.Domain.ChatStore; store != nil && normalized != "" {
		normalized, _ = store.ResolveChatKey(normalized, revision)
		revision = store.Revision()
	}
	if r.Core.Config.UI.LastSelectedChat == normalized {
		r.selectedRevision = revision

		return
	}
	cfg := r.Core.Config
	cfg.UI.LastSelectedChat = normalized
	if err := config.Save(r.Core.Paths.ConfigFile, cfg); err != nil {
		slog.Warn("save selected chat", "error", err)

		return
	}
	r.Core.Config = cfg
	r.selectedRevision = revision
}

func (r *Runtime) RememberMapViewport(zoom int, latitude, longitude float64) {
	next := config.MapViewportConfig{
		Set:       true,
		Zoom:      max(0, min(19, zoom)),
		Latitude:  latitude,
		Longitude: longitude,
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Core.Config.UI.MapViewport == next {
		return
	}
	cfg := r.Core.Config
	cfg.UI.MapViewport = next
	if err := config.Save(r.Core.Paths.ConfigFile, cfg); err != nil {
		slog.Warn("save map viewport", "error", err, "zoom", zoom, "lat", latitude, "lon", longitude)

		return
	}
	r.Core.Config = cfg
}

// RememberMapLayers saves the layers which the user picked on the map.
func (r *Runtime) RememberMapLayers(layers config.MapLayersConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Core.Config.UI.MapLayers == layers {
		return
	}
	cfg := r.Core.Config
	cfg.UI.MapLayers = layers
	if err := config.Save(r.Core.Paths.ConfigFile, cfg); err != nil {
		slog.Warn("save map layers", "error", err,
			"connections", layers.Connections, "waypoints", layers.Waypoints, "activity", layers.Activity)

		return
	}
	r.Core.Config = cfg
}

// DeleteChat removes a direct message chat or the history of a removed channel.
func (r *Runtime) DeleteChat(chatKey string) error {
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return fmt.Errorf("chat key is required")
	}
	if !domain.IsDMKey(chatKey) && !domain.IsRetiredKey(chatKey) {
		return fmt.Errorf("delete chat: chat %q cannot be deleted", chatKey)
	}
	if r.Persistence.DB == nil {
		return fmt.Errorf("database is not initialized")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tx, err := r.Persistence.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete chat transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE chat_key = ?`, chatKey); err != nil {
		return fmt.Errorf("delete chat messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM chats WHERE chat_key = ?`, chatKey); err != nil {
		return fmt.Errorf("delete chat metadata: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete chat: %w", err)
	}
	committed = true

	if r.Domain.ChatStore != nil {
		r.Domain.ChatStore.DeleteChat(chatKey)
	}
	if err := r.clearLastSelectedChat(chatKey); err != nil {
		return err
	}

	slog.Info("chat deleted", "trigger", "user_action", "chat_key", chatKey)

	return nil
}

// followSelectedChat runs apply, which moves chats and returns the new chat
// revision, and takes the selected chat along. Both happen under the config
// lock, so no other chat can be selected in between.
func (r *Runtime) followSelectedChat(apply func() uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	revision := apply()
	current := strings.TrimSpace(r.Core.Config.UI.LastSelectedChat)
	if current == "" {
		return nil
	}
	// Also without new moves: a removed channel without messages has no chat
	// which would move back when it returns.
	next, _ := r.Domain.ChatStore.ResolveChatKey(current, r.selectedRevision)
	r.selectedRevision = revision
	if next == current {
		return nil
	}

	r.Core.Config.UI.LastSelectedChat = next
	// Kept in memory even if this fails: the key has to match its revision, and
	// a later save writes it.
	if err := config.Save(r.Core.Paths.ConfigFile, r.Core.Config); err != nil {
		return fmt.Errorf("move selected chat from %q to %q: %w", current, next, err)
	}

	return nil
}

func (r *Runtime) clearLastSelectedChat(chatKey string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(r.Core.Config.UI.LastSelectedChat) != chatKey {
		return nil
	}

	cfg := r.Core.Config
	cfg.UI.LastSelectedChat = ""
	if err := config.Save(r.Core.Paths.ConfigFile, cfg); err != nil {
		return fmt.Errorf("clear last selected chat: %w", err)
	}
	r.Core.Config = cfg

	return nil
}

func (r *Runtime) ClearDatabase() error {
	if err := r.clearDatabaseTables(); err != nil {
		return err
	}
	r.reloadAfterClear()

	return nil
}

// clearDatabaseTables goes through the writer queue, so that writes queued before
// can't land after it. Don't call it with mu held, which those writes may need.
func (r *Runtime) clearDatabaseTables() error {
	if r.Persistence.DB == nil {
		return fmt.Errorf("database is not initialized")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clearTables := func(ctx context.Context) error {
		if err := persistence.ClearDatabase(ctx, r.Persistence.DB); err != nil {
			return err
		}
		// Here and not with the other stores: a waypoint which arrives meanwhile
		// would be written to the empty table and then dropped from memory.
		if r.Connectivity.Waypoints != nil {
			r.Connectivity.Waypoints.Reset()
		}
		// Also drops the links which are not written yet.
		if r.Connectivity.Links != nil {
			r.Connectivity.Links.Reset()
		}

		return nil
	}
	var err error
	if queue := r.Persistence.WriterQueue; queue != nil {
		err = queue.EnqueueAndWait(ctx, "clear_database", clearTables)
	} else {
		err = clearTables(ctx)
	}
	if err != nil {
		return fmt.Errorf("clear database: %w", err)
	}
	slog.Info("database tables cleared")

	return nil
}

// reloadAfterClear empties the stores and asks the connected node for everything
// again: channel chats and nodes come only with a download.
func (r *Runtime) reloadAfterClear() {
	r.resetInMemoryStores()
	slog.Info("in-memory stores cleared", "trigger", "database_clear")
	if r.Connectivity.Radio != nil {
		r.Connectivity.Radio.RequestFullConfig()
	}
}

func (r *Runtime) resetInMemoryStores() {
	if r.Domain.ChatStore != nil {
		r.Domain.ChatStore.Reset()
	}
	if r.Domain.NodeStore != nil {
		r.Domain.NodeStore.Reset()
	}
	if r.Domain.NodeDiscovery != nil {
		r.Domain.NodeDiscovery.ResetFromStore(r.Domain.NodeStore)
	}
}

func (r *Runtime) ClearCache() error {
	cacheDir := r.Core.Paths.CacheDir
	if cacheDir == "" {
		return fmt.Errorf("cache dir is not configured")
	}
	if err := validateCacheClearTarget(cacheDir); err != nil {
		return err
	}

	mapTilesDir := r.Core.Paths.MapTilesDir
	if mapTilesDir != "" && !isPathWithinDir(cacheDir, mapTilesDir) {
		return fmt.Errorf("map tiles cache dir %q is outside cache dir %q", mapTilesDir, cacheDir)
	}
	slog.Info("cache clear requested", "cache_dir", cacheDir)

	if err := clearDirectoryContents(cacheDir); err != nil {
		return fmt.Errorf("clear app cache dir %q contents: %w", cacheDir, err)
	}
	if err := os.MkdirAll(cacheDir, 0o750); err != nil {
		return fmt.Errorf("recreate app cache dir %q: %w", cacheDir, err)
	}
	if mapTilesDir != "" {
		if err := os.MkdirAll(mapTilesDir, 0o750); err != nil {
			return fmt.Errorf("recreate map tiles cache dir %q: %w", mapTilesDir, err)
		}
	}

	slog.Info("cache cleared", "cache_dir", cacheDir)

	return nil
}

func validateCacheClearTarget(target string) error {
	if !filepath.IsAbs(target) {
		return fmt.Errorf("cache dir %q must be absolute", target)
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		return fmt.Errorf("resolve user cache dir: %w", err)
	}
	expected := filepath.Join(cacheRoot, Name)
	cleanTarget := filepath.Clean(target)
	cleanExpected := filepath.Clean(expected)
	if cleanTarget != cleanExpected {
		return fmt.Errorf("cache dir %q is outside app cache dir %q", target, cleanExpected)
	}

	info, err := os.Lstat(cleanTarget)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("cache dir %q must not be a symlink", cleanTarget)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect cache dir %q: %w", cleanTarget, err)
	}

	return nil
}

func clearDirectoryContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}

	return nil
}

func isPathWithinDir(root, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}

	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func (r *Runtime) Close() error {
	// While the writer queue and the database are still there.
	if r.Connectivity.Links != nil {
		r.Connectivity.Links.Close()
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.Domain.Bus != nil {
		r.Domain.Bus.Close()
	}
	if r.Connectivity.ConnectionTransport != nil {
		_ = r.Connectivity.ConnectionTransport.Close()
	}
	if r.Persistence.DB != nil {
		_ = r.Persistence.DB.Close()
	}
	if r.Core.LogManager != nil {
		_ = r.Core.LogManager.Close()
	}

	return nil
}
