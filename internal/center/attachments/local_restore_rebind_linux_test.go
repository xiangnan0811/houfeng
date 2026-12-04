//go:build linux

package attachments

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRebindCopiedLocalNamespace(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("copied managed object")
	version, err := source.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if output, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, output)
	}
	old := source.Namespace()
	old.RootPath = root
	anchor := source.repository.anchors[version.Key]
	copied, err := InspectCopiedLocalNamespace(ctx, old, []LocalAnchor{anchor}, []ObjectVersion{version})
	if err != nil {
		t.Fatal(err)
	}
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	current, err := RebindCopiedLocalNamespace(ctx, old, incarnation, request)
	if err != nil {
		t.Fatal(err)
	}
	if current.NamespaceID != old.NamespaceID || current.IncarnationID != incarnation || current.RequestID != request || current.MarkerDigest == old.MarkerDigest || current.RootInode == old.RootInode {
		t.Fatalf("unexpected recovered identity: %#v", current)
	}
	current.AdmissionState = "active"
	copied[0].IncarnationID = incarnation
	if err := InspectRestoredLocalNamespace(ctx, current, copied, []ObjectVersion{version}); err != nil {
		t.Fatal(err)
	}
	wrong := copied[0]
	wrong.Inode++
	if err := InspectRestoredLocalNamespace(ctx, current, []LocalAnchor{wrong}, []ObjectVersion{version}); err == nil {
		t.Fatal("restored inventory accepted wrong anchor inode")
	}
	repository := &localBlobTestRepository{namespace: current, anchors: map[string]LocalAnchor{version.Key: copied[0]}}
	opened, err := NewLocalBlobStore(ctx, root, repository)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if err := opened.WithKeyGuard(ctx, version.Key, func(context.Context, *LocalKeyGuard) error { return nil }); err != nil {
		t.Fatal(err)
	}
	reader, err := opened.Open(ctx, version, FullByteRange())
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	closeErr := reader.Close()
	if err != nil || closeErr != nil || !bytes.Equal(got, content) {
		t.Fatalf("read copied content: %q, %v, %v", got, err, closeErr)
	}
}
