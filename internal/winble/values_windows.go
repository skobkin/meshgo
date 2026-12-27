package winble

import (
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"github.com/saltosystems/winrt-go/windows/foundation/collections"
	"github.com/saltosystems/winrt-go/windows/storage/streams"
)

// guidVectorAt reads an element of IVector<GUID>. The generated GetAt has room
// for a pointer only, but this one writes 16 bytes.
func guidVectorAt(vector *collections.IVector, index uint32) (syscall.GUID, error) {
	var value syscall.GUID
	result, _, _ := syscall.SyscallN(
		vector.VTable().GetAt,
		uintptr(unsafe.Pointer(vector)), //nolint:gosec // A COM call.
		uintptr(index),
		uintptr(unsafe.Pointer(&value)), //nolint:gosec // A COM call.
	)
	if result != 0 {
		return syscall.GUID{}, ole.NewError(result)
	}

	return value, nil
}

func uuidText(value syscall.GUID) string {
	return formatUUID(value.Data1, value.Data2, value.Data3, value.Data4)
}

// protocolErrorResult is a GATT result which may carry an ATT error code.
type protocolErrorResult interface {
	GetProtocolError() (*foundation.IReference, error)
}

// attCode reads the ATT error code of a result, or nil if it has none. The
// generated GetValue would put the byte into a pointer.
func attCode(result protocolErrorResult) *uint8 {
	reference, err := result.GetProtocolError()
	if err != nil || reference == nil {
		_ = windowsError("read the protocol error", err)

		return nil
	}
	defer reference.Release()

	// IReference<UInt8> writes one byte.
	var value uint8
	code, _, _ := syscall.SyscallN(
		reference.VTable().GetValue,
		uintptr(unsafe.Pointer(reference)), //nolint:gosec // A COM call.
		uintptr(unsafe.Pointer(&value)),    //nolint:gosec // A COM call.
	)
	if code != 0 {
		_ = windowsError("read the ATT code", ole.NewError(code))

		return nil
	}

	return &value
}

// resultError explains the status of a GATT result with explain, which is
// gattError or gattDiscoveryError.
func resultError(
	name string, explain func(gattStatus, *uint8) error, status int32, result protocolErrorResult,
) error {
	var code *uint8
	if gattStatus(status) == gattProtocolError {
		code = attCode(result)
	}
	if status != int32(gattSuccess) {
		log := logger().With("operation", name, "gatt_status", status)
		if code != nil {
			log = log.With("att_code", *code)
		}
		log.Debug("GATT operation failed")
	}

	return explain(gattStatus(status), code)
}

func bufferBytes(buffer *streams.IBuffer) ([]byte, error) {
	if buffer == nil {
		return []byte{}, nil
	}
	length, err := buffer.GetLength()
	// The generated ReadBytes panics for no bytes.
	if err != nil || length == 0 {
		return []byte{}, windowsError("read a buffer", err)
	}
	reader, err := streams.DataReaderFromBuffer(buffer)
	if err != nil {
		return nil, windowsError("read a buffer", err)
	}
	defer reader.Release()
	value, err := reader.ReadBytes(length)

	return value, windowsError("read a buffer", err)
}

// newBuffer copies value into a buffer which the caller releases.
func newBuffer(value []byte) (*streams.IBuffer, error) {
	writer, err := streams.NewDataWriter()
	if err != nil {
		return nil, windowsError("create a buffer", err)
	}
	defer func() {
		_ = writer.Close()
		writer.Release()
	}()
	// The generated WriteBytes panics for no bytes.
	if len(value) > 0 {
		if err := writer.WriteBytes(uint32(len(value)), value); err != nil { //nolint:gosec // Packets are small.
			return nil, windowsError("create a buffer", err)
		}
	}
	buffer, err := writer.DetachBuffer()

	return buffer, windowsError("create a buffer", err)
}
