//go:build linux

package deploy

import (
	"bytes"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// SourceActivationWorkerBase derives the source-only view of an authenticated
// worker recipe. The caller must preserve and authenticate the original bytes.
func SourceActivationWorkerBase(body []byte) ([]byte, error) {
	return sourceActivationWorkerBase(body)
}

// sourceActivationWorkerBase derives only the source-activation view of the
// sealed worker recipe. Unrelated nodes, including secret masks, are retained.
func sourceActivationWorkerBase(body []byte) ([]byte, error) {
	var doc, extra yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	if decoder.Decode(&doc) != nil || decoder.Decode(&extra) != io.EOF || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, errComposeOfflineFence
	}
	services, _, ok := sourceActivationMappingEntry(doc.Content[0], "services")
	if !ok || services.Kind != yaml.MappingNode {
		return nil, errComposeOfflineFence
	}
	_, workerIndex, ok := sourceActivationMappingEntry(services, "houfeng-record-deletion-worker")
	if !ok {
		return nil, errComposeOfflineFence
	}
	services.Content = append(services.Content[:workerIndex], services.Content[workerIndex+2:]...)
	for _, name := range []string{"houfeng-storage-init", "houfeng-secrets-init", "houfeng"} {
		service, _, ok := sourceActivationMappingEntry(services, name)
		if !ok {
			return nil, errComposeOfflineFence
		}
		env, _, ok := sourceActivationMappingEntry(service, "environment")
		if !ok || !sourceActivationRemoveWorkerEnvironment(env) {
			return nil, errComposeOfflineFence
		}
	}
	// Old sealed worker recipes predate the processor signal. Strip it when
	// present, while retaining their original source-activation behavior.
	processor, _, ok := sourceActivationMappingEntry(services, "houfeng-content-processor")
	if !ok {
		return nil, errComposeOfflineFence
	}
	processorEnv, _, ok := sourceActivationMappingEntry(processor, "environment")
	if !ok || !sourceActivationRemoveOptionalWorkerEnvironment(processorEnv) {
		return nil, errComposeOfflineFence
	}
	center, _, _ := sourceActivationMappingEntry(services, "houfeng")
	volumes, _, ok := sourceActivationMappingEntry(center, "volumes")
	if !ok || volumes.Kind != yaml.SequenceNode {
		return nil, errComposeOfflineFence
	}
	found := [2]bool{}
	cacheFound := false
	kept := make([]*yaml.Node, 0, len(volumes.Content))
	for _, volume := range volumes.Content {
		// Recovery uses an ephemeral image directory for this disposable cache.
		// Keep the historical source-reader mount contract exact.
		if volume.Kind == yaml.ScalarNode && volume.Tag == "!!str" && volume.Value == "./data/agent-release-cache:/var/lib/houfeng/agent-release-cache" {
			if cacheFound {
				return nil, errComposeOfflineFence
			}
			cacheFound = true
			continue
		}
		index := sourceActivationDeletionBind(volume)
		if index < 0 {
			if sourceActivationMentionsDeletionBind(volume) {
				return nil, errComposeOfflineFence
			}
			kept = append(kept, volume)
			continue
		}
		if found[index] {
			return nil, errComposeOfflineFence
		}
		found[index] = true
	}
	if !found[0] || !found[1] {
		return nil, errComposeOfflineFence
	}
	volumes.Content = kept
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if encoder.Encode(&doc) != nil || encoder.Close() != nil {
		return nil, errComposeOfflineFence
	}
	return out.Bytes(), nil
}

// Return the value and key index, rejecting duplicate or non-string keys.
func sourceActivationMappingEntry(n *yaml.Node, key string) (*yaml.Node, int, bool) {
	if n == nil || n.Kind != yaml.MappingNode || len(n.Content)%2 != 0 {
		return nil, 0, false
	}
	index := -1
	for i := 0; i < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
			return nil, 0, false
		}
		if k.Value == key {
			if index >= 0 {
				return nil, 0, false
			}
			index = i
		}
	}
	if index < 0 {
		return nil, 0, false
	}
	return n.Content[index+1], index, true
}

