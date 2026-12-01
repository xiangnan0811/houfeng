//go:build !linux

package hostsample

import "errors"

func selectNetworkInterface(string) (string, int, error) {
	return "", 0, errors.New("network accounting unavailable")
}
