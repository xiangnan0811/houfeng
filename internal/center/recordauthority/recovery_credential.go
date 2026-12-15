package recordauthority

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"houfeng/internal/center/sourceretirement"
)

const (
	composeRecoveryCredentialFilename = "source-recovery-credential.json"
	composeRecoveryCredentialDomain   = "HOUFENG-COMPOSE-SOURCE-RECOVERY-CREDENTIAL-V1"
)

// ComposeRecoveryCredentialBinding ties the rotated authority login to one
// exact source generation and to the APP and W2 facts checked before renewal.
// Its physical APP epoch is independent of the signed membership epoch.
type ComposeRecoveryCredentialBinding struct {
	RecoveryID          string                          `json:"recovery_id"`
	Generation          uint64                          `json:"generation"`
	Application         sourceretirement.DomainIdentity `json:"application"`
	Witness             sourceretirement.DomainIdentity `json:"witness"`
	ApplicationManifest [32]byte                        `json:"application_manifest"`
	CredentialManifest  [32]byte                        `json:"credential_manifest"`
}

type composeRecoveryCredentialBody struct {
	Version         uint8                            `json:"version"`
	DeploymentID    string                           `json:"deployment_id"`
	MembershipEntry string                           `json:"membership_entry"`
	Binding         ComposeRecoveryCredentialBinding `json:"binding"`
	Password        string                           `json:"password"`
}

type signedComposeRecoveryCredential struct {
	Body      composeRecoveryCredentialBody `json:"body"`
	Signature string                        `json:"signature"`
}

var (
	composeRecoveryID       = regexp.MustCompile(`^[a-z0-9_-]{1,128}$`)
	composeRecoveryDomainID = regexp.MustCompile(`^rd-[0-9a-f]{64}$`)
	composeRecoveryDBName   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	composeRecoveryPassword = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func validComposeRecoveryDomain(identity sourceretirement.DomainIdentity) bool {
	if !composeRecoveryDomainID.MatchString(identity.ID) || !composeRecoveryDBName.MatchString(identity.DatabaseName) ||
		identity.DatabaseOID == 0 || identity.Epoch == 0 || identity.Epoch > math.MaxInt64 {
		return false
	}
	system, err := strconv.ParseUint(identity.SystemIdentifier, 10, 64)
	return err == nil && system != 0 && strconv.FormatUint(system, 10) == identity.SystemIdentifier
}

func composeRecoveryCredentialFor(state VerifiedComposeState, binding ComposeRecoveryCredentialBinding, password string) (composeRecoveryCredentialBody, error) {
	if state.verifiedMembershipRotation == nil || !composeRecoveryID.MatchString(binding.RecoveryID) ||
		binding.Generation < 2 || binding.Generation > math.MaxInt64 ||
		!validComposeRecoveryDomain(binding.Application) || binding.Application.Epoch < 2 ||
		!validComposeRecoveryDomain(binding.Witness) || binding.Application.ID == binding.Witness.ID ||
		binding.Application.SystemIdentifier == binding.Witness.SystemIdentifier ||
		binding.ApplicationManifest == [32]byte{} || binding.CredentialManifest == [32]byte{} ||
		!composeRecoveryPassword.MatchString(password) || password == state.databasePassword {
		return composeRecoveryCredentialBody{}, ErrComposeStateInvalid
	}
	return composeRecoveryCredentialBody{
		Version:         1,
		DeploymentID:    string(state.DeploymentID),
		MembershipEntry: hex.EncodeToString(state.verifiedMembershipRotation.NextWitnessedLedgerHash[:]),
		Binding:         binding,
		Password:        password,
	}, nil
}

// PersistComposeRecoveryCredential publishes the exact authority credential
// selected by the recovery coordinator. It preserves the signed genesis and
// membership files and refuses to replace a conflicting recovery credential.
func PersistComposeRecoveryCredential(root string, binding ComposeRecoveryCredentialBinding, password string) error {
	state, err := LoadComposeState(root)
	if err != nil {
		return err
	}
	if err := VerifyActivationReceipt(root, state); err != nil {
		return err
	}
	if err := VerifyMembershipRotationReceipt(root, state); err != nil {
		return err
	}
	body, err := composeRecoveryCredentialFor(state, binding, password)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, composeStatePrivateDirectory)
	key, err := loadComposeAuthorityKey(dir)
	if err != nil {
		return err
	}
	digest := composeDigestV1(composeRecoveryCredentialDomain, mustComposeCanonicalJSON(body))
	entry := signedComposeRecoveryCredential{Body: body, Signature: base64.RawStdEncoding.EncodeToString(ed25519.Sign(key, digest[:]))}
	raw := append(mustComposeCanonicalJSON(entry), '\n')
	if err := publishComposePrivateFile(dir, composeRecoveryCredentialFilename, raw); err != nil {
		return ErrComposeStateInvalid
	}
	observed, err := LoadComposeState(root)
	if err != nil || observed.recoveryCredential == nil || *observed.recoveryCredential != body {
		return ErrComposeStateInvalid
	}
	return nil
}

func loadComposeRecoveryCredential(root string, state VerifiedComposeState, publicKey ed25519.PublicKey) (VerifiedComposeState, error) {
	name := filepath.Join(root, composeStatePrivateDirectory, composeRecoveryCredentialFilename)
	if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
		return state, nil
	} else if err != nil {
		return VerifiedComposeState{}, ErrComposeStateInvalid
	}
	raw, err := readBoundedComposeStateFile(name, composeMaximumLedgerBytes, 0o600)
	if err != nil || len(raw) == 0 || raw[len(raw)-1] != '\n' {
		return VerifiedComposeState{}, ErrComposeStateInvalid
	}
	var entry signedComposeRecoveryCredential
	decoder := json.NewDecoder(bytes.NewReader(raw[:len(raw)-1]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entry); err != nil || !bytes.Equal(append(mustComposeCanonicalJSON(entry), '\n'), raw) {
		return VerifiedComposeState{}, ErrComposeStateInvalid
	}
	body, err := composeRecoveryCredentialFor(state, entry.Body.Binding, entry.Body.Password)
	if err != nil || body != entry.Body {
		return VerifiedComposeState{}, ErrComposeStateInvalid
	}
	digest := composeDigestV1(composeRecoveryCredentialDomain, mustComposeCanonicalJSON(body))
	signature, err := base64.RawStdEncoding.DecodeString(entry.Signature)
	if err != nil || entry.Signature != base64.RawStdEncoding.EncodeToString(signature) || !ed25519.Verify(publicKey, digest[:], signature) {
		return VerifiedComposeState{}, ErrComposeStateInvalid
	}
	state.recoveryCredential = &body
	return state, nil
}
