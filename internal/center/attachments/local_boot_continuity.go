package attachments

const ComposeLocalBootContinuityPath = "/run/houfeng-local-boot-continuity.json"

// LocalBootContinuity identifies the one authorized transition of an ordinary
// local namespace from its recorded boot to the current physical boot.
type LocalBootContinuity struct {
	PreviousBootID string `json:"previous_boot_id"`
	CurrentBootID  string `json:"current_boot_id"`
	MarkerSHA256   string `json:"marker_sha256"`
}

func (proof LocalBootContinuity) Valid() bool {
	return validBootUUID(proof.PreviousBootID) && validBootUUID(proof.CurrentBootID) &&
		proof.PreviousBootID != proof.CurrentBootID && len(proof.MarkerSHA256) == 64 && lowercaseHex(proof.MarkerSHA256)
}

func validBootUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := range len(value) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if value[i] != '-' {
				return false
			}
		} else if !lowercaseHex(value[i : i+1]) {
			return false
		}
	}
	return true
}

func lowercaseHex(value string) bool {
	for i := range len(value) {
		c := value[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
