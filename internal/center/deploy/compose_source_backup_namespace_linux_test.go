//go:build linux

package deploy

import (
	"strings"
	"testing"
)

func TestSourceBackupDigestRequiresCanonicalSHA256(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	if _, err := sourceBackupDigest(valid); err != nil {
		t.Fatalf("valid SHA-256 rejected: %v", err)
	}
	for _, value := range []string{"", strings.Repeat("ab", 31), strings.Repeat("AB", 32), strings.Repeat("zz", 32), valid + "00"} {
		if _, err := sourceBackupDigest(value); err == nil {
			t.Fatalf("accepted invalid SHA-256 %q", value)
		}
	}
}
