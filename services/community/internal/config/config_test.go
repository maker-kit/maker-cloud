package config

import (
	"os"
	"path/filepath"
	"testing"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		envPublicKey, envDatabase, envListen, envTLS, envCert, envKey,
		envAssetAPI, envAssetOwner, envTicketToken,
	} {
		t.Setenv(key, "")
	}
	t.Setenv(envPublicKey, "public-key")
	t.Setenv(envDatabase, "postgres://community@localhost/community")
	t.Setenv(envAssetAPI, "http://127.0.0.1:8080")
	t.Setenv(envAssetOwner, "demo-owner")
}

func TestLoadRequiresAndReadsArtifactTicketSecret(t *testing.T) {
	setRequiredEnv(t)
	if _, err := Load(); err == nil {
		t.Fatal("missing artifact ticket secret was accepted")
	}

	secretFile := filepath.Join(t.TempDir(), "community-ticket")
	if err := os.WriteFile(secretFile, []byte("service-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envTicketToken, secretFile)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ArtifactTicketToken != "service-secret" {
		t.Fatalf("artifact ticket token = %q", cfg.ArtifactTicketToken)
	}
}
