package mapwidgets

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultTileURLTemplate = "https://tile.openstreetmap.org/%d/%d/%d.png"
	defaultTileUserAgent   = "meshgo"
	defaultTileDiskBytes   = int64(200 * 1024 * 1024)
	defaultTileMemoryCount = 256

	tileDiskWorkers    = 2
	tileNetworkWorkers = 6

	tileRequestTimeout = 15 * time.Second
	// A tile older than this is shown, and then asked for again.
	tileMaxAge = 7 * 24 * time.Hour

	// A failed tile is not requested again until the delay has passed.
	// The delay doubles with every failure in a row.
	tileRetryMinDelay = 5 * time.Second
	tileRetryMaxDelay = 2 * time.Minute
	// A server can't pause the downloads for longer than this.
	tileRetryAfterLimit = time.Hour

	// Without pings a connection which died with the network or during sleep is
	// reused for minutes, and no tile loads.
	tilePingTimeout = 5 * time.Second
	// A temporary file this old was left by a crash.
	tileTempMaxAge = time.Hour

	// Tiles are 256 px. Anything far bigger is not a tile and could eat the memory.
	tileMaxSide  = 1024
	tileMaxBytes = 4 * 1024 * 1024
)

// TileStoreOptions configure a TileStore. Zero values mean the defaults.
type TileStoreOptions struct {
	// CacheDir keeps tiles between runs. Empty means no disk cache.
	CacheDir       string
	MaxDiskBytes   int64
	MaxMemoryTiles int
	// URLTemplate takes zoom, x and y, in this order.
	URLTemplate string
	UserAgent   string
	// Transport nil means a copy of the default one which notices dead connections.
	Transport http.RoundTripper
	// OnChange is called from worker goroutines when a tile is ready, has failed
	// or is due for a retry. It must not call Close.
	OnChange func()
}

// TileStore loads map tiles from memory, disk and network in the background.
type TileStore struct {
	opts TileStoreOptions
	// ownTransport is set if the store made the transport itself.
	ownTransport *http.Transport
	logger       *slog.Logger
	wg           sync.WaitGroup
	ctx          context.Context
	cancel       context.CancelFunc

	// mu guards everything below. It is never held during disk or network access,
	// because the UI thread takes it on every frame.
	mu     sync.Mutex
	cond   *sync.Cond
	closed bool
	// epoch grows on every Reset, so that older work can tell its result is unwanted.
	epoch       uint64
	epochCtx    context.Context
	epochCancel context.CancelFunc

	wanted    []TileKey
	wantedSet map[TileKey]struct{}
	memory    map[TileKey]*list.Element
	recent    *list.List // of *memoryTile, the latest used first
	states    map[TileKey]*tileState

	// The server told us to stop: no request starts before pauseUntil. Reset
	// keeps all of this, or clearing the cache would be a way around it.
	pauseUntil time.Time
	pauseDelay time.Duration
	pauseCount uint64 // tells a new refusal from a late answer to an old request
	pauseTimer *time.Timer

	scanDue        bool
	firstScanAsked bool
	sizeKnown      bool
	diskBytes      int64
	// writtenSize counts the bytes added since the running scan began. The scan
	// may see these files too. Too high a total only causes another scan.
	writtenSize int64
	writeWarned bool
}

type memoryTile struct {
	key TileKey
	img *image.RGBA
}

// tileState is what the store knows about a tile besides its image.
type tileState struct {
	diskBusy, netBusy bool
	// diskDone says the disk has nothing more to give for a missing tile.
	diskDone bool
	// stale marks an old tile from disk which still has to be refreshed.
	stale bool

	delay   time.Duration
	retryAt time.Time
	timer   *time.Timer
}

type tileJob struct {
	key        TileKey
	epoch      uint64
	ctx        context.Context
	pauseCount uint64
}

