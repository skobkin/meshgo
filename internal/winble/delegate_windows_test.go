package winble

import (
	"testing"
	"unsafe"

	"github.com/go-ole/go-ole"
)

// The delegates are called through their method tables, as Windows does it.
func TestDelegateCalls(t *testing.T) {
	iid := ole.NewGUID("{00000000-0000-0000-0000-000000000001}")
	var events, completions int
	event := newEventHandler(iid, func(_, _ unsafe.Pointer) { events++ })
	completed := newCompletedHandler(iid, func() { completions++ })

	for _, handler := range []uintptr{event, completed} {
		vtable := delegates.get(handler).vtable
		out := new(uintptr)
		agile := iidAgileObject
		result := comCall(vtable.queryInterface, handler,
			uintptr(unsafe.Pointer(&agile)), uintptr(unsafe.Pointer(out))) //nolint:gosec // A COM call.
		if result != ole.S_OK || *out != handler {
			t.Fatalf("got %X %X", result, *out)
		}
		// An operation passes its status, an event two pointers.
		status := uintptr(0)
		if handler == completed {
			status = 1
		}
		comCall(vtable.invoke, handler, 0, status)
		comCall(vtable.release, handler)
		comCall(vtable.release, handler)
		if delegates.get(handler) != nil {
			t.Fatal("still registered")
		}
	}
	if events != 1 || completions != 1 {
		t.Fatalf("got %d events and %d completions", events, completions)
	}
}
