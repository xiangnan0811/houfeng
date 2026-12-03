//go:build !linux

package attachments

func ReadComposeLocalBootContinuity() (LocalBootContinuity, error) {
	return LocalBootContinuity{}, ErrInvalidBlobStoreConfig
}

func LiveLocalBootID() (string, error) { return "", ErrInvalidBlobStoreConfig }

func ReadManagedLocalBootAdmission(string) (ManagedLocalBootAdmission, error) {
	return ManagedLocalBootAdmission{}, ErrInvalidBlobStoreConfig
}

func ReadManagedLocalBootReady(string) (ManagedLocalBootReady, error) {
	return ManagedLocalBootReady{}, ErrInvalidBlobStoreConfig
}

func readManagedLocalBootRuntimeProtected(string, string, string, string) (ManagedLocalBootAdmission, error) {
	return ManagedLocalBootAdmission{}, ErrInvalidBlobStoreConfig
}
