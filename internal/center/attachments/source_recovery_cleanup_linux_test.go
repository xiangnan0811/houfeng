//go:build linux

package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSourceRecoveryObservationUsesRegisteredDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "temporary")
	content := []byte("partial")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		t.Fatal(err)
	}
	registered := stat.Dev + 1
	observations := []LocalRecoveryObservation{{ObligationID: "obligation", Temporary: true, SizeBytes: int64(len(content)), SHA256: sha256.Sum256(content), Device: registered, Inode: stat.Ino}}
	obligation := WriteObligation{ID: "obligation", RecoveryObservations: &observations}
	if err := verifyRecoveredLocalObservation(context.Background(), int(file.Fd()), stat, registered, obligation, true); err != nil {
		t.Fatalf("registered observation rejected: %v", err)
	}
	observations[0].Device = stat.Dev
	if err := verifyRecoveredLocalObservation(context.Background(), int(file.Fd()), stat, registered, obligation, true); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("observation in live device domain accepted: %v", err)
	}
}

func TestSourceRecoveryPendingTemporaryCleanup(t *testing.T) {
	for _, tc := range []struct {
		name          string
		unobserved    bool
		changeBytes   bool
		foreignXattr  bool
		wantRejection bool
	}{
		{name: "copied partial inode"},
		{name: "unobserved name", unobserved: true},
		{name: "changed partial bytes", changeBytes: true, wantRejection: true},
		{name: "foreign materialization", foreignXattr: true, wantRejection: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := newTestLocalBlobStore(t, "", localBlobHooks{})
			content := []byte("complete source materialization")
			version, err := store.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
			if err != nil {
				t.Fatal(err)
			}
			id := strings.TrimPrefix(version.VersionID, "local-v2-")
			obligation := store.repository.writes[id]
			name := filepath.Join(store.root, "sha256", ".blob-tmp-"+id)
			partial := []byte("partial")
			if err := os.WriteFile(name, partial, 0600); err != nil {
				t.Fatal(err)
			}
			attribute := version.VersionID
			if tc.foreignXattr {
				attribute = "local-v2-foreign"
			}
			if err := unix.Setxattr(name, localMaterializationAttribute, []byte(attribute), 0); err != nil {
				t.Fatal(err)
			}
			var st unix.Stat_t
			if err := unix.Stat(name, &st); err != nil {
				t.Fatal(err)
			}
			observations := []LocalRecoveryObservation{}
			if !tc.unobserved {
				observations = append(observations, LocalRecoveryObservation{ObligationID: id, Temporary: true, SizeBytes: int64(len(partial)), SHA256: sha256.Sum256(partial), Device: st.Dev, Inode: st.Ino})
			}
			obligation.RecoveryObservations = &observations
			// The predecessor inode must never be compared with the copied inode.
			oldDevice, oldInode := st.Dev, st.Ino+1
			obligation.TemporaryDevice, obligation.TemporaryInode = &oldDevice, &oldInode
			if tc.changeBytes {
				if err := os.WriteFile(name, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err = store.WithKeyGuard(ctx, version.Key, func(ctx context.Context, guard *LocalKeyGuard) error {
				return store.removeKnownTemporary(ctx, guard, obligation, nil)
			})
			if tc.wantRejection {
				if !errors.Is(err, ErrLocalIdentityChanged) {
					t.Fatalf("cleanup error = %v", err)
				}
				if _, err := os.Stat(name); err != nil {
					t.Fatalf("rejected name was removed: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("temporary remains: %v", err)
			}
		})
	}
}

func TestSourceRecoveryPendingLinkedFinalCleanup(t *testing.T) {
	ctx := context.Background()
	store := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("linked recovered final")
	version, err := store.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(version.VersionID, "local-v2-")
	obligation := store.repository.writes[id]
	final := filepath.Join(store.root, version.Key)
	temporary := filepath.Join(store.root, "sha256", ".blob-tmp-"+id)
	if err := os.Link(final, temporary); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Stat(final, &st); err != nil {
		t.Fatal(err)
	}
	observation := LocalRecoveryObservation{ObligationID: id, Hardlinked: true, SizeBytes: int64(len(content)), SHA256: sha256.Sum256(content), Device: st.Dev, Inode: st.Ino}
	tempObservation := observation
	tempObservation.Temporary = true
	observations := []LocalRecoveryObservation{tempObservation, observation}
	obligation.RecoveryObservations = &observations
	snapshot := LocalCleanupSnapshot{Task: LocalCleanupTask{Key: version.Key}, Obligations: []WriteObligation{obligation}}
	err = store.WithKeyGuard(ctx, version.Key, func(ctx context.Context, guard *LocalKeyGuard) error {
		actual, device, inode, err := store.inspectCleanupFinal(ctx, guard, snapshot)
		if err != nil {
			return err
		}
		if actual == nil || *actual != version.VersionID || device != st.Dev || inode != st.Ino {
			t.Fatalf("unexpected final binding: %v %d %d", actual, device, inode)
		}
		if err := store.removeKnownTemporary(ctx, guard, obligation, nil); err != nil {
			return err
		}
		present := true
		size := int64(len(content))
		snapshot.Task.FinalIdentityBound = true
		snapshot.Task.FinalWasPresent = &present
		snapshot.Task.Version = actual
		snapshot.Task.Size = &size
		snapshot.Task.FinalDevice = &device
		snapshot.Task.FinalInode = &inode
		outcome, err := store.cleanupFinal(ctx, guard, snapshot, nil)
		if err == nil && outcome != "deleted" {
			t.Fatalf("cleanup outcome = %q", outcome)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{temporary, final} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cleanup left %s: %v", name, err)
		}
	}
}
