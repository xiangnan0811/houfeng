//go:build linux

package attachments

import (
	"context"
	"crypto/sha256"

	"golang.org/x/sys/unix"
)

// verifyRecoveredLocalObservation binds a present copied name to the physical
// observation made while the handoff held the namespace offline. An absent
// observation leaves the ordinary exact-name and xattr checks in force.
func verifyRecoveredLocalObservation(ctx context.Context, fd int, stat unix.Stat_t, registeredDevice uint64, obligation WriteObligation, temporary bool) error {
	if obligation.RecoveryObservations == nil {
		return nil
	}
	var observed *LocalRecoveryObservation
	for i := range *obligation.RecoveryObservations {
		entry := &(*obligation.RecoveryObservations)[i]
		if entry.ObligationID != obligation.ID {
			return ErrLocalIdentityChanged
		}
		if entry.Temporary == temporary {
			if observed != nil {
				return ErrLocalIdentityChanged
			}
			observed = entry
		}
	}
	if observed == nil {
		return nil
	}
	if observed.Device != registeredDevice || observed.Inode != stat.Ino || observed.SizeBytes != stat.Size {
		return ErrLocalIdentityChanged
	}
	// openVerified hashes a final object. A temporary can contain partial bytes,
	// so check its independently observed hash without treating it as a return.
	if !temporary {
		return nil
	}
	h := sha256.New()
	var buffer [32768]byte
	var offset int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := unix.Pread(fd, buffer[:], offset)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		_, _ = h.Write(buffer[:n])
		offset += int64(n)
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	if offset != observed.SizeBytes || digest != observed.SHA256 {
		return ErrLocalIdentityChanged
	}
	return nil
}
