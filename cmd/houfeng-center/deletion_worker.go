package main

import (
	"context"
	"fmt"
	"log/slog"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
)

// Only the ordinary Compose graph supplies this fixed signal. A protected
// source or birth launch must never expose the continuation service.
func deletionWorkerWired(signal string, backend attachments.BackendKind, launch recordbirth.LaunchBinding) bool {
	return signal == "true" && (backend == attachments.BackendKindLocal || backend == attachments.BackendKindS3) &&
		launch.ProcessKind == "center" && launch.DeploymentID != "" &&
		launch.SourceGeneration == 0 && !launch.BirthInstalled
}

type comparisonHealthServer struct {
	binding deletionworker.Binding
	probe   deletionworker.Probe
}

func (server comparisonHealthServer) Run(ctx context.Context) error {
	if err := deletionworker.ServeComparison(ctx, server.binding, server.probe); err != nil && ctx.Err() == nil {
		slog.Error("comparison health channel unavailable")
	}
	return nil
}

type workerReadinessAdapter struct {
	descriptor recorddeletion.AdapterDescriptor
	binding    deletionworker.Binding
	strict     deletionworker.Probe
	read       func(context.Context, deletionworker.Binding, recorddeletion.AdapterName) (recorddeletion.AdapterHealthSnapshot, error)
}

func newWorkerReadinessAdapter(binding deletionworker.Binding, name recorddeletion.AdapterName, strict deletionworker.Probe) (recorddeletion.Adapter, error) {
	var surfaces []recorddeletion.SurfaceName
	switch name {
	case recorddeletion.AdapterNameRecordMarkdownClient:
		surfaces = recorddeletion.RecordMarkdownClientSurfaceNames()
	case recorddeletion.AdapterNameRecordComparison:
		surfaces = recorddeletion.RecordComparisonSurfaceNames()
	default:
		return nil, fmt.Errorf("unknown worker readiness adapter %q", name)
	}
	descriptor, err := recorddeletion.NewAdapterDescriptor(name, surfaces)
	if err != nil {
		return nil, err
	}
	return workerReadinessAdapter{descriptor: descriptor, binding: binding, strict: strict, read: deletionworker.ReadWorker}, nil
}

func (adapter workerReadinessAdapter) Descriptor() recorddeletion.AdapterDescriptor {
	return adapter.descriptor
}

func (adapter workerReadinessAdapter) HealthSnapshot(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
	if adapter.strict != nil {
		health, err := adapter.strict(ctx)
		if err != nil || health.Validate() != nil || !health.Healthy() {
			return health, err
		}
	}
	return adapter.read(ctx, adapter.binding, adapter.descriptor.Name())
}
