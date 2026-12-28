package mapwidgets

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var (
	red   = color.RGBA{R: 0xff, A: 0xff}
	green = color.RGBA{G: 0xff, A: 0xff}
)

// fakeTileServer answers tile requests and remembers them.
type fakeTileServer struct {
	mu       sync.Mutex
	requests []*http.Request
	active   int
	peak     int
	respond  responder
}

func newFakeTileServer(respond responder) *fakeTileServer {
	return &fakeTileServer{respond: respond}
}

func (f *fakeTileServer) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.active++
	f.peak = max(f.peak, f.active)
	respond := f.respond
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()

	return respond(req)
}

func (f *fakeTileServer) setRespond(respond responder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.respond = respond
}

func (f *fakeTileServer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.requests)
}

// paths of the requests from the given one on, sorted: workers run in any order.
func (f *fakeTileServer) paths(from int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	var paths []string
	for _, req := range f.requests[from:] {
		paths = append(paths, req.URL.Path)
	}
	slices.Sort(paths)

	return paths
}

// responder answers one tile request.
type responder func(*http.Request) (*http.Response, error)

func reply(status int, body []byte, header ...string) responder {
	return func(req *http.Request) (*http.Response, error) {
		resp := &http.Response{
			StatusCode: status,
			Header:     http.Header{},
			Body:       io.NopCloser(bytes.NewReader(body)),
			Request:    req,
		}
		for i := 0; i+1 < len(header); i += 2 {
			resp.Header.Set(header[i], header[i+1])
		}

		return resp, nil
	}
}

func offline(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

// gated holds every request until a value is sent to the gate, or it is closed.
func gated(gate <-chan struct{}, respond responder) responder {
	return func(req *http.Request) (*http.Response, error) {
		select {
		case <-gate:
			return respond(req)
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

func tilePNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.SetRGBA(i%2, i/2, c)
	}

	return encodePNG(t, img)
}

func newTestStore(t *testing.T, opts TileStoreOptions) *TileStore {
	t.Helper()

	if opts.URLTemplate == "" {
		opts.URLTemplate = "https://tile.example/%d/%d/%d.png"
	}
	store := NewTileStore(opts)
	t.Cleanup(store.Close)

	return store
}

func row(from, to int) []TileKey {
	var keys []TileKey
	for x := from; x < to; x++ {
		keys = append(keys, TileKey{Z: 6, X: x, Y: 0})
	}

	return keys
}

func rowPaths(from, to int) []string {
	var paths []string
	for x := from; x < to; x++ {
		paths = append(paths, "/6/"+strconv.Itoa(x)+"/0.png")
	}
	slices.Sort(paths)

	return paths
}

// seedTile puts a file into the cache, as downloaded the given time ago.
func seedTile(t *testing.T, store *TileStore, key TileKey, data []byte, age time.Duration) string {
	t.Helper()

	path := store.cachePath(store.tileURL(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create cache dir: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write cached tile: %v", err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatalf("set cached tile time: %v", err)
	}

	return path
}

func wantColor(t *testing.T, store *TileStore, key TileKey, want color.RGBA) {
	t.Helper()

	img := store.Image(key)
	if img == nil {
		t.Fatalf("tile %v is not loaded", key)
	}
	if got := img.RGBAAt(0, 0); got != want {
		t.Fatalf("tile %v: expected color %v, got %v", key, want, got)
	}
}

func wantProgress(t *testing.T, store *TileStore, loaded, failed, total int) {
	t.Helper()

	gotLoaded, gotFailed, gotTotal := store.Progress()
	if gotLoaded != loaded || gotFailed != failed || gotTotal != total {
		t.Fatalf("expected progress %d/%d/%d, got %d/%d/%d", loaded, failed, total, gotLoaded, gotFailed, gotTotal)
	}
}

func TestTileStore_LoadsTheMostImportantFirst(t *testing.T) {
	tile := tilePNG(t, red)
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		server := newFakeTileServer(gated(gate, reply(http.StatusOK, tile)))
		store := newTestStore(t, TileStoreOptions{Transport: server, UserAgent: "meshgo/test"})

		store.SetWanted(row(0, 12))
		synctest.Wait()
		if got := server.paths(0); !slices.Equal(got, rowPaths(0, 6)) {
			t.Fatalf("expected the first six tiles, got %v", got)
		}
		for next := 6; next < 12; next++ {
			gate <- struct{}{}
			synctest.Wait()
			if got := server.paths(next); !slices.Equal(got, rowPaths(next, next+1)) {
				t.Fatalf("expected tile %d next, got %v", next, got)
			}
		}
		close(gate)
		synctest.Wait()

		wantProgress(t, store, 12, 0, 12)
		if server.peak != tileNetworkWorkers {
			t.Fatalf("expected %d requests at once, got %d", tileNetworkWorkers, server.peak)
		}
		req := server.requests[0]
		if req.UserAgent() != "meshgo/test" || req.Referer() != "" {
			t.Fatalf("unexpected headers: %v", req.Header)
		}
	})
}

func TestTileStore_SkipsTilesNoLongerWanted(t *testing.T) {
	tile := tilePNG(t, red)
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		server := newFakeTileServer(gated(gate, reply(http.StatusOK, tile)))
		store := newTestStore(t, TileStoreOptions{Transport: server})

		store.SetWanted(row(0, 12))
		synctest.Wait()
		store.SetWanted(row(20, 22))
		close(gate)
		synctest.Wait()

		want := append(rowPaths(0, 6), rowPaths(20, 22)...)
		slices.Sort(want)
		if got := server.paths(0); !slices.Equal(got, want) {
			t.Fatalf("expected %v, got %v", want, got)
		}
		if store.Image(row(0, 1)[0]) == nil {
			t.Fatal("expected a tile which was already downloading to be kept")
		}
		wantProgress(t, store, 2, 0, 2)
	})
}