// NewTileStore starts the workers. Close stops them.
func NewTileStore(opts TileStoreOptions) *TileStore {
	opts.CacheDir = strings.TrimSpace(opts.CacheDir)
	if opts.CacheDir != "" {
		opts.CacheDir = filepath.Clean(opts.CacheDir)
	}
	if opts.MaxDiskBytes <= 0 {
		opts.MaxDiskBytes = defaultTileDiskBytes
	}
	if opts.MaxMemoryTiles <= 0 {
		opts.MaxMemoryTiles = defaultTileMemoryCount
	}
	if opts.URLTemplate == "" {
		opts.URLTemplate = defaultTileURLTemplate
	}
	if opts.UserAgent == "" {
		opts.UserAgent = defaultTileUserAgent
	}
	var ownTransport *http.Transport
	if opts.Transport == nil {
		opts.Transport = http.DefaultTransport
		if transport, ok := http.DefaultTransport.(*http.Transport); ok {
			ownTransport = transport.Clone()
			ownTransport.HTTP2 = &http.HTTP2Config{SendPingTimeout: tilePingTimeout, PingTimeout: tilePingTimeout}
			opts.Transport = ownTransport
		}
	}

	s := &TileStore{
		opts:         opts,
		ownTransport: ownTransport,
		logger:       slog.With("component", "ui.map_tiles"),
		wantedSet:    make(map[TileKey]struct{}),
		memory:       make(map[TileKey]*list.Element),
		recent:       list.New(),
		states:       make(map[TileKey]*tileState),
	}
	s.cond = sync.NewCond(&s.mu)
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.epochCtx, s.epochCancel = context.WithCancel(s.ctx)
	s.logger.Debug("starting map tile store", "cache_dir", opts.CacheDir, "max_disk_bytes", opts.MaxDiskBytes)

	for range tileNetworkWorkers {
		s.startWorker(s.pickNetworkLocked, s.download)
	}
	if opts.CacheDir != "" {
		for range tileDiskWorkers {
			s.startWorker(s.pickDiskLocked, s.loadFromDisk)
		}
		s.startWorker(s.pickScanLocked, s.scanDisk)
	}

	return s
}

// SetWanted replaces the list of visible tiles, the most important first.
func (s *TileStore) SetWanted(keys []TileKey) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The same list arrives on most frames.
	if s.closed || slices.Equal(s.wanted, keys) {
		return
	}

	old := s.wanted
	s.wanted = make([]TileKey, 0, len(keys))
	clear(s.wantedSet)
	for _, key := range keys {
		if _, seen := s.wantedSet[key]; seen || !key.Valid() {
			continue
		}
		s.wantedSet[key] = struct{}{}
		s.wanted = append(s.wanted, key)
	}
	for _, key := range old {
		if _, ok := s.wantedSet[key]; !ok {
			s.pruneLocked(key)
		}
	}
	s.trimMemoryLocked()
	s.requestFirstScanLocked()
	s.cond.Broadcast()
}

// Image returns the tile if it is in memory, and nil otherwise.
func (s *TileStore) Image(key TileKey) *image.RGBA {
	s.mu.Lock()
	defer s.mu.Unlock()

	element, ok := s.memory[key]
	if !ok {
		return nil
	}
	s.recent.MoveToFront(element)

	return element.Value.(*memoryTile).img
}

// Progress counts the wanted tiles. Failed ones are missing and wait for a retry
// or for the end of a pause.
func (s *TileStore) Progress() (loaded, failed, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	paused := s.pausedLocked(now)
	for _, key := range s.wanted {
		if _, ok := s.memory[key]; ok {
			loaded++
		} else if state := s.states[key]; paused || state != nil && now.Before(state.retryAt) {
			failed++
		}
	}

	return loaded, failed, len(s.wanted)
}

// Reset forgets all loaded tiles and failures, and loads the wanted tiles again.
// Call it after the cache directory was cleared. A pause the server asked for stays.
func (s *TileStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}
	s.epoch++
	s.epochCancel()
	s.epochCtx, s.epochCancel = context.WithCancel(s.ctx)
	s.stopTimersLocked()
	clear(s.states)
	clear(s.memory)
	s.recent.Init()
	s.scanDue, s.firstScanAsked, s.sizeKnown, s.writeWarned = false, false, false, false
	s.diskBytes, s.writtenSize = 0, 0
	s.requestFirstScanLocked()
	s.cond.Broadcast()
}

// Close stops all work and waits for it to end.
func (s *TileStore) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.cancel()
		s.stopTimersLocked()
		s.stopPauseTimerLocked()
		s.cond.Broadcast()
	}
	s.mu.Unlock()

	s.wg.Wait()
	if s.ownTransport != nil {
		s.ownTransport.CloseIdleConnections()
	}
}

