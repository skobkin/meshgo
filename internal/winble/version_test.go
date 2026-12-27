package winble

import (
	"errors"
	"testing"
)

func TestCheckBuild(t *testing.T) {
	for build, supported := range map[uint32]bool{15063: false, 16298: false, 16299: true, 26100: true} {
		err := checkBuild(build)
		if supported != (err == nil) || !supported && !errors.Is(err, ErrUnsupportedWindows) {
			t.Errorf("build %d: %v", build, err)
		}
	}
	const want = "Bluetooth needs Windows 10 version 1709 (build 16299) or later: update Windows (this is build 15063)"
	if got := checkBuild(15063).Error(); got != want {
		t.Errorf("got %q", got)
	}
}
