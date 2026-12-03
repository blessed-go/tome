package tome

import (
	"os"
	"path/filepath"
	"testing"
)

type envPrefixModule struct {
	Port string `toml:"port" env:"PORT"`
}

type envPrefixRoot struct {
	A envPrefixModule `toml:"a" env-prefix:"A_"`
	B envPrefixModule `toml:"b" env-prefix:"B_"`
}

func TestEnvPrefixNamespacing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.toml")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("A_PORT", "8080")
	t.Setenv("B_PORT", "9090")
	t.Setenv("PORT", "1234")

	cfg, err := Load[envPrefixRoot](path, WithAutoRepair(false))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.A.Port != "8080" {
		t.Errorf("A.Port = %q, want 8080 (A_PORT)", cfg.A.Port)
	}
	if cfg.B.Port != "9090" {
		t.Errorf("B.Port = %q, want 9090 (B_PORT)", cfg.B.Port)
	}
}