func TestTileStore_DiskIsNotHeldUpByTheNetwork(t *testing.T) {
	tile := tilePNG(t, green)
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		server := newFakeTileServer(gated(gate, reply(http.StatusOK, tile)))
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
		for _, key := range row(10, 14) {
			seedTile(t, store, key, tile, time.Hour)
		}

		store.SetWanted(row(0, 6))
		synctest.Wait()
		store.SetWanted(append(row(0, 6), row(10, 14)...))
		synctest.Wait()

		wantProgress(t, store, 4, 0, 10)
		if got := server.count(); got != tileNetworkWorkers {
			t.Fatalf("expected no requests for cached tiles, got %d", got)
		}
		close(gate)
		synctest.Wait()
	})
}

func TestTileStore_DropsTheLeastRecentlyUsedTiles(t *testing.T) {
	tile := tilePNG(t, red)
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(reply(http.StatusOK, tile))
		store := newTestStore(t, TileStoreOptions{Transport: server, MaxMemoryTiles: 4})
		keys := row(0, 12)

		store.SetWanted(keys[0:4])
		synctest.Wait()
		for _, key := range []TileKey{keys[1], keys[2], keys[3], keys[0]} {
			store.Image(key)
		}
		store.SetWanted(keys[4:6])
		synctest.Wait()
		for i, want := range []bool{true, false, false, true, true, true} {
			if got := store.Image(keys[i]) != nil; got != want {
				t.Fatalf("tile %d: expected loaded=%v", i, want)
			}
		}

		store.SetWanted(keys[6:12])
		synctest.Wait()
		wantProgress(t, store, 6, 0, 6)

		store.SetWanted(keys[6:7])
		if got := len(store.memory); got != 4 {
			t.Fatalf("expected the limit once the tiles are not wanted, got %d tiles", got)
		}
	})
}

