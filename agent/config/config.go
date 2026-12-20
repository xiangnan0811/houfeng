package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBufferFile         = "/var/lib/houfeng-agent/sync-buffer.json"
	DefaultIPQualityStateFile = "/var/lib/houfeng-agent/ip-quality-state.json"
	DefaultBufferMaxEntries   = 4096
	DefaultBufferMaxAge       = 72 * time.Hour
	DefaultBufferMaxBytes     = 8 * 1024 * 1024
)

type AgentConfig struct {
	ServerURL          string
	TokenFile          string
	BufferFile         string
	IPQualityStateFile string
	NetworkInterface   string
	BufferMaxEntries   int
	BufferMaxAge       time.Duration
	BufferMaxBytes     int
}

func LoadAgentConfig() (AgentConfig, error) {
	serverURL, err := requiredEnv("HOUFENG_AGENT_SERVER_URL")
	if err != nil {
		return AgentConfig{}, err
	}

	tokenFile, err := requiredEnv("HOUFENG_AGENT_TOKEN_FILE")
	if err != nil {
		return AgentConfig{}, err
	}

	bufferMaxEntries, err := optionalPositiveIntEnv("HOUFENG_AGENT_BUFFER_MAX_ENTRIES", DefaultBufferMaxEntries)
	if err != nil {
		return AgentConfig{}, err
	}

	bufferMaxAge, err := optionalDurationEnv("HOUFENG_AGENT_BUFFER_MAX_AGE", DefaultBufferMaxAge)
	if err != nil {
		return AgentConfig{}, err
	}

	bufferMaxBytes, err := optionalPositiveIntEnv("HOUFENG_AGENT_BUFFER_MAX_BYTES", DefaultBufferMaxBytes)
	if err != nil {
		return AgentConfig{}, err
	}
	// Managed upgrades retain the old installer-generated environment file.
	// Match its literal tuple so an explicitly configured equivalent value can
	// opt out without adding another configuration setting.
	if os.Getenv("HOUFENG_AGENT_BUFFER_MAX_ENTRIES") == "65536" &&
		os.Getenv("HOUFENG_AGENT_BUFFER_MAX_AGE") == "72h" &&
		os.Getenv("HOUFENG_AGENT_BUFFER_MAX_BYTES") == "67108864" {
		bufferMaxEntries, bufferMaxBytes = DefaultBufferMaxEntries, DefaultBufferMaxBytes
	}
	networkInterface := os.Getenv("HOUFENG_AGENT_NETWORK_INTERFACE")
	if networkInterface != "" && (networkInterface == "lo" || len(networkInterface) > 15 || strings.ContainsAny(networkInterface, "/:\x00\t\n\r\v\f ") || networkInterface == "." || networkInterface == "..") {
		return AgentConfig{}, fmt.Errorf("HOUFENG_AGENT_NETWORK_INTERFACE must be one non-loopback interface name")
	}

	return AgentConfig{
		ServerURL:          serverURL,
		TokenFile:          tokenFile,
		BufferFile:         optionalEnv("HOUFENG_AGENT_BUFFER_FILE", DefaultBufferFile),
		IPQualityStateFile: optionalEnv("HOUFENG_AGENT_IP_QUALITY_STATE_FILE", DefaultIPQualityStateFile),
		NetworkInterface:   networkInterface,
		BufferMaxEntries:   bufferMaxEntries,
		BufferMaxAge:       bufferMaxAge,
		BufferMaxBytes:     bufferMaxBytes,
	}, nil
}

func requiredEnv(key string) (string, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return "", fmt.Errorf("%s must not be empty", key)
	}
	return value, nil
}

func optionalEnv(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func optionalPositiveIntEnv(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a positive integer: %w", key, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return parsed, nil
}

func optionalDurationEnv(key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a valid duration: %w", key, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return parsed, nil
}
