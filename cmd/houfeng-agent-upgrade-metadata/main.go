package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"houfeng/internal/contracts/agentupgrade"
)

func main() {
	version := flag.String("version", "", "stable release version, including the v prefix")
	directory := flag.String("directory", "", "directory containing the built artifacts")
	flag.Parse()
	if err := generate(*version, *directory); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(version, directory string) error {
	if !agentupgrade.ValidVersion(version) || directory == "" {
		return errors.New("a stable --version and --directory are required")
	}
	release := agentupgrade.Release{
		Version: version, Revision: agentupgrade.SyncRevision, QueueFormat: agentupgrade.QueueFormat,
		Compatibility: agentupgrade.Compatibility, MinUpdater: agentupgrade.UpdaterRevision,
		Assets: make(map[string]agentupgrade.Asset, 2),
	}
	for _, arch := range []string{"amd64", "arm64"} {
		path := filepath.Join(directory, agentupgrade.AgentAsset(version, arch))
		asset, err := inspectAsset(path)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", path, err)
		}
		release.Assets[arch] = asset
	}
	if err := release.Validate(); err != nil {
		return err
	}
	body, err := json.MarshalIndent(release, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, agentupgrade.MetadataName), append(body, '\n'), 0644)
}

func inspectAsset(path string) (agentupgrade.Asset, error) {
	file, err := os.Open(path)
	if err != nil {
		return agentupgrade.Asset{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return agentupgrade.Asset{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > agentupgrade.MaxAssetSize {
		return agentupgrade.Asset{}, errors.New("invalid Agent artifact")
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, agentupgrade.MaxAssetSize+1))
	if err != nil {
		return agentupgrade.Asset{}, err
	}
	if size != info.Size() {
		return agentupgrade.Asset{}, errors.New("Agent artifact changed while hashing")
	}
	return agentupgrade.Asset{SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size}, nil
}
