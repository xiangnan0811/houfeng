//go:build linux

package deploy

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

// The original namespace remains part of the immutable intent across successors.
// Root is the host bind source; Namespace.RootPath is the database container path.
type ordinaryManagedBootBaseline struct {
	Root                string                          `json:"root"`
	BootDirectoryDevice uint64                          `json:"boot_directory_device"`
	BootDirectoryInode  uint64                          `json:"boot_directory_inode"`
	IdentityDir         string                          `json:"identity_dir"`
	Namespace           attachments.LocalNamespace      `json:"namespace"`
	DependencyRoots     *ordinaryManagedDependencyRoots `json:"dependency_roots"`
}

func ordinaryManagedBootDirectory(work string) string {
	return filepath.Join(work, "maintenance", "ordinary-boot")
}

func ordinaryPrepareManagedBootDirectory(work string) (uint64, uint64, error) {
	parent, err := ordinaryImageDirectories(filepath.Join(work, "maintenance"))
	if err != nil {
		return 0, 0, errOrdinaryUpgrade
	}
	defer func() {
		for _, d := range parent {
			_ = unix.Close(d.fd)
		}
	}()
	fd := parent[len(parent)-1].fd
	created := false
	if err := unix.Mkdirat(fd, "ordinary-boot", 0o755); err == nil {
		created = true
	} else if err != unix.EEXIST {
		return 0, 0, errOrdinaryUpgrade
	}
	child, err := unix.Openat2(fd, "ordinary-boot", &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: maintenanceGuardResolve})
	if err != nil {
		return 0, 0, errOrdinaryUpgrade
	}
	defer unix.Close(child)
	if created && (unix.Fchown(child, 0, 0) != nil || unix.Fchmod(child, 0o755) != nil || unix.Fsync(child) != nil || unix.Fsync(fd) != nil || !ordinaryImageRefreshDirectory(parent)) {
		return 0, 0, errOrdinaryUpgrade
	}
	var st, named unix.Stat_t
	if unix.Fstat(child, &st) != nil || unix.Fstatat(fd, "ordinary-boot", &named, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0o7777 != 0o755 || st.Uid != 0 || st.Gid != 0 || st.Nlink == 0 || st.Dev != named.Dev || st.Ino != named.Ino || !composeLaunchDirectoriesUnchanged(parent) {
		return 0, 0, errOrdinaryUpgrade
	}
	return uint64(st.Dev), st.Ino, nil
}

