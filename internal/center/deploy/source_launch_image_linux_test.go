//go:build linux

package deploy

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"testing"
)

func sourceLaunchTestArchive(t *testing.T, headers []*tar.Header, bodies [][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	for i, header := range headers {
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(bodies[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSourceLaunchArchiveDigestBindsExecutableBytes(t *testing.T) {
	name := "houfeng-center"
	body := []byte("the image executable bytes")
	archive := sourceLaunchTestArchive(t, []*tar.Header{{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))}}, [][]byte{body})
	got, err := sourceLaunchArchiveDigest(bytes.NewReader(archive), name, false)
	if err != nil || got != sha256.Sum256(body) {
		t.Fatalf("valid archive: digest=%x error=%v", got, err)
	}
	substitute := []byte("the image executable byteS")
	altered := sourceLaunchTestArchive(t, []*tar.Header{{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(substitute))}}, [][]byte{substitute})
	changed, err := sourceLaunchArchiveDigest(bytes.NewReader(altered), name, false)
	if err != nil || changed == got || changed != sha256.Sum256(substitute) {
		t.Fatalf("substituted bytes: digest=%x error=%v", changed, err)
	}
}

func TestSourceLaunchArchiveDigestRejectsInvalidArchive(t *testing.T) {
	name := "houfeng-center"
	body := []byte("executable")
	header := func() *tar.Header {
		return &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))}
	}
	valid := sourceLaunchTestArchive(t, []*tar.Header{header()}, [][]byte{body})
	wrongName := header()
	wrongName.Name = "houfeng-content-processor"
	symlink := &tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: "other", Mode: 0o755}
	noExecute := header()
	noExecute.Mode = 0o644
	setid := header()
	setid.Mode = 0o4755
	empty := header()
	empty.Size = 0
	extra := &tar.Header{Name: "extra", Typeflag: tar.TypeReg, Mode: 0o755, Size: 1}
	pax := header()
	pax.PAXRecords = map[string]string{"comment": "unexpected metadata"}
	badChecksum := bytes.Clone(valid)
	badChecksum[0] ^= 1
	trailing := append(bytes.Clone(valid), 1)
	cases := map[string][]byte{
		"missing":             nil,
		"substituted name":    sourceLaunchTestArchive(t, []*tar.Header{wrongName}, [][]byte{body}),
		"symlink":             sourceLaunchTestArchive(t, []*tar.Header{symlink}, [][]byte{nil}),
		"not executable":      sourceLaunchTestArchive(t, []*tar.Header{noExecute}, [][]byte{body}),
		"setid":               sourceLaunchTestArchive(t, []*tar.Header{setid}, [][]byte{body}),
		"empty":               sourceLaunchTestArchive(t, []*tar.Header{empty}, [][]byte{nil}),
		"second entry":        sourceLaunchTestArchive(t, []*tar.Header{header(), extra}, [][]byte{body, []byte("x")}),
		"extended metadata":   sourceLaunchTestArchive(t, []*tar.Header{pax}, [][]byte{body}),
		"malformed checksum":  badChecksum,
		"truncated contents":  valid[:512+len(body)-1],
		"missing end markers": valid[:1024],
		"trailing garbage":    trailing,
	}
	for label, data := range cases {
		t.Run(label, func(t *testing.T) {
			if _, err := sourceLaunchArchiveDigest(bytes.NewReader(data), name, false); err == nil {
				t.Fatal("accepted invalid image archive")
			}
		})
	}
	if _, err := sourceLaunchArchiveDigest(bytes.NewReader(valid), "../houfeng-center", false); err == nil {
		t.Fatal("accepted arbitrary executable path")
	}
}

func TestSourceLaunchArchiveChecksServiceExecutePermission(t *testing.T) {
	for _, test := range []struct {
		name        string
		executable  string
		uid, gid    int
		mode        int64
		wantAllowed bool
	}{
		{"stock admin", "houfeng-record-platform-admin", 10001, 10001, 0o755, true},
		{"private admin", "houfeng-record-platform-admin", 10001, 10001, 0o700, false},
		{"admin supplementary group", "houfeng-record-platform-admin", 10001, 10001, 0o750, true},
		{"namespace cannot execute authority-owned admin", "houfeng-record-platform-admin", 10002, 10002, 0o750, false},
		{"namespace can use its own group", "houfeng-record-platform-admin", 10002, 10001, 0o750, true},
		{"admin owner denied despite group", "houfeng-record-platform-admin", 10002, 10001, 0o650, false},
		{"center owner", "houfeng-center", 10001, 10001, 0o700, true},
		{"processor cannot use authority group", "houfeng-content-processor", 0, 10002, 0o750, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := []byte("executable")
			header := &tar.Header{Name: test.executable, Typeflag: tar.TypeReg, Mode: test.mode, Uid: test.uid, Gid: test.gid, Size: int64(len(body))}
			archive := sourceLaunchTestArchive(t, []*tar.Header{header}, [][]byte{body})
			got, err := sourceLaunchArchiveDigest(bytes.NewReader(archive), test.executable, true)
			if (err == nil) != test.wantAllowed || (test.wantAllowed && got != sha256.Sum256(body)) {
				t.Fatalf("runtime archive digest=%x error=%v, want allowed %v", got, err, test.wantAllowed)
			}
		})
	}
}
