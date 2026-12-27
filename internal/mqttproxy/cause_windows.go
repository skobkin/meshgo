package mqttproxy

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Windows has its own numbers, which the usual ones don't match.
func isWindowsReset(err error) bool {
	return errors.Is(err, windows.WSAECONNRESET) || errors.Is(err, windows.WSAECONNABORTED) ||
		errors.Is(err, windows.ERROR_NETNAME_DELETED)
}

func isWindowsRefusal(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED) || errors.Is(err, windows.ERROR_CONNECTION_REFUSED)
}
