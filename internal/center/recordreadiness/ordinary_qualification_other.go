//go:build !linux

package recordreadiness

import (
	"context"
	"errors"
)

// OrdinaryQualification is unavailable without the Linux local-store proof.
type OrdinaryQualification struct{}

func (*OrdinaryQualification) Installed() bool { return false }

// Observe fails closed on platforms without the Linux local-store proof.
func (*OrdinaryQualification) Observe(context.Context) ([32]byte, error) {
	return [32]byte{}, errors.New("ordinary local qualification unavailable")
}