// startWorker runs jobs while pick finds them, and sleeps otherwise.
func (s *TileStore) startWorker(pick func() (tileJob, bool), run func(tileJob)) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()

		s.mu.Lock()
		defer s.mu.Unlock()

		for !s.closed {
			job, ok := pick()
			if !ok {
				s.cond.Wait()

				continue
			}
			s.mu.Unlock()
			run(job)
			s.mu.Lock()
		}
	}()
}

func (s *TileStore) notify() {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()

	if !closed && s.opts.OnChange != nil {
		s.opts.OnChange()
	}
}

func (s *TileStore) stateLocked(key TileKey) *tileState {
	state := s.states[key]
	if state == nil {
		state = &tileState{}
		s.states[key] = state
	}

	return state
}

// pruneLocked drops the state of a tile when there is nothing to remember.
func (s *TileStore) pruneLocked(key TileKey) {
	state := s.states[key]
	if state == nil || state.diskBusy || state.netBusy || state.delay > 0 {
		return
	}
	if _, ok := s.memory[key]; ok {
		return
	}
	delete(s.states, key)
}

func (s *TileStore) putLocked(key TileKey, img *image.RGBA) {
	if element, ok := s.memory[key]; ok {
		element.Value.(*memoryTile).img = img

		return
	}
	s.memory[key] = s.recent.PushFront(&memoryTile{key: key, img: img})
	s.trimMemoryLocked()
}

func (s *TileStore) trimMemoryLocked() {
	for element := s.recent.Back(); element != nil && len(s.memory) > s.opts.MaxMemoryTiles; {
		previous := element.Prev()
		key := element.Value.(*memoryTile).key
		if _, wanted := s.wantedSet[key]; !wanted {
			s.recent.Remove(element)
			delete(s.memory, key)
			if state := s.states[key]; state != nil {
				state.diskDone, state.stale = false, false
				s.pruneLocked(key)
			}
		}
		element = previous
	}
}

func (s *TileStore) pickDiskLocked() (tileJob, bool) {
	for _, key := range s.wanted {
		if _, ok := s.memory[key]; ok {
			continue
		}
		state := s.stateLocked(key)
		if state.diskBusy || state.diskDone {
			continue
		}
		state.diskBusy = true

		return tileJob{key: key, epoch: s.epoch, ctx: s.epochCtx}, true
	}

	return tileJob{}, false
}

// pickNetworkLocked prefers missing tiles to the refresh of old ones.
func (s *TileStore) pickNetworkLocked() (tileJob, bool) {
	now := time.Now()
	if s.pausedLocked(now) {
		return tileJob{}, false
	}
	var (
		old          TileKey
		haveOld      bool
		diskToSearch bool
	)
	for _, key := range s.wanted {
		state := s.states[key]
		if _, ok := s.memory[key]; ok {
			if !haveOld && state != nil && state.stale && !state.netBusy && !now.Before(state.retryAt) {
				old, haveOld = key, true
			}

			continue
		}
		if s.opts.CacheDir != "" && (state == nil || !state.diskDone) {
			diskToSearch = true

			continue
		}
		if state != nil && (state.netBusy || now.Before(state.retryAt)) {
			continue
		}

		return s.networkJobLocked(key), true
	}
	// The disk may still turn out to miss a tile, which then comes first.
	if haveOld && !diskToSearch {
		return s.networkJobLocked(old), true
	}

	return tileJob{}, false
}

func (s *TileStore) networkJobLocked(key TileKey) tileJob {
	s.stateLocked(key).netBusy = true

	return tileJob{key: key, epoch: s.epoch, ctx: s.epochCtx, pauseCount: s.pauseCount}
}

func (s *TileStore) loadFromDisk(job tileJob) {
	path := s.cachePath(s.tileURL(job.key))
	img, modTime, err := s.readTile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.logger.Debug("reading cached map tile failed", "cache_path", path, "error", err)
	}

	s.mu.Lock()
	if job.epoch != s.epoch {
		s.mu.Unlock()

		return
	}
	state := s.stateLocked(job.key)
	state.diskBusy, state.diskDone = false, true
	_, present := s.memory[job.key]
	if img != nil && !present {
		state.stale = time.Since(modTime) > tileMaxAge
		// A tile which is here needs no retry, unless it still has to be refreshed.
		if !state.stale {
			s.forgetFailureLocked(state)
		}
		s.putLocked(job.key, img)
	}
	if _, wanted := s.wantedSet[job.key]; !wanted {
		s.pruneLocked(job.key)
	}
	s.cond.Broadcast()
	s.mu.Unlock()

	if img != nil {
		s.notify()
	}
}

