package deviceclaim

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"testing"
	"time"
)

func TestEdDSAVerifierRequiresSignatureSubjectAndExpiry(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 13, 13, 0, 0, 0, time.UTC)
	verifier, err := NewEdDSAVerifier(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}

	valid := signJWT(t, privateKey, map[string]any{"alg": "EdDSA", "typ": "JWT"}, map[string]any{"sub": "user-42", "exp": now.Add(time.Hour).Unix()})
	claims, err := verifier.Verify(valid)
	if err != nil || claims.UserID != "user-42" || !claims.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("Verify() = %+v, %v", claims, err)
	}
	for name, token := range map[string]string{
		"expired":         signJWT(t, privateKey, map[string]any{"alg": "EdDSA"}, map[string]any{"sub": "user-42", "exp": now.Add(-time.Second).Unix()}),
		"no subject":      signJWT(t, privateKey, map[string]any{"alg": "EdDSA"}, map[string]any{"exp": now.Add(time.Hour).Unix()}),
		"wrong algorithm": signJWT(t, privateKey, map[string]any{"alg": "HS256"}, map[string]any{"sub": "user-42", "exp": now.Add(time.Hour).Unix()}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := verifier.Verify(token); err == nil {
				t.Fatal("invalid JWT was accepted")
			}
		})
	}
}

func signJWT(t *testing.T, key ed25519.PrivateKey, header, payload map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	unsigned := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	signature := ed25519.Sign(key, []byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature)
}
