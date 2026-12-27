package winble

import (
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/saltosystems/winrt-go/windows/devices/bluetooth"
	"github.com/saltosystems/winrt-go/windows/devices/bluetooth/advertisement"
	gatt "github.com/saltosystems/winrt-go/windows/devices/bluetooth/genericattributeprofile"
	"github.com/saltosystems/winrt-go/windows/devices/enumeration"
	"github.com/saltosystems/winrt-go/windows/foundation"
)

// The generated methods to add and remove event handlers don't work. Remove
// passes the address of the token, which Windows takes by value. Add keeps the
// token on the stack, which may move while Windows calls the handler back during
// the call, so Windows would write it into freed memory.

// inspectableMethods is the number of IUnknown and IInspectable methods.
const inspectableMethods = 6

// comEvent is an event of a WinRT interface. add is the index of the method which
// adds a handler, counted after the IInspectable methods. The one which removes it
// follows.
type comEvent struct {
	name string // for the log
	iid  string
	add  int
}

var (
	connectionStatusEvent = comEvent{"ConnectionStatusChanged", bluetooth.GUIDiBluetoothLEDevice, 10}
	sessionStatusEvent    = comEvent{"SessionStatusChanged", gatt.GUIDiGattSession, 8}
	valueChangedEvent     = comEvent{"ValueChanged", gatt.GUIDiGattCharacteristic, 14}
	pairingRequestedEvent = comEvent{"PairingRequested", enumeration.GUIDiDeviceInformationCustomPairing, 3}

	advertisementReceivedEvent = comEvent{"Received", advertisement.GUIDiBluetoothLEAdvertisementWatcher, 13}
	watcherStoppedEvent        = comEvent{"Stopped", advertisement.GUIDiBluetoothLEAdvertisementWatcher, 15}
)

type comObject interface {
	QueryInterface(iid *ole.GUID) (*ole.IDispatch, error)
}

// comCall calls a method. Pointers converted to uintptr in the arguments are moved
// to the heap, so they stay valid while Windows calls back into Go.
//
//go:uintptrescapes
func comCall(method uintptr, arguments ...uintptr) uintptr {
	result, _, _ := syscall.SyscallN(method, arguments...)

	return result
}

// method returns the interface of the event and one of its two methods. The caller
// releases the interface.
func (e comEvent) method(object comObject, offset int) (*ole.IDispatch, uintptr, error) {
	itf, err := object.QueryInterface(ole.NewGUID(e.iid))
	if err != nil {
		return nil, 0, windowsError(e.name+" interface", err)
	}
	table := (*[inspectableMethods + 32]uintptr)(unsafe.Pointer(itf.RawVTable)) //nolint:gosec // The vtable.

	return itf, table[inspectableMethods+e.add+offset], nil
}

// subscribe adds the handler to the event of the object and takes over its
// reference. remove must be called before the object is released.
func (e comEvent) subscribe(object comObject, handler uintptr) (remove func(), err error) {
	// Windows holds its own reference until the handler is removed, also while an
	// event is being delivered.
	defer delegates.release(handler)

	itf, method, err := e.method(object, 0)
	if err != nil {
		return nil, err
	}
	defer itf.Release()

	token := new(foundation.EventRegistrationToken)
	result := comCall(method,
		uintptr(unsafe.Pointer(itf)), //nolint:gosec // A COM call.
		handler,
		uintptr(unsafe.Pointer(token)), //nolint:gosec // A COM call.
	)
	if result != 0 {
		return nil, windowsError("subscribe to "+e.name, ole.NewError(result))
	}

	logger().Debug("event handler subscribed", "event", e.name)

	return func() { e.unsubscribe(object, *token) }, nil
}

func (e comEvent) unsubscribe(object comObject, token foundation.EventRegistrationToken) {
	itf, method, err := e.method(object, 1)
	if err != nil {
		return
	}
	defer itf.Release()

	// The token is a structure of 8 bytes, which 64 bit Windows takes in one
	// register. Releases are 64 bit only.
	result := comCall(method, uintptr(unsafe.Pointer(itf)), uintptr(token.Value)) //nolint:gosec // A COM call.
	if result != 0 {
		_ = windowsError("unsubscribe from "+e.name, ole.NewError(result))
	}
}
