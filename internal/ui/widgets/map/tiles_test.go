package mapwidgets

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type tileRoundTripper func(*http.Request) (*http.Response, error)

func (f tileRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// The map redraws after every finished download and requests all missing tiles
// again, so a tile that keeps failing must not be downloaded on every redraw.
func TestMapTileCacheTransport_WaitsBeforeRetryingFailedTiles(t *testing.T) {
	const tileURL = "https://tile.example/3/4/5.png"

	respond := func(status int, body string) tileRoundTripper {
		return func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: status,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		}
	}
	tests := []struct {
		name          string
		failing       tileRoundTripper
		cacheReadOnly bool
	}{
		{
			name:    "network error",
			failing: func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") },
		},
		{name: "too many requests", failing: respond(http.StatusTooManyRequests, "slow down")},
		{name: "empty tile", failing: respond(http.StatusOK, "")},
		{name: "tile can't be saved", failing: respond(http.StatusOK, "png"), cacheReadOnly: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cacheDir := filepath.Join(t.TempDir(), "tiles")
			if tt.cacheReadOnly {
				// A file in place of the directory makes every write fail.
				if err := os.WriteFile(cacheDir, nil, 0o600); err != nil {
					t.Fatalf("block cache dir: %v", err)
				}
			}

			synctest.Test(t, func(t *testing.T) {
				var (
					requests atomic.Int64
					works    atomic.Bool
				)
				transport := &MapTileCacheTransport{
					Base: tileRoundTripper(func(req *http.Request) (*http.Response, error) {
						requests.Add(1)
						time.Sleep(100 * time.Millisecond)
						if works.Load() {
							return respond(http.StatusOK, "png")(req)
						}

						return tt.failing(req)
					}),
					CacheDir:  cacheDir,
					MaxBytes:  1024,
					AsyncMiss: true,
				}
				client := &http.Client{Transport: transport}
				redraw := func() {
					resp, err := client.Get(tileURL)
					if err != nil {
						t.Errorf("get tile: %v", err)

						return
					}
					_ = resp.Body.Close()
				}
				transport.SetOnAsyncTileCached(redraw)

				redraw()
				time.Sleep(mapTileRetryMinDelay / 2)
				redraw()
				synctest.Wait()
				if got := requests.Load(); got != 1 {
					t.Fatalf("expected no new request during the first pause, got %d requests", got)
				}

				time.Sleep(10 * time.Minute)
				synctest.Wait()
				if got := requests.Load(); got < 5 || got > 12 {
					t.Fatalf("expected a few retries with growing pauses, got %d requests", got)
				}

				if tt.cacheReadOnly {
					if err := os.Remove(cacheDir); err != nil {
						t.Fatalf("unblock cache dir: %v", err)
					}
				}
				works.Store(true)
				time.Sleep(mapTileRetryMaxDelay + time.Second)
				synctest.Wait()
				if !transport.hasCachedTile(transport.CachePathForURL(tileURL)) {
					t.Fatal("expected the tile to load by itself once downloads work again")
				}

				loaded := requests.Load()
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				if got := requests.Load(); got != loaded {
					t.Fatalf("expected no requests after the tile was cached, got %d more", got-loaded)
				}
				if len(transport.failedByPath) != 0 {
					t.Fatalf("expected the failure to be forgotten, got %v", transport.failedByPath)
				}
			})
		})
	}
}