// readTile reads and decodes a cached tile. A broken file is removed.
func (s *TileStore) readTile(path string) (*image.RGBA, time.Time, error) {
	if !s.insideCache(path) {
		return nil, time.Time{}, fmt.Errorf("path %q is outside of the cache directory", path)
	}
	data, modTime, err := readCacheFile(path)
	if err != nil && !errors.Is(err, errTileTooLarge) {
		return nil, time.Time{}, err
	}
	var img *image.RGBA
	if err == nil {
		img, err = decodeTile(data)
	}
	if err != nil {
		if removeErr := os.Remove(path); removeErr != nil {
			s.logger.Debug("removing broken map tile failed", "cache_path", path, "error", removeErr)
		}

		return nil, time.Time{}, err
	}

	return img, modTime, nil
}

// readCacheFile closes the file before returning: Windows can't remove an open one.
func readCacheFile(path string) ([]byte, time.Time, error) {
	file, err := os.Open(path) // #nosec G304 -- the caller checks the path by insideCache.
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := readLimited(file)

	return data, info.ModTime(), err
}

// tileResponse is what the server said about a tile.
type tileResponse struct {
	data     []byte
	img      *image.RGBA
	notFound bool
	// refused means the server wants no requests at all for a while.
	refused    bool
	retryAfter time.Duration
}

func (s *TileStore) download(job tileJob) {
	rawURL := s.tileURL(job.key)
	response, err := s.fetch(job, rawURL)

	s.mu.Lock()
	// Before the epoch check: a refusal counts even if Reset came in between.
	if response.refused && !s.closed {
		s.pauseLocked(job, response.retryAfter)
	}
	if job.epoch != s.epoch || s.closed {
		s.mu.Unlock()

		return
	}
	s.mu.Unlock()

	// The file is written before the tile is announced, so that it is there for
	// anyone who reacts to the news.
	if err == nil && s.opts.CacheDir != "" {
		path := s.cachePath(rawURL)
		s.writeTile(path, response.data)
	}

	s.mu.Lock()
	// A retry timer started after Close would keep it waiting.
	if job.epoch != s.epoch || s.closed {
		s.mu.Unlock()

		return
	}
	state := s.stateLocked(job.key)
	state.netBusy = false
	var retryIn time.Duration
	if err != nil {
		s.delayRetryLocked(job.key, state, response.notFound)
		retryIn = max(time.Until(state.retryAt), time.Until(s.pauseUntil))
	} else {
		state.stale = false
		s.forgetFailureLocked(state)
		s.putLocked(job.key, response.img)
	}
	if _, wanted := s.wantedSet[job.key]; !wanted {
		s.pruneLocked(job.key)
	}
	s.cond.Broadcast()
	s.mu.Unlock()

	if err != nil {
		s.logger.Debug("loading map tile failed", "url", rawURL, "retry_in", retryIn, "error", err)
	}
	s.notify()
}

// pausedLocked also reads the wall clock, because the monotonic one stops while
// the computer sleeps. The monotonic check keeps the wake-up timer from being early.
func (s *TileStore) pausedLocked(now time.Time) bool {
	return now.Before(s.pauseUntil) && now.Round(0).Before(s.pauseUntil.Round(0))
}

// pauseLocked stops all downloads. Only the first refusal of a round lengthens
// the delay, not the other requests which were already running. A success does
// not shorten it, or a server which refuses most requests would be asked for ever.
func (s *TileStore) pauseLocked(job tileJob, retryAfter time.Duration) {
	now := time.Now()
	wait := retryAfter
	if job.pauseCount == s.pauseCount {
		s.pauseCount++
		if now.Round(0).Sub(s.pauseUntil.Round(0)) > tileRetryMaxDelay {
			s.pauseDelay = 0
		}
		s.pauseDelay = min(max(2*s.pauseDelay, tileRetryMinDelay), tileRetryMaxDelay)
		wait = max(wait, s.pauseDelay)
	}
	until := now.Add(wait)
	if s.pausedLocked(now) && !until.After(s.pauseUntil) {
		return
	}
	s.pauseUntil = until

	s.stopPauseTimerLocked()
	s.wg.Add(1)
	s.pauseTimer = time.AfterFunc(wait, func() {
		defer s.wg.Done()

		s.mu.Lock()
		s.cond.Broadcast()
		s.mu.Unlock()
		s.notify()
	})
}

