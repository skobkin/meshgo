package winble

import (
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
)

// The method tables are shared by all delegates, because a process can create
// only a limited number of callbacks. An operation passes its status, a number,
// where an event passes a pointer, so their Invoke methods are separate.
var (
	eventVtable = delegateVtable{
		queryInterface: syscall.NewCallback(delegates.queryInterface),
		addRef:         syscall.NewCallback(delegates.addRef),
		release:        syscall.NewCallback(delegates.release),
		invoke:         syscall.NewCallback(invokeEvent),
	}
	completedVtable = delegateVtable{
		queryInterface: eventVtable.queryInterface,
		addRef:         eventVtable.addRef,
		release:        eventVtable.release,
		invoke:         syscall.NewCallback(invokeCompleted),
	}
)

// keepAwake keeps a timer pending. Without one the runtime may report a deadlock
// while everything waits for a call from Windows.
// See https://github.com/golang/go/issues/55015
var keepAwake = sync.OnceFunc(func() {
	go func() {
		for {
			time.Sleep(time.Hour)
		}
	}()
})

func invokeEvent(this uintptr, sender, args unsafe.Pointer) uintptr {
	if object := delegates.get(this); object != nil && object.event != nil {
		object.event(sender, args)
	}

	return ole.S_OK
}

func invokeCompleted(this, _, _ uintptr) uintptr {
	if object := delegates.get(this); object != nil && object.completed != nil {
		object.completed()
	}

	return ole.S_OK
}

// newEventHandler creates a TypedEventHandler with one reference, which the
// caller releases.
func newEventHandler(iid *ole.GUID, invoke func(sender, args unsafe.Pointer)) uintptr {
	keepAwake()

	return delegates.add(&delegate{vtable: &eventVtable, iid: *iid, event: invoke})
}

// newCompletedHandler creates an AsyncOperationCompletedHandler with one
// reference, which the caller releases.
func newCompletedHandler(iid *ole.GUID, invoke func()) uintptr {
	keepAwake()

	return delegates.add(&delegate{vtable: &completedVtable, iid: *iid, completed: invoke})
}