func TestTileStore_WaitsBeforeRetryingFailedTiles(t *testing.T) {
	tile := tilePNG(t, red)
	tests := []struct {
		name    string
		failing responder
	}{
		{name: "network error", failing: offline},
		{name: "too many requests", failing: reply(http.StatusTooManyRequests, []byte("slow down"))},
		{name: "empty tile", failing: reply(http.StatusOK, nil)},
		{name: "not an image", failing: reply(http.StatusOK, []byte("png"))},
		{name: "huge body", failing: reply(http.StatusOK, make([]byte, tileMaxBytes+1))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := newFakeTileServer(tt.failing)
				key := TileKey{Z: 3, X: 4, Y: 5}
				other := TileKey{Z: 3, X: 4, Y: 6}
				var (
					store  *TileStore
					redraw atomic.Int64
				)
				// The map sets the list again on every redraw.
				store = newTestStore(t, TileStoreOptions{Transport: server, OnChange: func() {
					redraw.Add(1)
					store.SetWanted([]TileKey{key, other})
					store.SetWanted([]TileKey{key})
				}})

				store.SetWanted([]TileKey{key})
				time.Sleep(tileRetryMinDelay / 2)
				store.SetWanted([]TileKey{key, other})
				store.SetWanted([]TileKey{key})
				synctest.Wait()
				wantProgress(t, store, 0, 1, 1)
				requests := func() int {
					count := 0
					for _, path := range server.paths(0) {
						if path == "/3/4/5.png" {
							count++
						}
					}

					return count
				}
				if got := requests(); got != 1 {
					t.Fatalf("expected no new request during the first pause, got %d", got)
				}

				time.Sleep(10 * time.Minute)
				synctest.Wait()
				if got := requests(); got < 5 || got > 12 {
					t.Fatalf("expected a few retries with growing pauses, got %d requests", got)
				}

				server.setRespond(reply(http.StatusOK, tile))
				time.Sleep(tileRetryMaxDelay + time.Second)
				synctest.Wait()
				wantColor(t, store, key, red)
				wantProgress(t, store, 1, 0, 1)

				loaded := server.count()
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				if got := server.count(); got != loaded {
					t.Fatalf("expected no requests after the tile loaded, got %d more", got-loaded)
				}
				if state := store.states[key]; state != nil && state.delay != 0 {
					t.Fatalf("expected the failure to be forgotten, got delay %v", state.delay)
				}
				if redraw.Load() == 0 {
					t.Fatal("expected change notifications")
				}
			})
		})
	}
}

func TestTileStore_RetryDelayFollowsTheServer(t *testing.T) {
	tests := []struct {
		name    string
		respond responder
		wait    time.Duration
	}{
		{name: "first failure", respond: offline, wait: tileRetryMinDelay},
		{name: "not found", respond: reply(http.StatusNotFound, nil), wait: tileRetryMaxDelay},
		{
			name:    "retry after",
			respond: reply(http.StatusTooManyRequests, nil, "Retry-After", "600"),
			wait:    10 * time.Minute,
		},
		{
			name:    "retry after is limited",
			respond: reply(http.StatusServiceUnavailable, nil, "Retry-After", "99999999999"),
			wait:    tileRetryAfterLimit,
		},
		{
			name:    "retry after a date",
			respond: reply(http.StatusTooManyRequests, nil, "Retry-After", "Sat, 01 Jan 2000 00:10:00 GMT"),
			wait:    10 * time.Minute,
		},
		{
			name:    "retry after a far date",
			respond: reply(http.StatusForbidden, nil, "Retry-After", "Sun, 02 Jan 2000 00:00:00 GMT"),
			wait:    tileRetryAfterLimit,
		},
		{
			name:    "retry after shorter than the delay",
			respond: reply(http.StatusTooManyRequests, nil, "Retry-After", "1"),
			wait:    tileRetryMinDelay,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := newFakeTileServer(tt.respond)
				store := newTestStore(t, TileStoreOptions{Transport: server})

				store.SetWanted(row(0, 1))
				time.Sleep(tt.wait - time.Millisecond)
				synctest.Wait()
				if got := server.count(); got != 1 {
					t.Fatalf("expected to wait %v, got %d requests", tt.wait, got)
				}
				time.Sleep(2 * time.Millisecond)
				synctest.Wait()
				if got := server.count(); got != 2 {
					t.Fatalf("expected a retry after %v, got %d requests", tt.wait, got)
				}
			})
		})
	}
}

func TestTileStore_RejectsUnsupportedURLs(t *testing.T) {
	for _, template := range []string{"ftp://tile.example/%d/%d/%d.png", "https:///%d/%d/%d.png"} {
		synctest.Test(t, func(t *testing.T) {
			server := newFakeTileServer(offline)
			store := newTestStore(t, TileStoreOptions{Transport: server, URLTemplate: template})

			store.SetWanted(row(0, 1))
			synctest.Wait()

			wantProgress(t, store, 0, 1, 1)
			if got := server.count(); got != 0 {
				t.Fatalf("expected no requests for %q, got %d", template, got)
			}
		})
	}
}

