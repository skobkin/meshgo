package winble

import (
	"encoding/binary"
	"fmt"
	"net"
	"strings"
)

// parseAddress turns "AA:BB:CC:DD:EE:FF" into the number WinRT uses.
func parseAddress(address string) (uint64, error) {
	mac, err := net.ParseMAC(strings.TrimSpace(address))
	if err != nil || len(mac) != 6 {
		return 0, fmt.Errorf("invalid Bluetooth address %q", address)
	}
	var buffer [8]byte
	copy(buffer[2:], mac)

	return binary.BigEndian.Uint64(buffer[:]), nil
}

func formatAddress(value uint64) string {
	var buffer [8]byte
	binary.BigEndian.PutUint64(buffer[:], value)

	return strings.ToUpper(net.HardwareAddr(buffer[2:]).String())
}

// formatUUID formats the parts of a Windows GUID as a lower case UUID.
func formatUUID(data1 uint32, data2, data3 uint16, data4 [8]byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", data1, data2, data3, data4[:2], data4[2:])
}
