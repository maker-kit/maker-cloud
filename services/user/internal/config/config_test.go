package config

import (
	"strings"
	"testing"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		envPrivateKey, envEnvironment, envDatabase, envListen, envAdminList,
		envTLS, envCert, envKey,
	} {
		t.Setenv(key, "")
	}
	t.Setenv(envPrivateKey, "test-private-key")
	t.Setenv(envDatabase, "postgres://test")
}

func TestAdminListDefaultsOffAndLoopback(t *testing.T) {
	setRequiredEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminListEnabled {
		t.Fatal("admin list should default off")
	}
	if cfg.ListenAddr != "127.0.0.1:8081" {
		t.Fatalf("listen = %q", cfg.ListenAddr)
	}
}

func TestAdminListRequiresDev(t *testing.T) {
	for _, tc := range []struct {
		name, env, addr, want string
	}{
		{name: "production", env: "prod", addr: "127.0.0.1:8081", want: "dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv(envAdminList, "true")
			t.Setenv(envEnvironment, tc.env)
			t.Setenv(envListen, tc.addr)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