func sourceActivationRemoveOptionalWorkerEnvironment(env *yaml.Node) bool {
	const key = "HOUFENG_RECORD_DELETION_WORKER_WIRED"
	if env.Kind == yaml.MappingNode {
		count := 0
		for i := 0; i+1 < len(env.Content); i += 2 {
			if env.Content[i].Value == key {
				count++
			}
		}
		if count == 0 {
			return true
		}
	} else if env.Kind == yaml.SequenceNode {
		count := 0
		for _, entry := range env.Content {
			name, _, _ := strings.Cut(entry.Value, "=")
			if name == key {
				count++
			}
		}
		if count == 0 {
			return true
		}
	}
	return sourceActivationRemoveWorkerEnvironment(env)
}

func sourceActivationRemoveWorkerEnvironment(env *yaml.Node) bool {
	const key = "HOUFENG_RECORD_DELETION_WORKER_WIRED"
	switch env.Kind {
	case yaml.MappingNode:
		value, index, ok := sourceActivationMappingEntry(env, key)
		if !ok || value.Kind != yaml.ScalarNode || value.Value != "true" || (value.Tag != "!!str" && value.Tag != "!!bool") {
			return false
		}
		env.Content = append(env.Content[:index], env.Content[index+2:]...)
		return true
	case yaml.SequenceNode:
		index := -1
		for i, entry := range env.Content {
			if entry.Kind != yaml.ScalarNode || entry.Tag != "!!str" {
				return false
			}
			name, _, _ := strings.Cut(entry.Value, "=")
			if name == key {
				if index >= 0 || entry.Value != key+"=true" {
					return false
				}
				index = i
			}
		}
		if index < 0 {
			return false
		}
		env.Content = append(env.Content[:index], env.Content[index+1:]...)
		return true
	}
	return false
}

func sourceActivationMentionsDeletionBind(n *yaml.Node) bool {
	if n.Kind == yaml.ScalarNode {
		return strings.Contains(n.Value, "/run/houfeng-deletion/") || strings.Contains(n.Value, "./maintenance/record-deletion/")
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "source" || n.Content[i].Value == "target" {
				if sourceActivationMentionsDeletionBind(n.Content[i+1]) {
					return true
				}
			}
		}
	}
	return false
}

func sourceActivationDeletionBind(n *yaml.Node) int {
	sources := []string{"./maintenance/record-deletion/center", "./maintenance/record-deletion/worker"}
	targets := []string{"/run/houfeng-deletion/center", "/run/houfeng-deletion/worker"}
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
		for i := range sources {
			want := sources[i] + ":" + targets[i]
			if i == 1 {
				want += ":ro"
			}
			if n.Value == want || (i == 0 && n.Value == want+":rw") {
				return i
			}
		}
		return -1
	}
	if n.Kind != yaml.MappingNode {
		return -1
	}
	typeNode, _, ok := sourceActivationMappingEntry(n, "type")
	if !ok || typeNode.Kind != yaml.ScalarNode || typeNode.Tag != "!!str" || typeNode.Value != "bind" {
		return -1
	}
	source, _, ok := sourceActivationMappingEntry(n, "source")
	if !ok || source.Kind != yaml.ScalarNode || source.Tag != "!!str" {
		return -1
	}
	target, _, ok := sourceActivationMappingEntry(n, "target")
	if !ok || target.Kind != yaml.ScalarNode || target.Tag != "!!str" {
		return -1
	}
	for i := range sources {
		if source.Value != sources[i] || target.Value != targets[i] {
			continue
		}
		// Only the exact default read-write or explicit read-only bind is accepted.
		if i == 0 && len(n.Content) == 6 {
			return i
		}
		if len(n.Content) == 8 {
			readOnly, _, ok := sourceActivationMappingEntry(n, "read_only")
			if ok && readOnly.Kind == yaml.ScalarNode && readOnly.Tag == "!!bool" && ((i == 0 && readOnly.Value == "false") || (i == 1 && readOnly.Value == "true")) {
				return i
			}
		}
	}
	return -1
}