func (s *TileStore) stopPauseTimerLocked() {
	if s.pauseTimer != nil && s.pauseTimer.Stop() {
		s.wg.Done()
	}
	s.pauseTimer = nil
}

func (s *TileStore) fetch(job tileJob, rawURL string) (tileResponse, error) {
	var result tileResponse

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return result, fmt.Errorf("parse URL: %w", err)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return result, fmt.Errorf("unsupported tile URL %q", rawURL)
	}

	ctx, cancel := context.WithTimeout(job.ctx, tileRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil) // #nosec G704 -- only http/https URLs with a host get here.
	if err != nil {
		return result, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", s.opts.UserAgent)

	resp, err := s.opts.Transport.RoundTrip(req)
	if err != nil {
		return result, fmt.Errorf("request tile: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusNotFound:
			result.notFound = true
		case http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusForbidden:
			result.refused = true
			result.retryAfter = retryAfter(resp.Header.Get("Retry-After"))
		}

		return result, fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	result.data, err = readLimited(resp.Body)
	if err != nil {
		return result, fmt.Errorf("read tile: %w", err)
	}
	result.img, err = decodeTile(result.data)

	return result, err
}

// retryAfter reads the header, which holds either seconds or a date.
func retryAfter(header string) time.Duration {
	if seconds, err := strconv.Atoi(header); err == nil {
		// Limited before the conversion, which could overflow.
		seconds = max(0, min(seconds, int(tileRetryAfterLimit/time.Second)))

		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(header); err == nil {
		return max(0, min(time.Until(date), tileRetryAfterLimit))
	}

	return 0
}

func (s *TileStore) delayRetryLocked(key TileKey, state *tileState, notFound bool) {
	state.delay = min(max(2*state.delay, tileRetryMinDelay), tileRetryMaxDelay)
	if notFound {
		state.delay = tileRetryMaxDelay
	}
	wait := state.delay
	state.retryAt = time.Now().Add(wait)

	s.stopTimerLocked(state)
	epoch := s.epoch
	s.wg.Add(1)
	state.timer = time.AfterFunc(wait, func() {
		defer s.wg.Done()

		s.mu.Lock()
		current := epoch == s.epoch
		s.cond.Broadcast()
		s.mu.Unlock()

		if current {
			s.logger.Debug("map tile retry is due", "zoom", key.Z, "x", key.X, "y", key.Y)
			s.notify()
		}
	})
}

func (s *TileStore) forgetFailureLocked(state *tileState) {
	s.stopTimerLocked(state)
	state.delay, state.retryAt = 0, time.Time{}
}

func (s *TileStore) stopTimerLocked(state *tileState) {
	// A stopped timer never runs its function, which would have called Done.
	if state.timer != nil && state.timer.Stop() {
		s.wg.Done()
	}
	state.timer = nil
}

func (s *TileStore) stopTimersLocked() {
	for _, state := range s.states {
		s.stopTimerLocked(state)
	}
}

func (s *TileStore) tileURL(key TileKey) string {
	return fmt.Sprintf(s.opts.URLTemplate, key.Z, key.X, key.Y)
}

// cachePath must not change, or the existing caches become useless.
func (s *TileStore) cachePath(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	hash := hex.EncodeToString(sum[:])

	return filepath.Join(s.opts.CacheDir, hash[:2], hash[2:4], hash+".tile")
}

func (s *TileStore) insideCache(path string) bool {
	if s.opts.CacheDir == "" {
		return false
	}
	rel, err := filepath.Rel(s.opts.CacheDir, filepath.Clean(path))

	return err == nil && filepath.IsLocal(rel)
}

// touch marks a cached tile as downloaded now.
func (s *TileStore) touch(path string) {
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		s.logger.Debug("updating cached map tile time failed", "cache_path", path, "error", err)
	}
}

func (s *TileStore) writeTile(path string, data []byte) {
	added, err := s.replaceFile(path, data)

	s.mu.Lock()
	// A full or read-only disk fails for every tile, one warning is enough.
	level := slog.LevelDebug
	if err != nil && !s.writeWarned {
		level, s.writeWarned = slog.LevelWarn, true
	}
	if err == nil {
		s.diskBytes += added
		s.writtenSize += added
		if s.sizeKnown && s.diskBytes > s.opts.MaxDiskBytes {
			s.scanDue = true
			s.cond.Broadcast()
		}
	}
	s.mu.Unlock()

	if err != nil {
		s.logger.Log(s.ctx, level, "saving map tile failed", "cache_path", path, "error", err)
	}
}

// replaceFile writes the file atomically and returns how much the cache grew.
func (s *TileStore) replaceFile(path string, data []byte) (int64, error) {
	if !s.insideCache(path) {
		return 0, fmt.Errorf("path %q is outside of the cache directory", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, fmt.Errorf("create directory: %w", err)
	}
	file, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return 0, fmt.Errorf("create temporary file: %w", err)
	}
	// Removing fails after a successful rename, which is fine.
	defer func() { _ = os.Remove(file.Name()) }()

	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		return 0, fmt.Errorf("write temporary file: %w", err)
	}
	s.touch(file.Name())

	added := int64(len(data))
	if info, err := os.Stat(path); err == nil {
		added -= info.Size()
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return 0, fmt.Errorf("rename temporary file: %w", err)
	}

	return added, nil
}