func TestTileStore_RefreshesOldTiles(t *testing.T) {
	oldTile, newTile := tilePNG(t, red), tilePNG(t, green)
	tests := []struct {
		name    string
		respond responder
		color   color.RGBA
		file    []byte
		touched bool
		retries bool
	}{
		{name: "unasked not modified", respond: reply(http.StatusNotModified, nil), color: red, file: oldTile, retries: true},
		{name: "new tile", respond: reply(http.StatusOK, newTile), color: green, file: newTile, touched: true},
		{name: "offline", respond: offline, color: red, file: oldTile, retries: true},
		{name: "server error", respond: reply(http.StatusBadGateway, nil), color: red, file: oldTile, retries: true},
		{name: "broken reply", respond: reply(http.StatusOK, []byte("no")), color: red, file: oldTile, retries: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				gate := make(chan struct{})
				server := newFakeTileServer(gated(gate, tt.respond))
				store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
				key := row(0, 1)[0]
				age := tileMaxAge + time.Hour
				path := seedTile(t, store, key, oldTile, age)

				store.SetWanted([]TileKey{key})
				synctest.Wait()
				// The old tile is shown while the request runs.
				wantColor(t, store, key, red)
				shown := store.Image(key)
				if got := server.requests[0].Header.Get("If-Modified-Since"); got != "" {
					t.Fatalf("expected a full request, got If-Modified-Since %q", got)
				}

				close(gate)
				synctest.Wait()
				wantColor(t, store, key, tt.color)
				wantProgress(t, store, 1, 0, 1)
				if shown.RGBAAt(0, 0) != red {
					t.Fatal("expected the handed out image to stay the same")
				}
				data, err := os.ReadFile(path) // #nosec G304 -- a path inside the test directory.
				if err != nil || !bytes.Equal(data, tt.file) {
					t.Fatalf("unexpected cached file, error %v", err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatalf("stat cached tile: %v", err)
				}
				if got := info.ModTime().Equal(time.Now()); got != tt.touched {
					t.Fatalf("expected touched=%v, file time is %v", tt.touched, info.ModTime())
				}

				time.Sleep(time.Minute)
				synctest.Wait()
				if got := server.count() > 1; got != tt.retries {
					t.Fatalf("expected retries=%v, got %d requests", tt.retries, server.count())
				}
			})
		})
	}
}

func TestTileStore_RefreshesAfterMissingTiles(t *testing.T) {
	tile := tilePNG(t, red)
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		server := newFakeTileServer(gated(gate, reply(http.StatusOK, tile)))
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
		for _, key := range row(0, 6) {
			seedTile(t, store, key, tile, tileMaxAge+time.Hour)
		}
		// Keep all workers busy until the old tiles are in memory.
		store.SetWanted(row(30, 36))
		synctest.Wait()
		store.SetWanted(row(0, 12))
		synctest.Wait()

		for range 6 {
			gate <- struct{}{}
		}
		synctest.Wait()
		if got := server.paths(6); !slices.Equal(got, rowPaths(6, 12)) {
			t.Fatalf("expected the missing tiles first, got %v", got)
		}
		close(gate)
		synctest.Wait()
		if got := server.count(); got != 18 {
			t.Fatalf("expected the old tiles to be refreshed afterwards, got %d requests", got)
		}
	})
}

func TestTileStore_ReplacesBrokenCachedTiles(t *testing.T) {
	tile := tilePNG(t, red)
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		server := newFakeTileServer(gated(gate, reply(http.StatusOK, tile)))
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
		key := row(0, 1)[0]
		path := seedTile(t, store, key, tile[:len(tile)/2], time.Hour)

		store.SetWanted([]TileKey{key})
		synctest.Wait()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected the broken file to be removed, got %v", err)
		}
		close(gate)
		synctest.Wait()

		wantColor(t, store, key, red)
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, tile) { // #nosec G304
			t.Fatalf("expected a new cached file, error %v", err)
		}
	})
}

