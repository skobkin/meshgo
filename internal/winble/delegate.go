package winble

import (
	"sync"
	"unsafe"

	"github.com/go-ole/go-ole"
)

// These are our own WinRT delegates. The ones of winrt-go free their memory
// before forgetting its address, so a new delegate at the same address could lose
// its registration, and they don't say that they are agile.

// iidAgileObject marks an object which may be called from any apartment.
var iidAgileObject = ole.GUID{
	Data1: 0x94ea2b94, Data2: 0xe9cc, Data3: 0x49e0,
	Data4: [8]byte{0xc0, 0xff, 0xee, 0x64, 0xca, 0x8f, 0x5b, 0x90},
}

// delegateVtable is the method table of a delegate.
type delegateVtable struct {
	queryInterface, addRef, release, invoke uintptr
}

// delegate is a COM object which calls a Go function. It is ordinary Go memory,
// which doesn't move and lives while the registry holds it.
type delegate struct {
	vtable *delegateVtable // must be first
	iid    ole.GUID
	refs   int // guarded by the registry

	// One of these is set.
	event     func(sender, args unsafe.Pointer)
	completed func()
}

// delegateRegistry keeps the delegates which have references, by address. Its
// methods besides add and get are the IUnknown methods of the delegates.
type delegateRegistry struct {
	mu      sync.Mutex
	objects map[uintptr]*delegate
}

var delegates = &delegateRegistry{objects: map[uintptr]*delegate{}}

// add returns the address of the delegate, with one reference for the caller.
func (r *delegateRegistry) add(object *delegate) uintptr {
	address := uintptr(unsafe.Pointer(object)) //nolint:gosec // Windows gets the address.

	r.mu.Lock()
	defer r.mu.Unlock()
	object.refs = 1
	r.objects[address] = object

	return address
}

func (r *delegateRegistry) get(address uintptr) *delegate {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.objects[address]
}

func (r *delegateRegistry) queryInterface(address uintptr, iid *ole.GUID, out *uintptr) uintptr {
	if out == nil {
		return ole.E_POINTER
	}
	*out = 0

	r.mu.Lock()
	defer r.mu.Unlock()
	object := r.objects[address]
	if object == nil || iid == nil {
		return ole.E_POINTER
	}
	if *iid != *ole.IID_IUnknown && *iid != iidAgileObject && *iid != object.iid {
		return ole.E_NOINTERFACE
	}
	object.refs++
	*out = address

	return ole.S_OK
}

func (r *delegateRegistry) addRef(address uintptr) uintptr {
	r.mu.Lock()
	defer r.mu.Unlock()
	object := r.objects[address]
	if object == nil {
		return 0
	}
	object.refs++

	return uintptr(object.refs) //nolint:gosec // A small count.
}

// release forgets the delegate with its last reference. The garbage collector does
// the rest, so the address can't be reused while it is registered.
func (r *delegateRegistry) release(address uintptr) uintptr {
	r.mu.Lock()
	defer r.mu.Unlock()
	object := r.objects[address]
	if object == nil {
		return 0
	}
	object.refs--
	if object.refs == 0 {
		delete(r.objects, address)
	}

	return uintptr(object.refs) //nolint:gosec // A small count.
}
