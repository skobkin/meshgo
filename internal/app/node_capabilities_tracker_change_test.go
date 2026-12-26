package app

import "testing"

func TestNodeCapabilitiesTrackerDowngrade(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, myInfo(testLocalNum, "a"), licensedFrame(true), metadataFrame("2.8.0"), presetsFrame(), completeFrame())
	// 2.7 sends no preset map.
	feed(tracker, myInfo(testLocalNum, "a"), licensedFrame(true), metadataFrame("2.7.26"), completeFrame())

	got := viewOf(tracker.Current())
	if got.version != "2.7.26" || got.presets || !got.licensed {
		t.Fatalf("after a downgrade: %+v", got)
	}
	if tracker.Current().MaxLongNameBytes() != 39 {
		t.Fatal("2.8 limit kept after a downgrade")
	}
}

// Without a device id the new number looks like another node.
func TestNodeCapabilitiesTrackerNewNumberWithoutDeviceID(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, myInfo(testLocalNum, ""), licensedFrame(true), metadataFrame("2.8.0"), completeFrame())
	before := tracker.Current()
	feed(tracker, myInfo(testLocalNum+1, ""))

	if tracker.Current().FirmwareVersion().Known() {
		t.Fatal("kept for another number")
	}
	if !before.FirmwareVersion().Known() {
		t.Fatal("a snapshot taken before changed")
	}
}