func TestTileStore_EvictsTheOldestFiles(t *testing.T) {
	tile := tilePNG(t, red)
	size := int64(len(tile))
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(reply(http.StatusOK, tile))
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir, MaxDiskBytes: 4 * size})
		var paths []string
		for i, key := range row(10, 15) {
			paths = append(paths, seedTile(t, store, key, tile, time.Duration(10-i)*time.Hour))
		}
		exists := func() []bool {
			var found []bool
			for _, path := range paths {
				_, err := os.Stat(path)
				found = append(found, err == nil)
			}

			return found
		}

		// The first scan goes down to 90 % of the limit, which holds three tiles.
		store.SetWanted([]TileKey{row(14, 15)[0]})
		synctest.Wait()
		if got := exists(); !slices.Equal(got, []bool{false, false, true, true, true}) {
			t.Fatalf("unexpected files after the first scan: %v", got)
		}

		// One more tile still fits.
		store.SetWanted(row(20, 21))
		synctest.Wait()
		if got := exists(); !slices.Equal(got, []bool{false, false, true, true, true}) {
			t.Fatalf("expected no eviction below the limit: %v", got)
		}

		store.SetWanted(row(21, 22))
		synctest.Wait()
		if got := exists(); !slices.Equal(got, []bool{false, false, false, false, true}) {
			t.Fatalf("unexpected files after a write over the limit: %v", got)
		}
		if store.diskBytes != 3*size {
			t.Fatalf("expected %d tracked bytes, got %d", 3*size, store.diskBytes)
		}
	})
}

func TestTileStore_ResetIgnoresRunningDownloads(t *testing.T) {
	oldTile, newTile := tilePNG(t, red), tilePNG(t, green)
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		// This reply ignores the cancellation, like a response already received.
		server := newFakeTileServer(func(req *http.Request) (*http.Response, error) {
			<-gate

			return reply(http.StatusOK, oldTile)(req)
		})
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
		key := row(0, 1)[0]

		store.SetWanted([]TileKey{key})
		synctest.Wait()
		newGate := make(chan struct{})
		server.setRespond(gated(newGate, reply(http.StatusOK, newTile)))
		store.Reset()
		// The scan ends before the new tile is written, so the total is exact.
		synctest.Wait()
		close(newGate)
		synctest.Wait()
		wantColor(t, store, key, green)

		close(gate)
		synctest.Wait()
		wantColor(t, store, key, green)
		data, err := os.ReadFile(store.cachePath(store.tileURL(key)))
		if err != nil || !bytes.Equal(data, newTile) {
			t.Fatalf("expected the new file to stay, error %v", err)
		}
		if store.diskBytes != int64(len(newTile)) {
			t.Fatalf("expected %d tracked bytes, got %d", len(newTile), store.diskBytes)
		}
	})
}

func TestTileStore_ResetForgetsFailuresAndTiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(reply(http.StatusNotFound, nil))
		store := newTestStore(t, TileStoreOptions{Transport: server})

		store.SetWanted(row(0, 1))
		synctest.Wait()
		server.setRespond(reply(http.StatusOK, tilePNG(t, red)))
		store.Reset()
		synctest.Wait()

		wantColor(t, store, row(0, 1)[0], red)
		if got := server.count(); got != 2 {
			t.Fatalf("expected one new request, got %d", got)
		}
	})
}

func TestTileStore_ShowsTilesWhichCanNotBeSaved(t *testing.T) {
	tile := tilePNG(t, red)
	// A file in place of the directory makes every write fail.
	cacheDir := filepath.Join(t.TempDir(), "tiles")
	if err := os.WriteFile(cacheDir, nil, 0o600); err != nil {
		t.Fatalf("block cache dir: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(reply(http.StatusOK, tile))
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})

		store.SetWanted(row(0, 3))
		time.Sleep(10 * time.Minute)
		synctest.Wait()

		wantProgress(t, store, 3, 0, 3)
		if got := server.count(); got != 3 {
			t.Fatalf("expected no repeated downloads, got %d requests", got)
		}
	})
}

