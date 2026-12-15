//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSourceBackupEnrollmentRejectsAmbiguousInput(t *testing.T) {
	body, err := json.Marshal(sourceBackupEnrollment{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceBackupDecodeEnrollment(body); err != nil {
		t.Fatalf("complete original request rejected: %v", err)
	}
	cases := [][]byte{
		bytes.Replace(body, []byte(`"config_path":""`), []byte(`"config_path":"","config_path":"other"`), 1),
		bytes.Replace(body, []byte(`"database_oid":0`), []byte(`"Database_OID":0`), 1),
		bytes.Replace(body, []byte(`"producer":{"principal":"","password":""}`), []byte(`"producer":{"principal":""}`), 1),
		append(append([]byte(nil), body...), []byte(` {}`)...),
		body[:len(body)-1],
	}
	for _, malformed := range cases {
		if bytes.Equal(malformed, body) {
			t.Fatal("test did not alter input")
		}
		if _, err := sourceBackupDecodeEnrollment(malformed); err == nil {
			t.Fatalf("accepted malformed request: %s", malformed)
		}
	}
}