func ordinaryVerifyManagedBootDirectory(intent ordinaryUpgradeIntent) error {
	if !ordinaryManagedBootBaselineValid(intent.ManagedBoot) {
		return errOrdinaryUpgrade
	}
	dirs, err := ordinaryImageDirectories(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, d := range dirs {
			_ = unix.Close(d.fd)
		}
	}()
	st := dirs[len(dirs)-1].before
	if st.Uid != 0 || st.Gid != 0 || st.Mode&0o7777 != 0o755 || uint64(st.Dev) != intent.ManagedBoot.BootDirectoryDevice || st.Ino != intent.ManagedBoot.BootDirectoryInode || !composeLaunchDirectoriesUnchanged(dirs) {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryManagedService(service string) bool {
	return service == "houfeng-local-namespace-init" || service == "houfeng-record-authority" || service == "houfeng" || service == "houfeng-content-processor" || service == "houfeng-record-deletion-worker"
}

func ordinaryManagedRecipeMatches(service ordinaryRuntimeRecipeService, work, operation string) bool {
	value := service.Environment[attachments.ManagedLocalBootEnv]
	selected := service.Environment[attachments.ManagedLocalBootOperationEnv]
	if value == nil || *value != "true" || selected == nil || *selected != operation {
		return false
	}
	found := false
	for _, mount := range service.Volumes {
		if mount.Target != attachments.ManagedLocalBootMountPath {
			continue
		}
		if found || mount.Type != "bind" || mount.Source != ordinaryManagedBootDirectory(work) || !mount.ReadOnly {
			return false
		}
		found = true
	}
	return found
}

func ordinaryManagedMountMatches(mounts []fenceRuntimeMount, source string) bool {
	found := false
	for _, mount := range mounts {
		if mount.Destination != attachments.ManagedLocalBootMountPath {
			continue
		}
		if found || mount.Type != "bind" || mount.Source != source || mount.RW == nil || *mount.RW {
			return false
		}
		found = true
	}
	return found
}

func ordinaryVerifyManagedProcessMount(ctx context.Context, intent ordinaryUpgradeIntent, id string, pid int, anchor fenceContainer) error {
	start, err := ledgerPredecessorStart(pid)
	if err != nil || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/%d/root%s", pid, attachments.ManagedLocalBootMountPath), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer unix.Close(fd)
	var mounted unix.Stat_t
	if unix.Fstat(fd, &mounted) != nil || mounted.Uid != 0 || mounted.Gid != 0 || mounted.Mode&0o7777 != 0o755 || uint64(mounted.Dev) != intent.ManagedBoot.BootDirectoryDevice || mounted.Ino != intent.ManagedBoot.BootDirectoryInode {
		return errOrdinaryUpgrade
	}
	afterStart, err := ledgerPredecessorStart(pid)
	afterPID, _, pidErr := ordinaryRuntimePIDAndHealth(ctx, id)
	observed, inspectErr := fenceInspect(ctx, id)
	if err != nil || pidErr != nil || inspectErr != nil || afterStart != start || afterPID != pid || observed.state != "running" || !fenceSameAnchors(anchor, observed.anchor) || !ordinaryManagedMountMatches(observed.mounts, ordinaryManagedBootDirectory(intent.Request.WorkingDirectory)) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryManagedAdmissionPath(work string) string {
	return filepath.Join(ordinaryManagedBootDirectory(work), "admission.json")
}

func ordinaryManagedBootBaselineValid(b *ordinaryManagedBootBaseline) bool {
	if b == nil || !filepath.IsAbs(b.Root) || filepath.Clean(b.Root) != b.Root || !filepath.IsAbs(b.IdentityDir) || filepath.Clean(b.IdentityDir) != b.IdentityDir || fenceOverlap(b.Root, b.IdentityDir) {
		return false
	}
	n := b.Namespace
	return n.RootPath == composeNamespaceRoot && n.SourceRecoveryID == nil && n.NamespaceID != "" && n.IncarnationID != "" && n.RequestID != "" && n.BootID != "" && fenceID.MatchString(n.MarkerDigest) && n.Device != 0 && n.RootInode != 0 && n.DigestInode != 0 && n.LocksInode != 0 && n.MarkerInode != 0 && n.OwnerUID == composeNamespaceUID && n.OwnerGID == composeNamespaceGID && b.BootDirectoryDevice != 0 && b.BootDirectoryInode != 0
}

func ordinaryCaptureManagedBootBaseline(ctx context.Context, observer *pgx.Conn, recipe ordinaryNamespaceRecipe, physical ordinaryPhysicalDatabase, class string, continuity attachments.LocalBootContinuity, device, inode uint64) (*ordinaryManagedBootBaseline, error) {
	mounts, err := ordinaryNamespaceMountsFromRecipe(recipe)
	if err != nil || mounts.backend != "local" || observer == nil || ordinaryNamespacePreflight(ctx, recipe, observer, physical, class, continuity) != nil {
		return nil, errOrdinaryUpgrade
	}
	var n attachments.LocalNamespace
	err = observer.QueryRow(ctx, `select n.namespace_id::text,n.current_incarnation_id::text,n.provision_request_id::text,
		n.root_path,n.admission_state,n.source_recovery_id,i.boot_id::text,i.filesystem_device,i.root_inode,
		i.digest_inode,i.locks_inode,i.marker_inode,i.owner_uid,i.owner_gid,encode(i.marker_digest,'hex'),i.marker_nonce::text
		from public.local_blob_namespaces n join public.local_blob_namespace_incarnations i
		on i.namespace_id=n.namespace_id and i.incarnation_id=n.current_incarnation_id where n.root_path=$1`, composeNamespaceRoot).Scan(
		&n.NamespaceID, &n.IncarnationID, &n.RequestID, &n.RootPath, &n.AdmissionState, &n.SourceRecoveryID,
		&n.BootID, &n.Device, &n.RootInode, &n.DigestInode, &n.LocksInode, &n.MarkerInode, &n.OwnerUID, &n.OwnerGID, &n.MarkerDigest, &n.MarkerNonce)
	if err != nil || n.AdmissionState != "active" || n.SourceRecoveryID != nil {
		return nil, errOrdinaryUpgrade
	}
	// AdmissionState is database state and is deliberately not part of the
	// namespace wire format; the live check above is repeated at the fence.
	n.AdmissionState = ""
	baseline := &ordinaryManagedBootBaseline{Root: mounts.blobRoot, IdentityDir: mounts.identityDir, Namespace: n, BootDirectoryDevice: device, BootDirectoryInode: inode}
	if !ordinaryManagedBootBaselineValid(baseline) {
		return nil, errOrdinaryUpgrade
	}
	return baseline, nil
}

// Verify the immutable database tuple against the live row and host namespace.
func ordinaryVerifyManagedBootBaseline(ctx context.Context, observer *pgx.Conn, physical ordinaryPhysicalDatabase, baseline *ordinaryManagedBootBaseline, continuity attachments.LocalBootContinuity) error {
	if !ordinaryManagedBootBaselineValid(baseline) {
		return errOrdinaryUpgrade
	}
	local := "local"
	recipe := ordinaryNamespaceRecipe{Environment: map[string]*string{"HOUFENG_ATTACHMENT_BLOB_BACKEND": &local}, Volumes: []ordinaryRecipeVolume{
		{Type: "bind", Source: baseline.Root, Target: composeNamespaceRoot},
		{Type: "bind", Source: baseline.IdentityDir, Target: composeNamespaceIdentityDir},
	}}
	catalog, err := ordinaryObservePredecessorCatalog(ctx, observer)
	if err != nil || (catalog.class != ordinaryPredecessorC81 && catalog.class != ordinaryPredecessorC81Exact && catalog.class != ordinaryPredecessorC82Exact && catalog.class != ordinaryPredecessorC83Exact) {
		return errOrdinaryUpgrade
	}
	current, err := ordinaryCaptureManagedBootBaseline(ctx, observer, recipe, physical, catalog.class, continuity, baseline.BootDirectoryDevice, baseline.BootDirectoryInode)
	if err == nil {
		current.DependencyRoots = baseline.DependencyRoots
	}
	if err != nil || *current != *baseline {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryManagedAdmissionMatches(b *ordinaryManagedBootBaseline, admission attachments.ManagedLocalBootAdmission) bool {
	if !ordinaryManagedBootBaselineValid(b) || !admission.Valid() {
		return false
	}
	n := b.Namespace
	return admission.OriginalBootID == n.BootID && admission.MarkerSHA256 == n.MarkerDigest && admission.NamespaceID == n.NamespaceID && admission.IncarnationID == n.IncarnationID && admission.RequestID == n.RequestID
}

func ordinaryCurrentManagedAdmission(intent ordinaryUpgradeIntent) (attachments.ManagedLocalBootAdmission, error) {
	admission, err := attachments.ReadManagedLocalBootAdmission(ordinaryManagedAdmissionPath(intent.Request.WorkingDirectory))
	boot, bootErr := attachments.LiveLocalBootID()
	if ordinaryVerifyManagedBootDirectory(intent) != nil || err != nil || bootErr != nil || !ordinaryManagedAdmissionMatches(intent.ManagedBoot, admission) || admission.CurrentBootID != boot {
		return attachments.ManagedLocalBootAdmission{}, errOrdinaryUpgrade
	}
	return admission, nil
}

// Publish only after the fenced postconditions hold, before READY can permit
// any target to start. Replays use the same immutable baseline and bytes.
func ordinaryEnsureManagedAdmission(intent ordinaryUpgradeIntent) error {
	if intent.ManagedBoot == nil {
		return nil
	}
	if _, err := ordinaryCurrentManagedAdmission(intent); err == nil {
		return nil
	}
	boot, err := attachments.LiveLocalBootID()
	if err != nil || !ordinaryManagedBootBaselineValid(intent.ManagedBoot) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	n := intent.ManagedBoot.Namespace
	admission := attachments.ManagedLocalBootAdmission{Version: 1, OriginalBootID: n.BootID, CurrentBootID: boot, MarkerSHA256: n.MarkerDigest, NamespaceID: n.NamespaceID, IncarnationID: n.IncarnationID, RequestID: n.RequestID}
	if !admission.Valid() || ordinaryPublishManagedBootAdmission(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory), admission) != nil {
		return errOrdinaryUpgrade
	}
	_, err = ordinaryCurrentManagedAdmission(intent)
	return err
}

func ordinaryManagedReadyMatches(intent ordinaryUpgradeIntent, admission attachments.ManagedLocalBootAdmission) bool {
	ready, err := attachments.ReadManagedLocalBootReady(filepath.Join(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory), "ready.json"))
	return err == nil && managedLocalBootAlreadyReady(intent, admission, ready, admission.CurrentBootID)
}

// Publish the gate only for the initializer retained in the sealed inventory.
func ordinarySealManagedInitializer(ctx context.Context, intent ordinaryUpgradeIntent, password, initializer string) error {
	admission, err := ordinaryCurrentManagedAdmission(intent)
	if err != nil || !fenceID.MatchString(initializer) {
		return errOrdinaryUpgrade
	}
	init, err := fenceInspect(ctx, initializer)
	if err != nil || init.anchor.ID != initializer || init.anchor.Project != intent.Request.Project || init.anchor.Service != "houfeng-local-namespace-init" || init.anchor.WorkingDirectory != intent.Request.WorkingDirectory || init.anchor.Image != intent.Request.TargetImageID || init.scheduler || init.state != "exited" || init.anchor.Restart != (fenceRestart{Name: "no"}) || !ordinaryManagedMountMatches(init.mounts, ordinaryManagedBootDirectory(intent.Request.WorkingDirectory)) {
		return errOrdinaryUpgrade
	}
	started, restarts, code, err := ordinaryOneShotState(ctx, initializer)
	if err != nil || started.IsZero() || restarts != 0 || code != 0 {
		return errOrdinaryUpgrade
	}
	observer, physical, err := ordinaryOriginalObserver(ctx, intent.Request, intent.Fence, password)
	if err != nil {
		ordinaryCloseControlObserver(observer)
		return errOrdinaryUpgrade
	}
	defer ordinaryCloseControlObserver(observer)
	if !ordinarySamePhysical(physical, intent.Physical) || ordinaryVerifyManagedBootBaseline(ctx, observer, physical, intent.ManagedBoot, admission.Continuity()) != nil {
		return errOrdinaryUpgrade
	}
	after, err := fenceInspect(ctx, initializer)
	afterStarted, afterRestarts, afterCode, stateErr := ordinaryOneShotState(ctx, initializer)
	currentAdmission, admissionErr := ordinaryCurrentManagedAdmission(intent)
	if err != nil || stateErr != nil || admissionErr != nil || currentAdmission != admission || after.state != "exited" || !fenceSameAnchors(init.anchor, after.anchor) || !afterStarted.Equal(started) || afterRestarts != 0 || afterCode != 0 {
		return errOrdinaryUpgrade
	}
	if ordinaryPublishManagedBootReady(intent, admission) != nil || !ordinaryManagedReadyMatches(intent, admission) {
		return errOrdinaryUpgrade
	}
	return nil
}
