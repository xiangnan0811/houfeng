package config_test

import (
	"testing"
	"time"

	agentconfig "houfeng/agent/config"
)

func TestLoadAgentConfigRequiresServerURLAndTokenFile(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "")

	if _, err := agentconfig.LoadAgentConfig(); err == nil {
		t.Fatal("LoadAgentConfig() error = nil, want non-nil")
	}
}

func TestLoadAgentConfigDoesNotRequireMonitoringInstanceName(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	t.Setenv("HOUFENG_AGENT_NODE_NAME", "")

	cfg, err := agentconfig.LoadAgentConfig()
	if err != nil {
		t.Fatalf("LoadAgentConfig() error = %v, want nil", err)
	}

	if cfg.ServerURL != "http://center" {
		t.Fatalf("ServerURL = %q, want %q", cfg.ServerURL, "http://center")
	}
	if cfg.TokenFile != "/tmp/token" {
		t.Fatalf("TokenFile = %q, want %q", cfg.TokenFile, "/tmp/token")
	}
}

func TestLoadAgentConfigProvidesDurableBufferDefaults(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	t.Setenv("HOUFENG_AGENT_BUFFER_FILE", "")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_ENTRIES", "")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_AGE", "")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_BYTES", "")
	t.Setenv("HOUFENG_AGENT_IP_QUALITY_STATE_FILE", "")

	cfg, err := agentconfig.LoadAgentConfig()
	if err != nil {
		t.Fatalf("LoadAgentConfig() error = %v", err)
	}
	if cfg.BufferFile != "/var/lib/houfeng-agent/sync-buffer.json" {
		t.Fatalf("BufferFile = %q, want default", cfg.BufferFile)
	}
	if cfg.BufferMaxEntries != 4096 {
		t.Fatalf("BufferMaxEntries = %d, want 4096", cfg.BufferMaxEntries)
	}
	if cfg.BufferMaxAge != 72*time.Hour {
		t.Fatalf("BufferMaxAge = %s, want 72h", cfg.BufferMaxAge)
	}
	if cfg.BufferMaxBytes != 8*1024*1024 {
		t.Fatalf("BufferMaxBytes = %d, want 8MiB", cfg.BufferMaxBytes)
	}
	if cfg.IPQualityStateFile != "/var/lib/houfeng-agent/ip-quality-state.json" {
		t.Fatalf("IPQualityStateFile = %q, want default", cfg.IPQualityStateFile)
	}
}

func TestLoadAgentConfigMigratesOnlyLegacyInstallerTuple(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	for _, tt := range []struct {
		name, entries, age, bytes string
		wantEntries, wantBytes    int
		wantAge                   time.Duration
	}{
		{"managed upgrade", "65536", "72h", "67108864", 4096, 8388608, 72 * time.Hour},
		{"explicit legacy limits", "65536", "72h0m0s", "67108864", 65536, 67108864, 72 * time.Hour},
		{"entry override", "65535", "72h", "67108864", 65535, 67108864, 72 * time.Hour},
		{"age override", "65536", "48h", "67108864", 65536, 67108864, 48 * time.Hour},
		{"byte override", "65536", "72h", "67108863", 65536, 67108863, 72 * time.Hour},
		{"partial tuple", "65536", "", "67108864", 65536, 67108864, 72 * time.Hour},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOUFENG_AGENT_BUFFER_MAX_ENTRIES", tt.entries)
			t.Setenv("HOUFENG_AGENT_BUFFER_MAX_AGE", tt.age)
			t.Setenv("HOUFENG_AGENT_BUFFER_MAX_BYTES", tt.bytes)
			cfg, err := agentconfig.LoadAgentConfig()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.BufferMaxEntries != tt.wantEntries || cfg.BufferMaxAge != tt.wantAge || cfg.BufferMaxBytes != tt.wantBytes {
				t.Fatalf("queue limits = %d / %s / %d, want %d / %s / %d", cfg.BufferMaxEntries, cfg.BufferMaxAge, cfg.BufferMaxBytes, tt.wantEntries, tt.wantAge, tt.wantBytes)
			}
		})
	}
}

func TestLoadAgentConfigAcceptsDurableBufferOverrides(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	t.Setenv("HOUFENG_AGENT_BUFFER_FILE", "/tmp/houfeng-buffer.json")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_ENTRIES", "17")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_AGE", "2h")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_BYTES", "8192")
	t.Setenv("HOUFENG_AGENT_IP_QUALITY_STATE_FILE", "/tmp/ip-quality-state.json")

	cfg, err := agentconfig.LoadAgentConfig()
	if err != nil {
		t.Fatalf("LoadAgentConfig() error = %v", err)
	}
	if cfg.BufferFile != "/tmp/houfeng-buffer.json" ||
		cfg.BufferMaxEntries != 17 ||
		cfg.BufferMaxAge != 2*time.Hour ||
		cfg.BufferMaxBytes != 8192 ||
		cfg.IPQualityStateFile != "/tmp/ip-quality-state.json" {
		t.Fatalf("config = %#v, want buffer overrides", cfg)
	}
}

func TestLoadAgentConfigRejectsInvalidDurableBufferMaxEntries(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_ENTRIES", "nope")

	_, err := agentconfig.LoadAgentConfig()
	if err == nil {
		t.Fatal("LoadAgentConfig() error = nil, want non-nil")
	}
	if err.Error() != "HOUFENG_AGENT_BUFFER_MAX_ENTRIES must be a positive integer: strconv.Atoi: parsing \"nope\": invalid syntax" {
		t.Fatalf("LoadAgentConfig() error = %q", err)
	}
}

func TestLoadAgentConfigRejectsInvalidDurableBufferMaxAge(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_AGE", "soon")

	_, err := agentconfig.LoadAgentConfig()
	if err == nil {
		t.Fatal("LoadAgentConfig() error = nil, want non-nil")
	}
	if err.Error() != "HOUFENG_AGENT_BUFFER_MAX_AGE must be a valid duration: time: invalid duration \"soon\"" {
		t.Fatalf("LoadAgentConfig() error = %q", err)
	}
}

func TestLoadAgentConfigRejectsInvalidDurableBufferMaxBytes(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	t.Setenv("HOUFENG_AGENT_BUFFER_MAX_BYTES", "0")

	_, err := agentconfig.LoadAgentConfig()
	if err == nil {
		t.Fatal("LoadAgentConfig() error = nil, want non-nil")
	}
	if err.Error() != "HOUFENG_AGENT_BUFFER_MAX_BYTES must be a positive integer" {
		t.Fatalf("LoadAgentConfig() error = %q", err)
	}
}

func TestLoadAgentConfigNetworkInterface(t *testing.T) {
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "http://center")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", "/tmp/token")
	for _, tc := range []struct {
		name  string
		valid bool
	}{{"", true}, {"eth0", true}, {"br-prod.20", true}, {"lo", false}, {"a b", false}, {"../eth0", false}, {"eth0:1", false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOUFENG_AGENT_NETWORK_INTERFACE", tc.name)
			cfg, err := agentconfig.LoadAgentConfig()
			if (err == nil) != tc.valid || (err == nil && cfg.NetworkInterface != tc.name) {
				t.Fatalf("config=%+v error=%v", cfg, err)
			}
		})
	}
}