func TestTileStore_OnChangeMayUseTheStore(t *testing.T) {
	tile := tilePNG(t, red)
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		var (
			store *TileStore
			calls atomic.Int64
			reset atomic.Bool
		)
		server := newFakeTileServer(reply(http.StatusOK, tile))
		store = newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir, OnChange: func() {
			calls.Add(1)
			store.Image(row(0, 1)[0])
			store.Progress()
			if reset.CompareAndSwap(true, false) {
				store.Reset()
			}
			store.SetWanted(row(0, 4))
		}})
		seedTile(t, store, row(0, 1)[0], tile, time.Hour)

		store.SetWanted(row(0, 2))
		synctest.Wait()
		wantProgress(t, store, 4, 0, 4)

		// Failures and retries notify too, and the cache may be reset from there.
		server.setRespond(offline)
		reset.Store(true)
		before := calls.Load()
		store.SetWanted(row(8, 9))
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls.Load() == before || reset.Load() {
			t.Fatal("expected a notification about the failure")
		}
	})
}

func TestTileStore_CloseStopsAllWork(t *testing.T) {
	cacheDir := t.TempDir()
	// synctest fails the test if a goroutine is left behind.
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(offline)
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
		store.SetWanted(row(0, 3))
		synctest.Wait()
		server.setRespond(gated(make(chan struct{}), offline))
		store.SetWanted(row(0, 12))
		synctest.Wait()

		start := time.Now()
		store.Close()
		store.Close()
		store.SetWanted(row(20, 22))
		store.Reset()
		if time.Since(start) != 0 {
			t.Fatalf("expected Close not to wait for timeouts, took %v", time.Since(start))
		}
	})
}

func TestTileStore_CancelsSlowRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(gated(make(chan struct{}), offline))
		store := newTestStore(t, TileStoreOptions{Transport: server})

		store.SetWanted(row(0, 1))
		time.Sleep(tileRequestTimeout + time.Millisecond)
		synctest.Wait()

		wantProgress(t, store, 0, 1, 1)
	})
}

// pan shows new tiles many times over a few seconds.
func pan(store *TileStore) {
	for i := range 60 {
		store.SetWanted([]TileKey{{Z: 10, X: i, Y: 1}, {Z: 10, X: i, Y: 2}})
		time.Sleep(100 * time.Millisecond)
	}
}

func TestTileStore_ARefusalPausesAllRequests(t *testing.T) {
	tile := tilePNG(t, green)
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusForbidden} {
		cacheDir := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			server := newFakeTileServer(reply(status, nil, "Retry-After", "600"))
			store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: cacheDir})
			cached := TileKey{Z: 10, X: 100, Y: 100}
			seedTile(t, store, cached, tile, time.Hour)
			start := time.Now()

			store.SetWanted(row(0, 12))
			synctest.Wait()
			refused := server.count()
			if refused > tileNetworkWorkers {
				t.Fatalf("expected only the running requests, got %d", refused)
			}

			pan(store)
			store.Reset()
			pan(store)
			store.SetWanted([]TileKey{cached, {Z: 10, X: 7, Y: 7}})
			synctest.Wait()
			if got := server.count(); got != refused {
				t.Fatalf("expected no requests during the pause, got %d more", got-refused)
			}
			wantColor(t, store, cached, green)
			wantProgress(t, store, 1, 1, 2)

			server.setRespond(reply(http.StatusOK, tile))
			time.Sleep(time.Until(start.Add(10*time.Minute)) - time.Millisecond)
			synctest.Wait()
			if got := server.count(); got != refused {
				t.Fatalf("expected the pause to last, got %d more requests", got-refused)
			}
			time.Sleep(2 * time.Millisecond)
			synctest.Wait()
			wantProgress(t, store, 2, 0, 2)
		})
	}
}

