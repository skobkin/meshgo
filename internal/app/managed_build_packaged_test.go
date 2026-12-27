//go:build no_selfupdate

package app

import "testing"

func TestManagedBuild(t *testing.T) {
	if !ManagedBuild {
		t.Error("a build without self-update does not count as managed")
	}
}
