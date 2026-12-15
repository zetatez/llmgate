package main

import (
	"os"
	"path/filepath"
	"testing"

	"llmgate/internal/config"
)

func TestShutdownGraceFromConfig(t *testing.T) {
	// 默认 280（字段省略时）
	cfg := config.Default()
	if cfg.ShutdownGrace != 280 {
		t.Fatalf("default ShutdownGrace = %d, want 280", cfg.ShutdownGrace)
	}
}

func TestShutdownGraceLoadedFromYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("shutdown_grace: 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ShutdownGrace != 5 {
		t.Fatalf("ShutdownGrace = %d, want 5", cfg.ShutdownGrace)
	}
}

func TestShutdownGraceInvalidFallsBack(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("shutdown_grace: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ShutdownGrace != 280 {
		t.Fatalf("ShutdownGrace = %d, want default 280", cfg.ShutdownGrace)
	}
}
