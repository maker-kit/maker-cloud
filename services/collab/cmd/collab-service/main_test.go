package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func publicKeyPEM(t *testing.T) string {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519 key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func setCheckEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("COLLAB_DATABASE_URL", "postgres://127.0.0.1:1/collab")
	t.Setenv("COLLAB_LISTEN_ADDR", ":8083")
	t.Setenv("COLLAB_VERIFICATION_PUBLIC_KEY", publicKeyPEM(t))
	t.Setenv("COLLAB_TLS", "")
	t.Setenv("COLLAB_TLS_CERT_FILE", "")
	t.Setenv("COLLAB_TLS_KEY_FILE", "")
}

func TestRunCheckDoesNotConnectToDatabase(t *testing.T) {
	setCheckEnvironment(t)
	var stdout, stderr bytes.Buffer

	err := run([]string{"--check"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("run(--check) error = %v, stderr = %s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "collab-service check ok") {
		t.Fatalf("unexpected stdout: %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "listen=:8083") {
		t.Fatalf("check output missing listen address: %q", stdout.String())
	}
}

func TestRunCheckValidatesConfiguration(t *testing.T) {
	t.Run("missing database URL", func(t *testing.T) {
		setCheckEnvironment(t)
		t.Setenv("COLLAB_DATABASE_URL", "")

		if err := run([]string{"--check"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Fatal("run(--check) should reject missing database URL")
		}
	})

	t.Run("invalid public key", func(t *testing.T) {
		setCheckEnvironment(t)
		t.Setenv("COLLAB_VERIFICATION_PUBLIC_KEY", "not-a-pem-key")

		if err := run([]string{"--check"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Fatal("run(--check) should reject invalid public key")
		}
	})
}
