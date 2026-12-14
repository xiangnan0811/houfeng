package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordreadiness"
)

func TestDeletionWorkerWiredOnlyForOrdinaryLaunch(t *testing.T) {
	ordinary := recordbirth.LaunchBinding{ProcessKind: "center", DeploymentID: "deployment"}
	for _, test := range []struct {
		name    string
		signal  string
		backend attachments.BackendKind
		launch  recordbirth.LaunchBinding
		want    bool
	}{
		{name: "ordinary local", signal: "true", backend: attachments.BackendKindLocal, launch: ordinary, want: true},
		{name: "historical", backend: attachments.BackendKindLocal, launch: ordinary},
		{name: "disabled", signal: "false", backend: attachments.BackendKindLocal, launch: ordinary},
		{name: "s3", signal: "true", backend: attachments.BackendKindS3, launch: ordinary, want: true},
		{name: "unknown backend", signal: "true", backend: "unknown", launch: ordinary},
		{name: "s3 source", signal: "true", backend: attachments.BackendKindS3, launch: recordbirth.LaunchBinding{ProcessKind: "center", DeploymentID: "deployment", SourceGeneration: 1}},
		{name: "s3 birth", signal: "true", backend: attachments.BackendKindS3, launch: recordbirth.LaunchBinding{ProcessKind: "center", DeploymentID: "deployment", BirthInstalled: true}},
		{name: "source", signal: "true", backend: attachments.BackendKindLocal, launch: recordbirth.LaunchBinding{ProcessKind: "center", DeploymentID: "deployment", SourceGeneration: 1}},
		{name: "birth", signal: "true", backend: attachments.BackendKindLocal, launch: recordbirth.LaunchBinding{ProcessKind: "center", DeploymentID: "deployment", BirthInstalled: true}},
		{name: "wrong process", signal: "true", backend: attachments.BackendKindLocal, launch: recordbirth.LaunchBinding{ProcessKind: "content-processor", DeploymentID: "deployment"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := deletionWorkerWired(test.signal, test.backend, test.launch); got != test.want {
				t.Fatalf("deletionWorkerWired() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestComparisonHealthServerLocalizesFailure(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	// An invalid binding deterministically fails before the listener starts.
	if err := (comparisonHealthServer{}).Run(context.Background()); err != nil {
		t.Fatalf("channel failure escaped to Center: %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "comparison health channel unavailable") {
		t.Fatalf("missing channel failure log: %q", got)
	}
}

func TestWorkerReadinessReflectsLiveStatusAndStrictComparison(t *testing.T) {
	var digest [32]byte
	digest[0] = 1
	healthy, err := recorddeletion.NewAdapterHealthSnapshot(true, 1, digest)
	if err != nil {
		t.Fatal(err)
	}
	unhealthy, err := recorddeletion.NewAdapterHealthSnapshot(false, 1, digest)
	if err != nil {
		t.Fatal(err)
	}
	binding := deletionworker.Binding{DeploymentID: "deployment", LaunchSHA256: digest}
	for _, test := range []struct {
		name       string
		wired      bool
		worker     recorddeletion.AdapterHealthSnapshot
		workerErr  error
		strict     recorddeletion.AdapterHealthSnapshot
		strictErr  error
		markdown   recordreadiness.CapabilityReason
		comparison recordreadiness.CapabilityReason
	}{
		{name: "absent wiring", markdown: recordreadiness.CapabilityReasonMissing, comparison: recordreadiness.CapabilityReasonMissing},
		{name: "live", wired: true, worker: healthy, strict: healthy, markdown: recordreadiness.CapabilityReasonPresent, comparison: recordreadiness.CapabilityReasonPresent},
		{name: "worker offline", wired: true, workerErr: errors.New("offline"), strict: healthy, markdown: recordreadiness.CapabilityReasonUnhealthy, comparison: recordreadiness.CapabilityReasonUnhealthy},
		{name: "worker unhealthy", wired: true, worker: unhealthy, strict: healthy, markdown: recordreadiness.CapabilityReasonUnhealthy, comparison: recordreadiness.CapabilityReasonUnhealthy},
		{name: "strict comparison unhealthy", wired: true, worker: healthy, strict: unhealthy, markdown: recordreadiness.CapabilityReasonPresent, comparison: recordreadiness.CapabilityReasonUnhealthy},
		{name: "strict comparison fails", wired: true, worker: healthy, strictErr: errors.New("invalid index"), markdown: recordreadiness.CapabilityReasonPresent, comparison: recordreadiness.CapabilityReasonUnhealthy},
	} {
		t.Run(test.name, func(t *testing.T) {
			var adapters []recorddeletion.Adapter
			if test.wired {
				for _, name := range []recorddeletion.AdapterName{recorddeletion.AdapterNameRecordMarkdownClient, recorddeletion.AdapterNameRecordComparison} {
					var strict deletionworker.Probe
					if name == recorddeletion.AdapterNameRecordComparison {
						strict = func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
							return test.strict, test.strictErr
						}
					}
					value, err := newWorkerReadinessAdapter(binding, name, strict)
					if err != nil {
						t.Fatal(err)
					}
					adapter := value.(workerReadinessAdapter)
					adapter.read = func(_ context.Context, got deletionworker.Binding, gotName recorddeletion.AdapterName) (recorddeletion.AdapterHealthSnapshot, error) {
						if got != binding || gotName != name {
							t.Fatalf("worker probe binding/name = %v/%v", got, gotName)
						}
						return test.worker, test.workerErr
					}
					adapters = append(adapters, adapter)
				}
			}
			registry, err := recordreadiness.NewRegistry(recordreadiness.RegistryInput{DeletionAdapters: adapters})
			if err != nil {
				t.Fatal(err)
			}
			matrix, err := registry.Evaluate(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if matrix.PermanentDelete() != recordreadiness.PermanentDeleteDisabled {
				t.Fatal("readiness must leave permanent delete disabled")
			}
			for _, row := range matrix.Rows() {
				var want recordreadiness.CapabilityReason
				switch row.Kind() {
				case recordreadiness.CapabilityDeletionRecordMarkdownClient:
					want = test.markdown
				case recordreadiness.CapabilityDeletionRecordComparison:
					want = test.comparison
				default:
					continue
				}
				if row.Reason() != want {
					t.Errorf("%s reason = %s, want %s", row.Kind(), row.Reason(), want)
				}
			}
		})
	}
}
