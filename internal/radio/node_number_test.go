package radio

import "testing"

func TestNodeNumbersOfOneConnection(t *testing.T) {
	var numbers nodeNumbers
	if previous := numbers.note(1); previous != 0 || numbers.takeStale() {
		t.Fatalf("the first number is no change: previous %d", previous)
	}
	if previous := numbers.note(1); previous != 0 || numbers.takeStale() {
		t.Fatalf("the same number is no change: previous %d", previous)
	}
	if first, second := numbers.note(2), numbers.note(3); first != 1 || second != 2 {
		t.Fatalf("previous numbers %d, %d", first, second)
	}
	for num, want := range map[uint32]uint32{1: 3, 2: 3, 3: 3, 4: 4} {
		if got := numbers.resolve(num); got != want {
			t.Fatalf("%d resolves to %d, want %d", num, got, want)
		}
	}
	if !numbers.takeStale() || numbers.takeStale() {
		t.Fatal("want the channels to be stale once")
	}

	numbers.note(4)
	numbers.forget()

	if got := numbers.resolve(1); got != 1 || numbers.takeStale() {
		t.Fatalf("kept after the connection: %d", got)
	}
	if previous := numbers.note(9); previous != 0 {
		t.Fatalf("another node's number is no change: previous %d", previous)
	}
}
