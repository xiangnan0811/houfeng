// Package recoveryfs binds protected recovery targets to their Btrfs volume
// and subvolume without treating a boot-dependent device number as durable.
package recoveryfs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Binding is the immutable Btrfs identity recorded when a target is prepared.
// Its zero value denotes a legacy target whose device number must remain exact.
type Binding struct {
	Version       uint8    `json:"version"`
	FSUUID        [16]byte `json:"fs_uuid"`
	TreeID        uint64   `json:"tree_id"`
	SubvolumeUUID [16]byte `json:"subvolume_uuid"`
	BootID        [16]byte `json:"boot_id"`
}

// Valid reports whether the binding is a complete, supported Btrfs identity.
// Tree 5 is the filesystem's irreplaceable top-level tree, whose UUID can be zero.
func (b Binding) Valid() bool {
	return b.Version == 1 && b.FSUUID != [16]byte{} && b.BootID != [16]byte{} &&
		(b.TreeID == 5 || (b.TreeID >= 256 && b.SubvolumeUUID != [16]byte{}))
}

// UnmarshalJSON requires the complete representation, including exactly 16
// bytes per UUID. encoding/json otherwise silently truncates or pads arrays.
func (b *Binding) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return fmt.Errorf("invalid Btrfs binding object")
	}
	var parsed Binding
	seen := make(map[string]bool, 5)
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid Btrfs binding key: %w", err)
		}
		key, ok := keyToken.(string)
		if !ok || seen[key] {
			return fmt.Errorf("invalid or duplicate Btrfs binding key")
		}
		seen[key] = true
		switch key {
		case "version":
			err = dec.Decode(&parsed.Version)
		case "tree_id":
			err = dec.Decode(&parsed.TreeID)
		case "fs_uuid":
			err = decodeUUID(dec, &parsed.FSUUID)
		case "subvolume_uuid":
			err = decodeUUID(dec, &parsed.SubvolumeUUID)
		case "boot_id":
			err = decodeUUID(dec, &parsed.BootID)
		default:
			return fmt.Errorf("unknown Btrfs binding key %q", key)
		}
		if err != nil {
			return fmt.Errorf("invalid Btrfs binding %s: %w", key, err)
		}
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("invalid Btrfs binding object: %w", err)
	}
	if len(seen) != 5 {
		return fmt.Errorf("incomplete Btrfs binding object")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("trailing Btrfs binding data")
	}
	if !parsed.Valid() {
		return fmt.Errorf("incomplete Btrfs identity")
	}
	*b = parsed
	return nil
}

func decodeUUID(dec *json.Decoder, out *[16]byte) error {
	var numbers []*uint8
	if err := dec.Decode(&numbers); err != nil {
		return err
	}
	if len(numbers) != len(out) {
		return fmt.Errorf("UUID must contain 16 bytes")
	}
	for i, n := range numbers {
		if n == nil {
			return fmt.Errorf("UUID byte is null")
		}
		out[i] = *n
	}
	return nil
}
