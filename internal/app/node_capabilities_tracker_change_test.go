package app

import "testing"

func TestNodeCapabilitiesTrackerDowngrade(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, localNodeFrame(testLocalNum, 1), licensedFrame(true), metadataFrame("2.8.0"), presetsFrame(), completeFrame())
	// 2.7 sends no preset map.
	feed(tracker, localNodeFrame(testLocalNum, 1), licensedFrame(true), metadataFrame("2.7.26"), completeFrame())

	got := viewOf(tracker.Current())
	if got.version != "2.7.26" || got.presets || !got.licensed {
		t.Fatalf("after a downgrade: %+v", got)
	}
	if tracker.Current().MaxLongNameBytes() != 39 {
		t.Fatal("2.8 limit kept after a downgrade")
	}
}

// Turning licensed mode on renumbers a node, which stays the same one.
func TestNodeCapabilitiesTrackerKeepsARenumberedNode(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, localNodeFrame(testLocalNum, 1), licensedFrame(true), metadataFrame("2.8.0"), completeFrame())
	want := viewOf(tracker.Current())
	feed(tracker, localNodeFrame(testLocalNum+1, 1))

	if got := viewOf(tracker.Current()); got != want {
		t.Fatalf("after a new number: %+v, want %+v", got, want)
	}
	tracker.RecordOwner("!00000010", false)
	if licensed, known := tracker.Current().Licensed(); licensed || !known {
		t.Fatalf("save to the old number: licensed %v known %v", licensed, known)
	}
}
