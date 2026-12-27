//go:build !windows

package mqttproxy

func isWindowsReset(error) bool { return false }

func isWindowsRefusal(error) bool { return false }
