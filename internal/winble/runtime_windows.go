package winble

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ensureRuntime keeps the multithreaded apartment alive for the process. Every
// thread which hasn't chosen an apartment then belongs to it, so goroutines may
// call WinRT without initializing or locking threads. Completing a pairing from a
// single threaded apartment can hang the device service of Windows.
var ensureRuntime = sync.OnceValue(func() error {
	build := windows.RtlGetVersion().BuildNumber
	logger().Debug("using Windows Bluetooth", "windows_build", build)
	// Before anything touches WinRT, which would panic later.
	if err := checkBuild(build); err != nil {
		return err
	}
	procedure := windows.NewLazySystemDLL("ole32.dll").NewProc("CoIncrementMTAUsage")
	if err := procedure.Find(); err != nil {
		return fmt.Errorf("initialize the Windows runtime: %w", err)
	}

	// The cookie is never given back, the usage lasts as long as the process.
	var cookie uintptr
	result, _, _ := procedure.Call(uintptr(unsafe.Pointer(&cookie))) //nolint:gosec // A COM call.
	logger().Debug("multithreaded apartment requested", "hresult", fmt.Sprintf("0x%08X", uint32(result)))
	if int32(result) < 0 {
		return fmt.Errorf("initialize the Windows runtime: %w", hresultError(uint32(result)))
	}

	return nil
})
