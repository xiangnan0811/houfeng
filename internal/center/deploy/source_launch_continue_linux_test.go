//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSourceLaunchClassifyReplayBoundaries(t *testing.T) {
	p := sourceLaunchPredecessor{Revision: 7, RuntimeRole: composeRuntimeRole, WorkerRole: composeDeletionWorkerRole, CenterBinding: []byte("old-center"), ProcessorBinding: []byte("old-processor")}
	target := composeBirthLaunchPair{centerBytes: []byte("new-center"), processorBytes: []byte("new-processor")}
	old := composeBirthLaunchRegistry{revision: 7, opened: true, runtimeRole: p.RuntimeRole, workerRole: p.WorkerRole, centerBytes: p.CenterBinding, processorBytes: p.ProcessorBinding}
	newReg := composeBirthLaunchRegistry{revision: 8, runtimeRole: p.RuntimeRole, workerRole: p.WorkerRole, centerBytes: target.centerBytes, processorBytes: target.processorBytes}
	cases := []struct {
		name                     string
		reg                      composeBirthLaunchRegistry
		prepared, co, po, ct, pt bool
		want                     sourceLaunchPhase
	}{
		{"original open", old, false, true, true, false, false, sourceLaunchOldOpen},
		{"original closed", func() composeBirthLaunchRegistry { r := old; r.opened = false; return r }(), true, true, true, false, false, sourceLaunchOldClosed},
		{"old mixed files", old, true, true, false, false, true, sourceLaunchInvalid},
		{"target before preparation", newReg, false, true, true, false, false, sourceLaunchInvalid},
		{"target closed old files", newReg, true, true, true, false, false, sourceLaunchTargetClosed},
		{"target closed split files", newReg, true, false, true, true, false, sourceLaunchTargetClosed},
		{"target closed complete", newReg, true, false, false, true, true, sourceLaunchTargetClosed},
		{"missing file", newReg, true, false, false, true, false, sourceLaunchInvalid},
		{"open target", func() composeBirthLaunchRegistry { r := newReg; r.opened = true; return r }(), true, false, false, true, true, sourceLaunchInvalid},
		{"wrong revision", func() composeBirthLaunchRegistry { r := newReg; r.revision++; return r }(), true, false, false, true, true, sourceLaunchInvalid},
		{"wrong role", func() composeBirthLaunchRegistry { r := newReg; r.runtimeRole = "other"; return r }(), true, false, false, true, true, sourceLaunchInvalid},
		{"wrong registry bytes", func() composeBirthLaunchRegistry { r := newReg; r.centerBytes = []byte("unknown"); return r }(), true, false, false, true, true, sourceLaunchInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceLaunchClassify(&tc.reg, p, target, tc.prepared, tc.co, tc.po, tc.ct, tc.pt); got != tc.want {
				t.Fatalf("phase = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSourceLaunchPreparationIsCanonicalAndNeverReplaced(t *testing.T) {
	config, dir := launchIntentTestDirectory(t)
	p := sourceLaunchPreparation{Version: 1, RecoveryID: "rid", IntentSHA256: strings.Repeat("a", 64), EnrollmentSHA256: strings.Repeat("b", 64), Revision: 2, Center: []byte("center"), Processor: []byte("processor")}
	if err := sourceLaunchPublishPreparation(dir, config, p); err != nil {
		t.Fatal(err)
	}
	_, body, ok, err := sourceLaunchReadPreparation(dir, "rid")
	want, _ := json.Marshal(p)
	if err != nil || !ok || !bytes.Equal(body, want) {
		t.Fatalf("preparation read: %v", err)
	}
	changed := p
	changed.Center = []byte("other")
	if err := sourceLaunchPublishPreparation(dir, config, changed); err == nil {
		t.Fatal("replaced existing preparation")
	}
	_, after, ok, err := sourceLaunchReadPreparation(dir, "rid")
	if err != nil || !ok || !bytes.Equal(after, want) {
		t.Fatal("rejected publication changed preparation")
	}
	path := filepath.Join(filepath.Dir(config), "fences", "rid.launch-preparation")
	if err := os.WriteFile(path, append(want, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sourceLaunchReadPreparation(dir, "rid"); err == nil {
		t.Fatal("accepted noncanonical preparation")
	}
}

func TestSourceLaunchExistingJournalDoesNotCreateOrRepair(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "source-authority.json")
	if fd, err := sourceLaunchOpenExistingJournal(config); err == nil {
		unix.Close(fd)
		t.Fatal("created missing journal")
	}
	if _, err := os.Stat(filepath.Join(root, "fences")); !os.IsNotExist(err) {
		t.Fatal("missing journal was created")
	}
	_, dir := launchIntentTestDirectory(t)
	fd, err := unix.Openat(dir, "rid.launch-intent", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(fd)
	if err := unix.Linkat(dir, "rid.launch-intent", dir, ".tmp-test", 0); err != nil {
		t.Fatal(err)
	}
	if sourceLaunchNoJournalRepair(dir, "rid") == nil {
		t.Fatal("accepted journal requiring repair")
	}
	var stat unix.Stat_t
	if unix.Fstatat(dir, ".tmp-test", &stat, 0) != nil || stat.Nlink != 2 {
		t.Fatal("observation repaired an unsealed journal")
	}
}