func (s *TileStore) requestFirstScanLocked() {
	if !s.sizeKnown && !s.firstScanAsked && len(s.wanted) > 0 {
		s.scanDue, s.firstScanAsked = true, true
	}
}

func (s *TileStore) pickScanLocked() (tileJob, bool) {
	if !s.scanDue {
		return tileJob{}, false
	}
	s.scanDue = false
	s.writtenSize = 0

	return tileJob{epoch: s.epoch, ctx: s.epochCtx}, true
}

// scanDisk measures the cache, and removes the oldest tiles if it is too big.
func (s *TileStore) scanDisk(job tileJob) {
	type cacheFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var (
		files []cacheFile
		total int64
	)
	// Errors are skipped, because files can vanish at any time.
	_ = filepath.WalkDir(s.opts.CacheDir, func(path string, entry fs.DirEntry, err error) error {
		if job.ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil || entry.IsDir() {
			return nil //nolint:nilerr // the walk goes on
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil //nolint:nilerr // the file is gone
		}
		switch filepath.Ext(path) {
		case ".tile":
			total += info.Size()
			files = append(files, cacheFile{path: path, size: info.Size(), modTime: info.ModTime()})
		case ".tmp":
			if time.Since(info.ModTime()) > tileTempMaxAge {
				if err := os.Remove(path); err != nil { // #nosec G122 -- the cache is our own directory.
					s.logger.Debug("removing temporary map tile failed", "path", path, "error", err)
				}
			}
		}

		return nil
	})

	if total > s.opts.MaxDiskBytes {
		slices.SortFunc(files, func(a, b cacheFile) int { return a.modTime.Compare(b.modTime) })
		// Going below the limit keeps the next write from starting another scan.
		target := s.opts.MaxDiskBytes / 10 * 9
		s.logger.Debug("evicting map tiles", "cache_bytes", total, "target_bytes", target)
		for _, file := range files {
			if total <= target || job.ctx.Err() != nil {
				break
			}
			if err := os.Remove(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				s.logger.Debug("removing cached map tile failed", "cache_path", file.path, "error", err)

				continue
			}
			total -= file.size
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if job.epoch == s.epoch {
		s.sizeKnown = true
		s.diskBytes = total + s.writtenSize
	}
}

var errTileTooLarge = errors.New("map tile is too large")

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, tileMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > tileMaxBytes {
		return nil, errTileTooLarge
	}

	return data, nil
}

// decodeTile returns the pixel layout which Fyne uploads without conversion.
func decodeTile(data []byte) (*image.RGBA, error) {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode tile header: %w", err)
	}
	if config.Width > tileMaxSide || config.Height > tileMaxSide {
		return nil, fmt.Errorf("tile of %dx%d px: %w", config.Width, config.Height, errTileTooLarge)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode tile: %w", err)
	}
	bounds := decoded.Bounds()
	if rgba, ok := decoded.(*image.RGBA); ok && bounds.Min == (image.Point{}) && rgba.Stride == 4*bounds.Dx() {
		return rgba, nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(rgba, rgba.Bounds(), decoded, bounds.Min, draw.Src)

	return rgba, nil
}