func TestTileStore_PauseGrowsUntilAQuietSpell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refuse := reply(http.StatusTooManyRequests, nil)
		server := newFakeTileServer(refuse)
		store := newTestStore(t, TileStoreOptions{Transport: server})
		// Every step asks for a new tile, so only the store holds requests back.
		next := 0
		last := time.Now() // the latest refused request
		expect := func(pause time.Duration) {
			t.Helper()

			before := server.count()
			last = last.Add(pause)
			time.Sleep(time.Until(last) - time.Millisecond)
			next++
			store.SetWanted(row(next, next+1))
			synctest.Wait()
			if got := server.count(); got != before {
				t.Fatalf("expected a pause of %v, got %d requests", pause, got-before)
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			if got := server.count(); got != before+1 {
				t.Fatalf("expected one request after %v, got %d", pause, got-before)
			}
		}

		store.SetWanted(row(0, 1))
		synctest.Wait()
		for _, pause := range []time.Duration{5, 10, 20, 40, 80, 120} {
			expect(pause * time.Second)
		}

		// refusedAgain lets one request succeed, and refuses the next one after a while.
		refusedAgain := func(quiet time.Duration) {
			server.setRespond(reply(http.StatusOK, tilePNG(t, red)))
			expect(tileRetryMaxDelay)
			time.Sleep(quiet)
			server.setRespond(refuse)
			next++
			store.SetWanted(row(next, next+1))
			synctest.Wait()
			last = time.Now()
		}
		refusedAgain(0)
		expect(tileRetryMaxDelay)
		refusedAgain(tileRetryMaxDelay + time.Second)
		expect(tileRetryMinDelay)
	})
}

func TestTileStore_ServerWhichRefusesMostRequests(t *testing.T) {
	tile := tilePNG(t, red)
	synctest.Test(t, func(t *testing.T) {
		var (
			mu      sync.Mutex
			allowed time.Time
		)
		server := newFakeTileServer(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()

			if time.Since(allowed) < time.Second {
				return reply(http.StatusTooManyRequests, nil)(req)
			}
			allowed = time.Now()

			return reply(http.StatusOK, tile)(req)
		})
		store := newTestStore(t, TileStoreOptions{Transport: server})

		store.SetWanted(row(0, 20))
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		store.mu.Lock()
		delay := store.pauseDelay
		store.mu.Unlock()
		if delay != tileRetryMaxDelay {
			t.Fatalf("expected the pause to grow to %v, got %v", tileRetryMaxDelay, delay)
		}

		time.Sleep(2 * time.Hour)
		synctest.Wait()
		wantProgress(t, store, 20, 0, 20)
		if got := server.count(); got > 20*tileNetworkWorkers {
			t.Fatalf("expected few refused requests, got %d in all", got)
		}
	})
}

func TestTileStore_OtherFailuresDoNotPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(reply(http.StatusNotFound, nil, "Retry-After", "600"))
		store := newTestStore(t, TileStoreOptions{Transport: server})

		store.SetWanted(row(0, 12))
		synctest.Wait()

		if got := server.count(); got != 12 {
			t.Fatalf("expected every tile to be tried, got %d requests", got)
		}
	})
}

func TestTileStore_QueuesOnlyOneFirstScan(t *testing.T) {
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		store := newTestStore(t, TileStoreOptions{Transport: newFakeTileServer(offline), CacheDir: cacheDir})
		store.SetWanted(row(0, 1))
		synctest.Wait()

		// As if the scan still ran. A new one would set writtenSize to zero.
		store.mu.Lock()
		store.sizeKnown, store.writtenSize = false, 1
		store.mu.Unlock()
		store.SetWanted(row(1, 2))
		synctest.Wait()
		if store.writtenSize != 1 {
			t.Fatal("expected no second scan")
		}

		store.Reset()
		synctest.Wait()
		if !store.sizeKnown {
			t.Fatal("expected a new scan after Reset")
		}
	})
}

func TestTileStore_RemovesOldTemporaryFiles(t *testing.T) {
	cacheDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		old := filepath.Join(cacheDir, "old.tmp")
		fresh := filepath.Join(cacheDir, "fresh.tmp")
		for path, age := range map[string]time.Duration{old: tileTempMaxAge + time.Minute, fresh: time.Minute} {
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			when := time.Now().Add(-age)
			if err := os.Chtimes(path, when, when); err != nil {
				t.Fatalf("set time: %v", err)
			}
		}
		store := newTestStore(t, TileStoreOptions{Transport: newFakeTileServer(offline), CacheDir: cacheDir})

		store.SetWanted(row(0, 1))
		synctest.Wait()

		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Fatalf("expected the old file to be removed, got %v", err)
		}
		if _, err := os.Stat(fresh); err != nil {
			t.Fatalf("expected the fresh file to stay: %v", err)
		}
	})
}

// lockingHandler uses the store from every log record, which hangs if the
// record was written under the lock.
type lockingHandler struct {
	slog.Handler
	store   *TileStore
	records *atomic.Int64
}

