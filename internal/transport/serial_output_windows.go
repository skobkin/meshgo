package transport

// openSerialOutput returns nothing: a second handle can't be opened on Windows,
// and writes through the library's port can be aborted there.
func openSerialOutput(string) (serialOutput, error) {
	return nil, nil
}
