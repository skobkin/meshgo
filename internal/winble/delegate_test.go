package winble

import (
	"testing"

	"github.com/go-ole/go-ole"
)

func TestDelegateRegistry(t *testing.T) {
	own := ole.GUID{Data1: 1}
	vtable := &delegateVtable{queryInterface: 1, addRef: 2, release: 3, invoke: 4}
	address := delegates.add(&delegate{vtable: vtable, iid: own})
	other := delegates.add(&delegate{vtable: vtable, iid: own})
	defer delegates.release(other)
	if address == other || delegates.get(address).vtable != vtable {
		t.Fatal("delegates are mixed up")
	}

	for _, iid := range []ole.GUID{*ole.IID_IUnknown, iidAgileObject, own} {
		var out uintptr
		if result := delegates.queryInterface(address, &iid, &out); result != ole.S_OK || out != address {
			t.Fatalf("%v: got %X %X", iid, result, out)
		}
		delegates.release(address)
	}
	out := address
	if result := delegates.queryInterface(address, &ole.GUID{Data1: 2}, &out); result != ole.E_NOINTERFACE || out != 0 {
		t.Fatalf("foreign interface: got %X %X", result, out)
	}
	if result := delegates.queryInterface(address, &own, nil); result != ole.E_POINTER {
		t.Fatalf("no result pointer: got %X", result)
	}

	if refs := delegates.addRef(address); refs != 2 {
		t.Fatalf("got %d references", refs)
	}
	if refs := delegates.release(address); refs != 1 || delegates.get(address) == nil {
		t.Fatalf("got %d references", refs)
	}
	if refs := delegates.release(address); refs != 0 || delegates.get(address) != nil {
		t.Fatalf("still registered with %d references", refs)
	}
	if delegates.release(address) != 0 || delegates.addRef(address) != 0 {
		t.Fatal("an unknown delegate has references")
	}
	if result := delegates.queryInterface(address, &own, &out); result != ole.E_POINTER {
		t.Fatalf("unknown delegate: got %X", result)
	}
}