func (h lockingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h lockingHandler) Handle(context.Context, slog.Record) error {
	h.store.Progress()
	h.records.Add(1)

	return nil
}

func TestTileStore_DoesNotLogUnderTheLock(t *testing.T) {
	// A file in place of the directory makes every write fail.
	blocked := filepath.Join(t.TempDir(), "tiles")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatalf("block cache dir: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		server := newFakeTileServer(reply(http.StatusOK, tilePNG(t, red)))
		store := newTestStore(t, TileStoreOptions{Transport: server, CacheDir: blocked})
		var records atomic.Int64
		store.logger = slog.New(lockingHandler{Handler: slog.DiscardHandler, store: store, records: &records})

		store.SetWanted(row(0, 2))
		synctest.Wait()
		server.setRespond(reply(http.StatusTooManyRequests, nil))
		store.SetWanted(row(5, 6))
		synctest.Wait()

		if records.Load() < 3 {
			t.Fatalf("expected log records, got %d", records.Load())
		}
	})
}

func TestTileStore_DefaultTransportPingsIdleConnections(t *testing.T) {
	store := newTestStore(t, TileStoreOptions{})

	transport, ok := store.opts.Transport.(*http.Transport)
	if !ok || transport == http.DefaultTransport || transport.HTTP2 == nil {
		t.Fatalf("expected an own transport, got %#v", store.opts.Transport)
	}
	if transport.HTTP2.SendPingTimeout != tilePingTimeout || transport.HTTP2.PingTimeout != tilePingTimeout {
		t.Fatalf("unexpected HTTP/2 settings: %+v", transport.HTTP2)
	}
}

func TestDecodeTile(t *testing.T) {
	half := color.NRGBA{R: 0xff, A: 0x80}
	transparent := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	transparent.SetNRGBA(0, 0, half)
	gray := image.NewGray(image.Rect(0, 0, 2, 2))
	gray.SetGray(0, 0, color.Gray{Y: 0x40})
	paletted := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{green, red})

	tests := []struct {
		name string
		data []byte
		want color.RGBA
		fail bool
	}{
		{name: "opaque", data: tilePNG(t, red), want: red},
		{name: "transparent", data: encodePNG(t, transparent), want: color.RGBA{R: 0x80, A: 0x80}},
		{name: "gray", data: encodePNG(t, gray), want: color.RGBA{R: 0x40, G: 0x40, B: 0x40, A: 0xff}},
		{name: "paletted", data: encodePNG(t, paletted), want: green},
		{name: "largest", data: encodePNG(t, image.NewGray(image.Rect(0, 0, tileMaxSide, 1))), want: color.RGBA{A: 0xff}},
		{name: "too wide", data: encodePNG(t, image.NewGray(image.Rect(0, 0, tileMaxSide+1, 1))), fail: true},
		{name: "too high", data: encodePNG(t, image.NewGray(image.Rect(0, 0, 1, tileMaxSide+1))), fail: true},
		{name: "not a PNG", data: []byte(strings.Repeat("x", 100)), fail: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img, err := decodeTile(tt.data)
			if tt.fail {
				if err == nil {
					t.Fatal("expected an error")
				}

				return
			}
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if img.Rect.Min != (image.Point{}) || img.Stride != 4*img.Rect.Dx() {
				t.Fatalf("unexpected layout: %v, stride %d", img.Rect, img.Stride)
			}
			if got := img.RGBAAt(0, 0); got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

// The path scheme is what keeps the caches of earlier versions usable.
func TestTileStore_KeepsTheCachePaths(t *testing.T) {
	store := newTestStore(t, TileStoreOptions{CacheDir: "cache", URLTemplate: defaultTileURLTemplate})

	got := store.cachePath(store.tileURL(TileKey{Z: 3, X: 4, Y: 5}))
	// sha256 of https://tile.openstreetmap.org/3/4/5.png
	hash := "b89939faaaeff12cca59940e2e0ce3917cff4ce845831bca524e42e0d6f58992"
	want := filepath.Join("cache", hash[:2], hash[2:4], hash+".tile")
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
	if store.insideCache(filepath.Join("cache", "..", "outside.tile")) {
		t.Fatal("expected a path outside of the cache to be rejected")
	}
}
