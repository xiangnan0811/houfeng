//go:build linux

package deploy

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceActivationJournalExactReplay(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	rid := "activation-replay"
	evidence := SourceActivationEvidence{
		Request:       ComposeOfflineFenceRequest{RecoveryID: rid, WorkingDirectory: work},
		RequestSHA256: strings.Repeat("1", 64),
		ImageID:       "sha256:" + strings.Repeat("2", 64),
		Revision:      4,
		ReaderURL:     "postgres://reader:private-password@witness/db",
	}
	manifest := strings.Repeat("3", 64)
	plan := struct {
		Database string `json:"database"`
	}{Database: "sealed-original"}
	body, digest, err := sourceActivationIntentBody(evidence, manifest, plan)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("private-password")) {
		t.Fatal("reader credential persisted in intent")
	}

	err = ordinaryWithControllerLock(context.Background(), work, func() error {
		journal, err := sourceActivationOpenJournal(work, rid)
		if err != nil {
			return err
		}
		defer journal.close()
		if err := journal.publish("intent.json", body); err != nil {
			return err
		}
		if err := journal.receipt("exposed.json", digest); err != nil {
			return err
		}
		return journal.receipt("complete.json", digest)
	})
	if err != nil {
		t.Fatalf("first publication: %v", err)
	}

	err = ordinaryWithControllerLock(context.Background(), work, func() error {
		journal, err := sourceActivationOpenJournal(work, rid)
		if err != nil {
			return err
		}
		defer journal.close()
		if err := journal.publish("intent.json", body); err != nil {
			return err
		}
		for _, name := range []string{"exposed.json", "complete.json"} {
			ok, err := journal.hasReceipt(name, digest)
			if err != nil || !ok {
				t.Fatalf("missing replay receipt %s", name)
			}
		}
		changed := evidence
		changed.RequestSHA256 = strings.Repeat("4", 64)
		foreign, _, err := sourceActivationIntentBody(changed, manifest, plan)
		if err != nil {
			return err
		}
		if journal.publish("intent.json", foreign) == nil {
			t.Fatal("changed request replaced immutable intent")
		}
		changed = evidence
		changed.ReaderURL = "postgres://reader:other-password@witness/db"
		foreign, _, err = sourceActivationIntentBody(changed, manifest, plan)
		if err != nil || journal.publish("intent.json", foreign) == nil {
			t.Fatal("changed reader accepted on replay")
		}
		foreign, _, err = sourceActivationIntentBody(evidence, manifest, struct {
			Database string `json:"database"`
		}{Database: "different-topology"})
		if err != nil || journal.publish("intent.json", foreign) == nil {
			t.Fatal("changed Docker topology accepted on replay")
		}
		if _, err := journal.hasReceipt("exposed.json", strings.Repeat("5", 64)); err == nil {
			t.Fatal("foreign intent accepted exposure receipt")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	info, err := os.Stat(filepath.Join(work, "source-activation", rid, "intent.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("intent is not root-private")
	}
}
