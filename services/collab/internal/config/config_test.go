package config

import (
	"strings"
	"testing"
)

func setValidEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv(envPublicKey, "test-public-key")
	t.Setenv(envDatabase, "postgres://localhost/collab")
	t.Setenv(envListen, "")
	t.Setenv(envTLS, "")
	t.Setenv(envCert, "")
	t.Setenv(envKey, "")
}

func TestLoadValidConfigUsesDefaultListenAddr(t *testing.T) {
	setValidEnvironment(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddr != defaultListenAddr {
		t.Fatalf("ListenAddr = %q, want %q", cfg.ListenAddr, defaultListenAddr)
	}
	if cfg.TLS {
		t.Fatal("TLS should be disabled by default")
	}
}

func TestLoadRejectsMissingRequiredValues(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		wantErr string
	}{
		{name: "public key", env: envPublicKey, wantErr: envPublicKey},
		{name: "database", env: envDatabase, wantErr: envDatabase},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setValidEnvironment(t)
			t.Setenv(tt.env, "")

			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadTLSConfiguration(t *testing.T) {
	t.Run("requires certificate and key", func(t *testing.T) {
		setValidEnvironment(t)
		t.Setenv(envTLS, "true")
		t.Setenv(envCert, "cert.pem")

		if _, err := Load(); err == nil {
			t.Fatal("Load() should reject TLS without a key file")
		}
	})

	t.Run("accepts complete TLS configuration", func(t *testing.T) {
		setValidEnvironment(t)
		t.Setenv(envTLS, "true")
		t.Setenv(envCert, "cert.pem")
		t.Setenv(envKey, "key.pem")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if !cfg.TLS || cfg.CertFile != "cert.pem" || cfg.KeyFile != "key.pem" {
			t.Fatalf("unexpected TLS config: %+v", cfg)
		}
	})

	t.Run("rejects invalid boolean", func(t *testing.T) {
		setValidEnvironment(t)
		t.Setenv(envTLS, "sometimes")

		if _, err := Load(); err == nil {
			t.Fatal("Load() should reject an invalid TLS boolean")
		}
	})
}
