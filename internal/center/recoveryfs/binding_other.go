//go:build !linux || (!amd64 && !arm64)

package recoveryfs

import "errors"

// Capture is unavailable outside supported Linux architectures.
func Capture(fd int) (Binding, error) {
	return Binding{}, errors.New("recovery filesystem identity is unsupported on this platform")
}

// Check fails closed outside supported Linux architectures.
func (b Binding) Check(fd int, recordedDev uint64) error {
	return errors.New("recovery filesystem identity is unsupported on this platform")
}
