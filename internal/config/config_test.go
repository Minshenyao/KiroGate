package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigSuspendedRecoveryDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"apiKey":"sk-test"}`), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() err = %v", err)
	}
	if cfg.SuspendedRecoveryIntervalSeconds != 300 {
		t.Fatalf("SuspendedRecoveryIntervalSeconds = %d, want 300", cfg.SuspendedRecoveryIntervalSeconds)
	}
	if cfg.SuspendedRecoveryTimeoutSeconds != 70 {
		t.Fatalf("SuspendedRecoveryTimeoutSeconds = %d, want 70", cfg.SuspendedRecoveryTimeoutSeconds)
	}
	if cfg.SuspendedRecoveryWorkers != 8 {
		t.Fatalf("SuspendedRecoveryWorkers = %d, want 8", cfg.SuspendedRecoveryWorkers)
	}
}

func TestLoadConfigSuspendedRecoveryBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{
		"apiKey": "sk-test",
		"suspendedRecoveryIntervalSeconds": 10,
		"suspendedRecoveryTimeoutSeconds": 1,
		"suspendedRecoveryWorkers": 100
	}`), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() err = %v", err)
	}
	if cfg.SuspendedRecoveryIntervalSeconds != 60 {
		t.Fatalf("SuspendedRecoveryIntervalSeconds = %d, want 60", cfg.SuspendedRecoveryIntervalSeconds)
	}
	if cfg.SuspendedRecoveryTimeoutSeconds != 5 {
		t.Fatalf("SuspendedRecoveryTimeoutSeconds = %d, want 5", cfg.SuspendedRecoveryTimeoutSeconds)
	}
	if cfg.SuspendedRecoveryWorkers != 64 {
		t.Fatalf("SuspendedRecoveryWorkers = %d, want 64", cfg.SuspendedRecoveryWorkers)
	}
}

func TestLoadConfigSuspendedRecoveryTimeoutMax(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{
		"apiKey": "sk-test",
		"suspendedRecoveryTimeoutSeconds": 999
	}`), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() err = %v", err)
	}
	if cfg.SuspendedRecoveryTimeoutSeconds != 300 {
		t.Fatalf("SuspendedRecoveryTimeoutSeconds = %d, want 300", cfg.SuspendedRecoveryTimeoutSeconds)
	}
}
