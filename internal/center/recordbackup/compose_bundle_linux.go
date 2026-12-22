//go:build linux

package recordbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"filippo.io/age"
	"golang.org/x/sys/unix"
)

// ComposeBundleIdentity identifies the coordinated deployment represented by a bundle.
type ComposeBundleIdentity struct {
	Build, Platform, DatabaseImage, DeploymentID string
}

// ComposeAgentCoverage identifies the Agent state carried by a bundle.
type ComposeAgentCoverage struct {
	IncludedSessions      []string `json:"included_sessions"`
	OmittedActiveSessions []string `json:"omitted_active_sessions"`
}

// ComposeBundleSummary describes the authenticated manifest and regular files.
type ComposeBundleSummary struct {
	Identity       ComposeBundleIdentity
	Files          int
	Bytes          int64
	ManifestSHA256 string
	AgentState     ComposeAgentCoverage
	ScannerRef     string `json:"-"`
}

// The stock scanner image is a literal in the authenticated deployment asset.
// Extract only that bounded line, without interpreting Compose or expanding env.
// Older bundles without a scanner declaration retain the legacy inventory key.
func composeScannerRef(recipe []byte) string {
	const prefix = "\n    image: clamav/clamav:"
	_, rest, found := bytes.Cut(recipe, []byte(prefix))
	if !found {
		return ""
	}
	version, _, _ := bytes.Cut(rest, []byte{'\n'})
	return "clamav/clamav:" + string(version)
}

// Format houfeng-compose-bundle/v1 is an age X25519 encrypted, uncompressed
// USTAR stream. Each tree entry consists of a canonical JSON "entry", then,
// for regular files, one or more bounded "payload" members and a lowercase
// SHA-256 "digest" of their concatenated contents. The last member is a
// canonical JSON "manifest", whose inventory hash covers
// the SHA-256 of every exact entry JSON followed by each file's digest bytes.
// The manifest binds the deployment identity and counts. All members and the
// final tar terminator are inside age's authenticated stream. No plaintext
// file contents or credentials are put in the outer filename or error text.
const (
	composeBundleFormat       = "houfeng-compose-bundle/v1"
	composeBundleMaxEntries   = 1000000
	composeBundleMaxRecord    = 32768
	composeBundleMaxPath      = 4096
	composeBundleXattr        = "user.houfeng.blob-materialization"
	composeBundleMaxPathBytes = 64 << 20
	composeBundleChunkSize    = 1<<33 - 1 // Maximum USTAR size field.
)

var errComposeBundle = errors.New("invalid or inaccessible compose bundle")

type composeBundleEntry struct {
	Path            string `json:"path"`
	Directory       bool   `json:"directory"`
	Mode            uint32 `json:"mode"`
	UID             uint32 `json:"uid"`
	GID             uint32 `json:"gid"`
	Size            int64  `json:"size"`
	Materialization []byte `json:"materialization,omitempty"`
	Link            string `json:"link,omitempty"`
}

type composeBundleManifest struct {
	Format                     string                `json:"format"`
	Identity                   ComposeBundleIdentity `json:"identity"`
	Entries                    int                   `json:"entries"`
	Files                      int                   `json:"files"`
	Bytes                      int64                 `json:"bytes"`
	InventorySHA256            string                `json:"inventory_sha256"`
	OmittedActiveAgentSessions []string              `json:"omitted_active_agent_sessions,omitempty"`
}

// composeSourceBundleManifest uses a separate format so ordinary restores cannot
// mistake declared source metadata for an ordinary backup.
type composeSourceBundleManifest struct {
	composeBundleManifest
	Source ComposeSourceBundleMetadata `json:"source"`
}

type composeBundleResult struct {
	summary          ComposeBundleSummary
	source           *ComposeSourceBundleMetadata
	ciphertextSHA256 string
}

type composeContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r composeContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

type composeCountingReader struct {
	r io.Reader
	n int64
}

func (r *composeCountingReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	return n, err
}

func composePrivateRoot(root string, empty bool) (*os.File, error) {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errComposeBundle
	}
	f := os.NewFile(uintptr(fd), "stage")
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0777 != 0700 {
		f.Close()
		return nil, errComposeBundle
	}
	if empty {
		_, err = f.Readdirnames(1)
		if err != io.EOF {
			f.Close()
			return nil, errComposeBundle
		}
	}
	return f, nil
}

