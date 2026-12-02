//go:build !linux

package attachments

func ReadComposeLocalBootContinuity() (LocalBootContinuity, error) {
	return LocalBootContinuity{}, ErrInvalidBlobStoreConfig
}
