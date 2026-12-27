package winble

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/saltosystems/winrt-go"
	"github.com/saltosystems/winrt-go/windows/foundation"
)

// cancelTimeout is how long a canceled operation may take to end.
const cancelTimeout = 2 * time.Second

// eventIID is the interface ID of TypedEventHandler for the given types.
func eventIID(sender, args string) *ole.GUID {
	return ole.NewGUID(winrt.ParameterizedInstanceGUID(foundation.GUIDTypedEventHandler, sender, args))
}

// windowsError explains an error returned by a WinRT call, and logs it with the
// name of the operation. It returns nil for nil.
func windowsError(name string, err error) error {
	if err == nil {
		return nil
	}
	var oleErr *ole.OleError
	if !errors.As(err, &oleErr) {
		logger().Debug("WinRT call failed", "operation", name, "error", err)

		return err
	}
	code := uint32(oleErr.Code()) //nolint:gosec // An HRESULT has 32 bits.
	logger().Debug("WinRT call failed", "operation", name, "hresult", fmt.Sprintf("0x%08X", code))

	return hresultError(code)
}

// startOperation asks to be told when the operation ends.
func startOperation(name string, operation *foundation.IAsyncOperation, signature string) (*completion, error) {
	iid := winrt.ParameterizedInstanceGUID(foundation.GUIDAsyncOperationCompletedHandler, signature)
	ended := newCompletion()
	handler := newCompletedHandler(ole.NewGUID(iid), ended.notify)
	// The operation holds its own reference, so ours is given back right away.
	defer delegates.release(handler)

	result := comCall(operation.VTable().SetCompleted,
		uintptr(unsafe.Pointer(operation)), //nolint:gosec // A COM call.
		handler,
	)
	if result != 0 {
		return nil, windowsError(name, ole.NewError(result))
	}

	return ended, nil
}

// asyncInfo returns the IAsyncInfo of the operation. The caller releases it.
func asyncInfo(name string, operation *foundation.IAsyncOperation) (*foundation.IAsyncInfo, error) {
	itf, err := operation.QueryInterface(ole.NewGUID(foundation.GUIDIAsyncInfo))
	if err != nil {
		return nil, windowsError(name, err)
	}

	return (*foundation.IAsyncInfo)(unsafe.Pointer(itf)), nil //nolint:gosec // The queried interface.
}

func cancelOperation(name string, operation *foundation.IAsyncOperation) {
	info, err := asyncInfo(name, operation)
	if err != nil {
		return
	}
	defer info.Release()
	_ = windowsError(name+" cancel", info.Cancel())
}

// waitOperation waits for a started operation, and cancels it if ctx ends first.
func waitOperation(
	ctx context.Context, name string, operation *foundation.IAsyncOperation, ended *completion,
) (over bool, err error) {
	over, err = ended.wait(ctx, func() {
		logger().Debug("canceling an operation", "operation", name, "reason", ctx.Err())
		cancelOperation(name, operation)
	}, cancelTimeout)
	if !over {
		logger().Debug("abandoning an operation which didn't end", "operation", name, "grace", cancelTimeout)
	}

	return over, err
}

// operationError tells why an ended operation has no result.
func operationError(name string, operation *foundation.IAsyncOperation) error {
	info, err := asyncInfo(name, operation)
	if err != nil {
		return err
	}
	defer info.Release()

	status, err := info.GetStatus()
	if err != nil {
		return windowsError(name, err)
	}
	if status == foundation.AsyncStatusCompleted {
		return nil
	}
	result, err := info.GetErrorCode()
	if err != nil {
		return windowsError(name, err)
	}
	code := uint32(result.Value) //nolint:gosec // The bits of an HRESULT.
	logger().Debug("operation failed", "operation", name, "status", status, "hresult", fmt.Sprintf("0x%08X", code))
	if code == 0 {
		return fmt.Errorf("the operation ended with status %d", status)
	}

	return hresultError(code)
}

// await waits for the operation to succeed. If ctx ends first, the operation is
// canceled.
func await(ctx context.Context, name string, operation *foundation.IAsyncOperation, signature string) error {
	ended, err := startOperation(name, operation, signature)
	if err != nil {
		return err
	}
	if _, err := waitOperation(ctx, name, operation, ended); err != nil {
		return err
	}

	return operationError(name, operation)
}

// runOperation starts an operation and waits until it has a result. The caller
// releases the operation.
func runOperation(
	ctx context.Context, name, signature string, start func() (*foundation.IAsyncOperation, error),
) (*foundation.IAsyncOperation, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	operation, err := start()
	if err != nil {
		return nil, windowsError(name, err)
	}
	if err := await(ctx, name, operation, signature); err != nil {
		operation.Release()

		return nil, err
	}

	return operation, nil
}

// awaitObject runs an operation and returns its result, which the caller
// releases. The result may be nil.
func awaitObject(
	ctx context.Context, name, signature string, start func() (*foundation.IAsyncOperation, error),
) (unsafe.Pointer, error) {
	operation, err := runOperation(ctx, name, signature, start)
	if err != nil {
		return nil, err
	}
	defer operation.Release()
	result, err := operation.GetResults()

	return result, windowsError(name, err)
}

// awaitEnum runs an operation whose result is an enumeration. The generated
// GetResults would put the number into a pointer, which the Go runtime rejects.
func awaitEnum(
	ctx context.Context, name, signature string, start func() (*foundation.IAsyncOperation, error),
) (int32, error) {
	operation, err := runOperation(ctx, name, signature, start)
	if err != nil {
		return 0, err
	}
	defer operation.Release()

	var value int32
	result, _, _ := syscall.SyscallN(
		operation.VTable().GetResults,
		uintptr(unsafe.Pointer(operation)), //nolint:gosec // A COM call.
		uintptr(unsafe.Pointer(&value)),    //nolint:gosec // A COM call.
	)
	if result != 0 {
		return 0, windowsError(name, ole.NewError(result))
	}

	return value, nil
}
