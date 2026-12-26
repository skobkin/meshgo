//go:build !linux

package platform

import "testing"

func TestLauncherNotSupported(t *testing.T) {
	result, err := NewLauncherManager().Sync(LauncherRequest{Release: true})
	if err != nil || result != (LauncherResult{Skipped: LauncherSkipNotSupported}) {
		t.Fatalf("got %+v, %v", result, err)
	}
}