func composeValidPath(p string, directory bool) bool {
	if p == "" || len(p) > composeBundleMaxPath || !utf8.ValidString(p) || strings.ContainsRune(p, 0) || strings.Contains(p, "\\") || path.Clean(p) != p || strings.HasPrefix(p, "/") {
		return false
	}
	parts := strings.Split(p, "/")
	if len(parts) == 1 {
		return (directory && (p == "deployment" || p == "agents")) || (!directory && (p == "database.dump" || p == "roles.sql" || p == "sequences.json"))
	}
	if parts[0] == "deployment" {
		return true
	}
	if parts[0] != "agents" || !composeValidAgentSession(parts[1]) {
		return false
	}
	return len(parts) == 2 && directory || len(parts) == 3 && !directory && (parts[2] == "sync-token" || parts[2] == "sync-queue.json")
}

func composeValidAgentSession(id string) bool {
	if !strings.HasPrefix(id, "mas_") || len(id) < 5 || len(id) > 84 {
		return false
	}
	for i := 4; i < len(id); i++ {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func composeAgentCoverage(seen map[string]bool, omitted []string, pathBytes int) (ComposeAgentCoverage, error) {
	coverage := ComposeAgentCoverage{IncludedSessions: []string{}, OmittedActiveSessions: []string{}}
	for p := range seen {
		id, ok := strings.CutPrefix(p, "agents/")
		if !ok || id == "" || strings.Contains(id, "/") {
			continue
		}
		if !seen[p+"/sync-token"] || !seen[p+"/sync-queue.json"] {
			return coverage, errComposeBundle
		}
		coverage.IncludedSessions = append(coverage.IncludedSessions, id)
	}
	sort.Strings(coverage.IncludedSessions)
	for i, id := range omitted {
		pathBytes += len(id)
		if pathBytes > composeBundleMaxPathBytes || !composeValidAgentSession(id) || i > 0 && omitted[i-1] >= id || seen["agents/"+id] {
			return coverage, errComposeBundle
		}
		coverage.OmittedActiveSessions = append(coverage.OmittedActiveSessions, id)
	}
	return coverage, nil
}

func composeIdentityValid(id ComposeBundleIdentity) bool {
	for _, s := range []string{id.Build, id.Platform, id.DatabaseImage, id.DeploymentID} {
		if s == "" || len(s) > 4096 || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return false
		}
	}
	return true
}

func composeTarWrite(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// Payload chunks are deterministic, including one empty member for an empty
// file. Files that fit in USTAR retain their original single-member encoding.
func composeWritePayload(ctx context.Context, tw *tar.Writer, src io.Reader, size, chunkSize int64, h hash.Hash) error {
	remaining := size
	for {
		chunk := min(remaining, chunkSize)
		if err := tw.WriteHeader(&tar.Header{Name: "payload", Mode: 0600, Size: chunk, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
			return err
		}
		copied, err := io.Copy(io.MultiWriter(tw, h), composeContextReader{ctx, io.LimitReader(src, chunk)})
		if err != nil || copied != chunk {
			return errComposeBundle
		}
		remaining -= chunk
		if remaining == 0 {
			return nil
		}
	}
}

func composeReadPayload(ctx context.Context, tr *tar.Reader, dst io.Writer, size, chunkSize int64) error {
	remaining := size
	for {
		chunk := min(remaining, chunkSize)
		h, err := composeReadHeader(tr)
		if err != nil || h.Name != "payload" || h.Size != chunk {
			return errComposeBundle
		}
		copied, err := io.Copy(dst, composeContextReader{ctx, tr})
		if err != nil || copied != chunk {
			return errComposeBundle
		}
		remaining -= chunk
		if remaining == 0 {
			return nil
		}
	}
}

func composeInventoryEntry(h hash.Hash, data []byte) { sum := sha256.Sum256(data); h.Write(sum[:]) }
func composeHex(sum []byte) string                   { return hex.EncodeToString(sum) }

func composeXattr(fd int, name string, directory bool) ([]byte, error) {
	n, err := unix.Flistxattr(fd, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil || n > 65536 {
		return nil, errComposeBundle
	}
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	n, err = unix.Flistxattr(fd, buf)
	if err != nil {
		return nil, errComposeBundle
	}
	for _, attr := range strings.Split(strings.TrimSuffix(string(buf[:n]), "\x00"), "\x00") {
		if attr != composeBundleXattr || directory || !strings.HasPrefix(name, "deployment/data/attachments/") {
			return nil, errComposeBundle
		}
	}
	n, err = unix.Fgetxattr(fd, composeBundleXattr, nil)
	if err != nil || n <= 0 || n > 128 {
		return nil, errComposeBundle
	}
	value := make([]byte, n)
	if got, err := unix.Fgetxattr(fd, composeBundleXattr, value); err != nil || got != n {
		return nil, errComposeBundle
	}
	return value, nil
}

// composeWalk bounds directory-listing memory even for large attachment trees.
func composeWalk(root string, visit func(string, os.DirEntry, error) error) error {
	info, err := os.Lstat(root)
	if err != nil {
		return errComposeBundle
	}
	entry := fs.FileInfoToDirEntry(info)
	if err := visit(root, entry, nil); err != nil {
		return err
	}
	if !entry.IsDir() {
		return nil
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return errComposeBundle
	}
	dir := os.NewFile(uintptr(fd), "directory")
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if err := composeWalk(filepath.Join(root, name), visit); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errComposeBundle
		}
	}
}

// SealComposeBundle streams a private staged tree to a new, durable encrypted file.
func SealComposeBundle(ctx context.Context, stageRoot, outputPath, recipient string, identity ComposeBundleIdentity, omittedActiveSessions ...string) (ComposeBundleSummary, error) {
	result, err := sealComposeBundle(ctx, stageRoot, outputPath, recipient, identity, nil, nil, omittedActiveSessions)
	return result.summary, err
}

func sealComposeBundle(ctx context.Context, stageRoot, outputPath, recipient string, identity ComposeBundleIdentity, source *ComposeSourceBundleMetadata, beforePublish func(ComposeSourceBundleSummary, string) error, omittedActiveSessions []string) (composeBundleResult, error) {
	var result composeBundleResult
	var recipe bytes.Buffer
	if ctx == nil || !composeIdentityValid(identity) || source != nil && !composeSourceBundleValid(identity, *source) {
		return result, errComposeBundle
	}
	rec, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return result, errComposeBundle
	}
	root, err := composePrivateRoot(stageRoot, false)
	if err != nil {
		return result, errComposeBundle
	}
	defer root.Close()
	stageAbs, err := filepath.Abs(stageRoot)
	if err != nil {
		return result, errComposeBundle
	}
	outAbs, err := filepath.Abs(outputPath)
	if err != nil || outAbs == stageAbs || strings.HasPrefix(outAbs, stageAbs+string(os.PathSeparator)) {
		return result, errComposeBundle
	}
	dir := filepath.Dir(outAbs)
	var df *os.File
	if beforePublish != nil {
		df, err = openComposeSourceArchiveDir(outAbs)
	} else {
		df, err = os.Open(dir)
	}
	if err != nil {
		return result, errComposeBundle
	}
	defer df.Close()
	tmp, err := os.CreateTemp(dir, ".houfeng-bundle-*")
	if err != nil {
		return result, errComposeBundle
	}
	tmpName := tmp.Name()
	keepPending := false
	defer func() {
		if !keepPending {
			_ = os.Remove(tmpName)
		}
	}()
	defer tmp.Close()
	var ciphertext hash.Hash
	var output io.Writer = tmp
	if source != nil {
		ciphertext = sha256.New()
		output = io.MultiWriter(tmp, ciphertext)
	}
	enc, err := age.Encrypt(output, rec)
	if err != nil {
		return result, errComposeBundle
	}
	tw := tar.NewWriter(enc)
	inventory := sha256.New()
	manifest := composeBundleManifest{Format: composeBundleFormat, Identity: identity}
	if source != nil {
		manifest.Format = composeSourceBundleFormat
	}
	seen := make(map[string]bool)
	var pairs map[composeSourceInode]composeSourcePair
	var pathBytes int
	err = composeWalk(stageAbs, func(full string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return errComposeBundle
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if full == stageAbs {
			return nil
		}
		rel, err := filepath.Rel(stageAbs, full)
		if err != nil {
			return errComposeBundle
		}
		rel = filepath.ToSlash(rel)
		pathBytes += len(rel)
		if !composeValidPath(rel, d.IsDir()) || manifest.Entries >= composeBundleMaxEntries || pathBytes > composeBundleMaxPathBytes {
			return errComposeBundle
		}
		fd, err := unix.Open(full, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return errComposeBundle
		}
		f := os.NewFile(uintptr(fd), "entry")
		defer f.Close()
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil {
			return errComposeBundle
		}
		isDir := st.Mode&unix.S_IFMT == unix.S_IFDIR
		if (!isDir && st.Mode&unix.S_IFMT != unix.S_IFREG) || isDir != d.IsDir() || st.Size < 0 || st.Mode&07000 != 0 {
			return errComposeBundle
		}
		if !isDir && st.Size > 0 {
			hole, err := unix.Seek(fd, 0, unix.SEEK_HOLE)
			if err != nil || hole < st.Size {
				return errComposeBundle
			}
			if _, err := unix.Seek(fd, 0, io.SeekStart); err != nil {
				return errComposeBundle
			}
		}
		attr, err := composeXattr(fd, rel, isDir)
		if err != nil {
			return err
		}
		e := composeBundleEntry{Path: rel, Directory: isDir, Mode: st.Mode & 07777, UID: st.Uid, GID: st.Gid, Materialization: attr}
		if !isDir {
			e.Size = st.Size
		}
		var inode composeSourceInode
		if !isDir && st.Nlink != 1 {
			if source == nil || st.Nlink != 2 || !validComposeSourcePairEntry(e) {
				return errComposeBundle
			}
			inode = composeSourceInode{device: uint64(st.Dev), inode: st.Ino}
			e.Link = e.Path
			if first, ok := pairs[inode]; ok {
				if !first.matches(e) {
					return errComposeBundle
				}
				e.Link = first.entry.Path
				delete(pairs, inode)
			}
			pathBytes += len(e.Link)
			if pathBytes > composeBundleMaxPathBytes {
				return errComposeBundle
			}
		}
		data, err := json.Marshal(e)
		if err != nil || len(data) > composeBundleMaxRecord {
			return errComposeBundle
		}
		if err = composeTarWrite(tw, "entry", data); err != nil {
			return errComposeBundle
		}
		composeInventoryEntry(inventory, data)
		manifest.Entries++
		seen[rel] = true
		if isDir {
			return nil
		}
		if e.Link != "" && e.Link != e.Path {
			manifest.Files++
			return nil
		}
		if manifest.Bytes > math.MaxInt64-e.Size {
			return errComposeBundle
		}
		h := sha256.New()
		var src io.Reader = f
		if e.Path == "deployment/compose.yaml" && e.Size <= 64<<10 {
			src = io.TeeReader(f, &recipe)
		}
		if err := composeWritePayload(ctx, tw, src, e.Size, composeBundleChunkSize, h); err != nil {
			return errComposeBundle
		}
		var extra [1]byte
		n, readErr := f.Read(extra[:])
		if n != 0 || readErr != io.EOF {
			return errComposeBundle
		}
		digest := h.Sum(nil)
		inventory.Write(digest)
		if err = composeTarWrite(tw, "digest", []byte(composeHex(digest))); err != nil {
			return errComposeBundle
		}
		if e.Link != "" {
			if pairs == nil {
				pairs = make(map[composeSourceInode]composeSourcePair)
			}
			pairs[inode] = composeSourcePair{entry: e, digest: composeHex(digest)}
		}
		manifest.Files++
		manifest.Bytes += e.Size
		return nil
	})
	if err != nil || len(pairs) != 0 || !seen["database.dump"] || !seen["roles.sql"] || !seen["sequences.json"] || !seen["deployment"] {
		return result, errComposeBundle
	}
	coverage, err := composeAgentCoverage(seen, omittedActiveSessions, pathBytes)
	if err != nil {
		return result, errComposeBundle
	}
	manifest.OmittedActiveAgentSessions = coverage.OmittedActiveSessions
	manifest.InventorySHA256 = composeHex(inventory.Sum(nil))
	var manifestValue any = manifest
	if source != nil {
		manifestValue = composeSourceBundleManifest{composeBundleManifest: manifest, Source: *source}
	}
	data, err := json.Marshal(manifestValue)
	if err != nil || len(data) > composeBundleMaxRecord {
		return result, errComposeBundle
	}
	if composeTarWrite(tw, "manifest", data) != nil || tw.Close() != nil || enc.Close() != nil || tmp.Sync() != nil || tmp.Close() != nil {
		return result, errComposeBundle
	}
	if beforePublish == nil {
		if err := os.Link(tmpName, outAbs); err != nil {
			return result, errComposeBundle
		}
		if err := df.Sync(); err != nil {
			return result, errComposeBundle
		}
	}
	sum := sha256.Sum256(data)
	result.summary = ComposeBundleSummary{Identity: identity, Files: manifest.Files, Bytes: manifest.Bytes, ManifestSHA256: composeHex(sum[:]), AgentState: coverage}
	result.summary.ScannerRef = composeScannerRef(recipe.Bytes())
	if source != nil {
		result.source = source
		result.ciphertextSHA256 = composeHex(ciphertext.Sum(nil))
	}
	if beforePublish != nil {
		if err := df.Sync(); err != nil {
			return composeBundleResult{}, errComposeBundle
		}
		// The callback can commit its receipt even if its response is lost.
		// Keep the exact encrypted file available to that receipt on failure.
		keepPending = true
		if err := beforePublish(composeSourceSummary(result), tmpName); err != nil {
			return composeBundleResult{}, err
		}
		if err := resumeComposeSourceCiphertext(ctx, df, filepath.Base(tmpName), filepath.Base(outAbs), result.ciphertextSHA256); err != nil {
			return composeBundleResult{}, err
		}
	}
	return result, nil
}

func composeReadHeader(tr *tar.Reader) (*tar.Header, error) {
	h, err := tr.Next()
	if err != nil {
		return nil, err
	}
	if h.Format != tar.FormatUSTAR || h.Typeflag != tar.TypeReg || h.Mode != 0600 || h.Uid != 0 || h.Gid != 0 || h.Linkname != "" || h.Size < 0 {
		return nil, errComposeBundle
	}
	return h, nil
}
func composeReadRecord(tr *tar.Reader, h *tar.Header) ([]byte, error) {
	if h.Size < 0 || h.Size > composeBundleMaxRecord {
		return nil, errComposeBundle
	}
	b := make([]byte, int(h.Size))
	if _, err := io.ReadFull(tr, b); err != nil {
		return nil, errComposeBundle
	}
	return b, nil
}
func composeDecodeCanonical(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil {
		return errComposeBundle
	}
	canonical, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(data, canonical) {
		return errComposeBundle
	}
	return nil
}

// OpenComposeBundle authenticates the complete bundle. An empty stageRoot
// verifies without extracting; otherwise stageRoot must be an empty private
// directory owned by the caller. A failed extraction leaves it incomplete.
func OpenComposeBundle(ctx context.Context, archivePath, stageRoot, identityPath string) (ComposeBundleSummary, error) {
	result, err := openComposeBundle(ctx, archivePath, stageRoot, identityPath, composeOpenOrdinary)
	return result.summary, err
}

type composeOpenMode uint8

const (
	composeOpenOrdinary composeOpenMode = iota
	composeOpenSource
	composeOpenEither
)

func openComposeBundle(ctx context.Context, archivePath, stageRoot, identityPath string, mode composeOpenMode) (composeBundleResult, error) {
	var result composeBundleResult
	var recipe bytes.Buffer
	if ctx == nil {
		return result, errComposeBundle
	}
	var root *os.File
	var err error
	if stageRoot != "" {
		root, err = composePrivateRoot(stageRoot, true)
		if err != nil {
			return result, errComposeBundle
		}
		defer root.Close()
	}
	keyfd, err := unix.Open(identityPath, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return result, errComposeBundle
	}
	key := os.NewFile(uintptr(keyfd), "identity")
	defer key.Close()
	var keyStat unix.Stat_t
	if unix.Fstat(keyfd, &keyStat) != nil || keyStat.Mode&unix.S_IFMT != unix.S_IFREG || keyStat.Nlink != 1 || keyStat.Uid != uint32(os.Geteuid()) || keyStat.Mode&0077 != 0 || keyStat.Size <= 0 || keyStat.Size > 16384 {
		return result, errComposeBundle
	}
	identities, err := age.ParseIdentities(io.LimitReader(key, 16385))
	if err != nil || len(identities) != 1 {
		return result, errComposeBundle
	}
	if _, ok := identities[0].(*age.X25519Identity); !ok {
		return result, errComposeBundle
	}
	archive, err := os.Open(archivePath)
	if err != nil {
		return result, errComposeBundle
	}
	defer archive.Close()
	var ciphertext hash.Hash
	var input io.Reader = archive
	if mode != composeOpenOrdinary {
		ciphertext = sha256.New()
		input = io.TeeReader(archive, ciphertext)
	}
	plain, err := age.Decrypt(composeContextReader{ctx, input}, identities...)
	if err != nil {
		return result, errComposeBundle
	}
	counted := &composeCountingReader{r: plain}
	tr := tar.NewReader(counted)
	inventory := sha256.New()
	seen := make(map[string]bool)
	var dirs []composeBundleEntry
	var pairs map[string]composeSourcePair
	var entries, files int
	var total int64
	var pathBytes int
	for {
		h, err := composeReadHeader(tr)
		if err != nil {
			return result, errComposeBundle
		}
		if h.Name == "manifest" {
			data, err := composeReadRecord(tr, h)
			if err != nil {
				return result, errComposeBundle
			}
			var m composeBundleManifest
			var source *ComposeSourceBundleMetadata
			if mode != composeOpenOrdinary {
				var envelope composeSourceBundleManifest
				if composeDecodeCanonical(data, &envelope) == nil && envelope.Format == composeSourceBundleFormat && composeSourceBundleValid(envelope.Identity, envelope.Source) {
					m = envelope.composeBundleManifest
					source = &envelope.Source
				}
			}
			if len(pairs) != 0 {
				return result, errComposeBundle
			}
			if source == nil && (pairs != nil || mode == composeOpenSource || composeDecodeCanonical(data, &m) != nil || m.Format != composeBundleFormat) {
				return result, errComposeBundle
			}
			if !composeIdentityValid(m.Identity) || m.Entries != entries || m.Files != files || m.Bytes != total || m.InventorySHA256 != composeHex(inventory.Sum(nil)) || !seen["database.dump"] || !seen["roles.sql"] || !seen["sequences.json"] || !seen["deployment"] {
				return result, errComposeBundle
			}
			coverage, err := composeAgentCoverage(seen, m.OmittedActiveAgentSessions, pathBytes)
			if err != nil {
				return result, errComposeBundle
			}
			endSize := 1024 + (512-h.Size%512)%512
			if source != nil {
				// Read the manifest padding and both zero blocks directly. The tar
				// reader can consume extension headers before reporting EOF.
				var end [1536]byte
				if _, err := io.ReadFull(plain, end[:endSize]); err != nil {
					return result, errComposeBundle
				}
				for _, b := range end[:endSize] {
					if b != 0 {
						return result, errComposeBundle
					}
				}
			} else {
				before := counted.n
				if _, err = tr.Next(); err != io.EOF || counted.n-before != endSize {
					return result, errComposeBundle
				}
			}
			var tail [1]byte
			n, err := plain.Read(tail[:])
			if n != 0 || err != io.EOF {
				return result, errComposeBundle
			}
			if root != nil {
				for i := len(dirs) - 1; i >= 0; i-- {
					if composeFinishDirectory(root, dirs[i]) != nil {
						return result, errComposeBundle
					}
				}
				if root.Sync() != nil {
					return result, errComposeBundle
				}
			}
			sum := sha256.Sum256(data)
			result.summary = ComposeBundleSummary{Identity: m.Identity, Files: files, Bytes: total, ManifestSHA256: composeHex(sum[:]), AgentState: coverage}
			result.summary.ScannerRef = composeScannerRef(recipe.Bytes())
			result.source = source
			if source != nil {
				result.ciphertextSHA256 = composeHex(ciphertext.Sum(nil))
			}
			return result, nil
		}
		if h.Name != "entry" || entries >= composeBundleMaxEntries {
			return result, errComposeBundle
		}
		data, err := composeReadRecord(tr, h)
		if err != nil {
			return result, errComposeBundle
		}
		var e composeBundleEntry
		if composeDecodeCanonical(data, &e) != nil || !composeValidPath(e.Path, e.Directory) || e.Mode > 0777 || e.UID == math.MaxUint32 || e.GID == math.MaxUint32 || e.Size < 0 || len(e.Materialization) > 128 || (len(e.Materialization) > 0 && (e.Directory || !strings.HasPrefix(e.Path, "deployment/data/attachments/"))) || (e.Directory && (e.Size != 0 || e.Link != "")) {
			return result, errComposeBundle
		}
		pathBytes += len(e.Path)
		if pathBytes > composeBundleMaxPathBytes {
			return result, errComposeBundle
		}
		if _, exists := seen[e.Path]; exists {
			return result, errComposeBundle
		}
		parent := path.Dir(e.Path)
		if parent != "." && !seen[parent+"/"] {
			return result, errComposeBundle
		}
		seen[e.Path] = true
		if e.Directory {
			seen[e.Path+"/"] = true
		}
		composeInventoryEntry(inventory, data)
		entries++
		if e.Directory {
			if root != nil {
				if err := unix.Mkdirat(int(root.Fd()), e.Path, 0700); err != nil {
					return result, errComposeBundle
				}
				dirs = append(dirs, e)
			}
			continue
		}
		if e.Link != "" {
			if mode == composeOpenOrdinary || !validComposeSourcePairEntry(e) {
				return result, errComposeBundle
			}
			pathBytes += len(e.Link)
			if pathBytes > composeBundleMaxPathBytes {
				return result, errComposeBundle
			}
			if e.Link != e.Path {
				first, ok := pairs[e.Link]
				if !ok || !first.matches(e) || root != nil && unix.Linkat(int(root.Fd()), e.Link, int(root.Fd()), e.Path, 0) != nil {
					return result, errComposeBundle
				}
				delete(pairs, e.Link)
				files++
				continue
			}
		}
		if total > math.MaxInt64-e.Size {
			return result, errComposeBundle
		}
		var f *os.File
		if root != nil {
			fd, err := unix.Openat(int(root.Fd()), e.Path, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
			if err != nil {
				return result, errComposeBundle
			}
			f = os.NewFile(uintptr(fd), "entry")
		}
		hash := sha256.New()
		writer := io.Writer(hash)
		if f != nil {
			writer = io.MultiWriter(hash, f)
		}
		if e.Path == "deployment/compose.yaml" && e.Size <= 64<<10 {
			writer = io.MultiWriter(writer, &recipe)
		}
		if copyErr := composeReadPayload(ctx, tr, writer, e.Size, composeBundleChunkSize); copyErr != nil {
			if f != nil {
				f.Close()
			}
			return result, errComposeBundle
		}
		if f != nil {
			fd := int(f.Fd())
			finishErr := unix.Fchown(fd, int(e.UID), int(e.GID))
			if finishErr == nil {
				finishErr = unix.Fchmod(fd, e.Mode)
			}
			if finishErr == nil && len(e.Materialization) > 0 {
				finishErr = unix.Fsetxattr(fd, composeBundleXattr, e.Materialization, unix.XATTR_CREATE)
			}
			if finishErr == nil {
				finishErr = f.Sync()
			}
			closeErr := f.Close()
			if finishErr != nil || closeErr != nil {
				return result, errComposeBundle
			}
		}
		digest := hash.Sum(nil)
		inventory.Write(digest)
		h, err = composeReadHeader(tr)
		if err != nil || h.Name != "digest" {
			return result, errComposeBundle
		}
		d, err := composeReadRecord(tr, h)
		if err != nil || string(d) != composeHex(digest) {
			return result, errComposeBundle
		}
		if e.Link != "" {
			if pairs == nil {
				pairs = make(map[string]composeSourcePair)
			}
			pairs[e.Path] = composeSourcePair{entry: e, digest: string(d)}
		}
		files++
		total += e.Size
	}
}

func composeFinishDirectory(root *os.File, e composeBundleEntry) error {
	fd, err := unix.Openat(int(root.Fd()), e.Path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err = unix.Fchown(fd, int(e.UID), int(e.GID)); err != nil {
		return err
	}
	if err = unix.Fchmod(fd, e.Mode); err != nil {
		return err
	}
	return unix.Fsync(fd)
}
