//go:build linux

package recordbackup

import (
	"bytes"
	"path"
	"regexp"
	"strings"
)

const composeSourceAttachmentDigestDir = "deployment/data/attachments/sha256"

var composeMaterializationVersion = regexp.MustCompile(`^local-v2-rwo_[0-9a-f]{32}$`)

type composeSourceInode struct {
	device, inode uint64
}

type composeSourcePair struct {
	entry  composeBundleEntry
	digest string
}

func composeSourceTempName(e composeBundleEntry) string {
	return ".blob-tmp-" + strings.TrimPrefix(string(e.Materialization), "local-v2-")
}

func validComposeSourcePairEntry(e composeBundleEntry) bool {
	if e.Directory || path.Dir(e.Path) != composeSourceAttachmentDigestDir || !composeMaterializationVersion.Match(e.Materialization) {
		return false
	}
	name := path.Base(e.Path)
	return name == composeSourceTempName(e) || composeSourceHash.MatchString(name)
}

func (pair composeSourcePair) matches(peer composeBundleEntry) bool {
	a, b := pair.entry, peer
	if !validComposeSourcePairEntry(b) || a.Mode != b.Mode || a.UID != b.UID || a.GID != b.GID || a.Size != b.Size || !bytes.Equal(a.Materialization, b.Materialization) {
		return false
	}
	temp := composeSourceTempName(a)
	return (path.Base(a.Path) == temp && path.Base(b.Path) == pair.digest) ||
		(path.Base(b.Path) == temp && path.Base(a.Path) == pair.digest)
}
