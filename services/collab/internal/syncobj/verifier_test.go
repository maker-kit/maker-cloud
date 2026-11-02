package syncobj

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testEd25519PEM(t *testing.T, publicKey ed25519.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func signTestJWT(
	t *testing.T,
	privateKey ed25519.PrivateKey,
	method jwt.SigningMethod,
) string {
	t.Helper()
	now := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)
	token := jwt.NewWithClaims(method, jwt.RegisteredClaims{
		Subject:   "user-123",
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	})
	signed, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("sign JWT: %v", err)
	}
	return signed
}

func TestEdDSAVerifier(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519 key: %v", err)
	}
	now := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)
	verifier, err := NewEdDSAVerifier(testEd25519PEM(t, publicKey), "sub", func() time.Time {
		return now
	})
	if err != nil {
		t.Fatalf("NewEdDSAVerifier() error = %v", err)
	}

	tests := []struct {
		name      string
		token     func() string
		wantUser  string
		wantError bool
	}{
		{
			name: "valid token",
			token: func() string {
				return signTestJWT(t, privateKey, jwt.SigningMethodEdDSA)
			},
			wantUser: "user-123",
		},
		{
			name: "expired token",
			token: func() string {
				token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
					Subject:   "user-123",
					IssuedAt:  jwt.NewNumericDate(now.Add(-2 * time.Hour)),
					ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour)),
				})
				signed, signErr := token.SignedString(privateKey)
				if signErr != nil {
					t.Fatalf("sign expired JWT: %v", signErr)
				}
				return signed
			},
			wantError: true,
		},
		{
			name: "missing expiration",
			token: func() string {
				token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
					Subject: "user-123",
				})
				signed, signErr := token.SignedString(privateKey)
				if signErr != nil {
					t.Fatalf("sign JWT without expiration: %v", signErr)
				}
				return signed
			},
			wantError: true,
		},
		{
			name: "wrong algorithm",
			token: func() string {
				token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
					Subject:   "user-123",
					ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
				})
				signed, signErr := token.SignedString([]byte("test-secret"))
				if signErr != nil {
					t.Fatalf("sign HMAC JWT: %v", signErr)
				}
				return signed
			},
			wantError: true,
		},
		{
			name: "missing subject",
			token: func() string {
				token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
					ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
				})
				signed, signErr := token.SignedString(privateKey)
				if signErr != nil {
					t.Fatalf("sign JWT without subject: %v", signErr)
				}
				return signed
			},
			wantError: true,
		},
		{
			name: "malformed token",
			token: func() string {
				return "not-a-jwt"
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := verifier.Verify(tt.token())
			if tt.wantError {
				if !errors.Is(err, ErrInvalidToken) {
					t.Fatalf("Verify() error = %v, want ErrInvalidToken", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Verify() error = %v", err)
			}
			if claims.UserID != tt.wantUser {
				t.Fatalf("UserID = %q, want %q", claims.UserID, tt.wantUser)
			}
		})
	}
}

func TestNewEdDSAVerifierRejectsInvalidPublicKeys(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	rsaDER, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	if err != nil {
		t.Fatalf("marshal RSA public key: %v", err)
	}

	tests := []struct {
		name string
		pem  string
	}{
		{name: "empty", pem: ""},
		{name: "not PEM", pem: "not-a-key"},
		{name: "invalid DER", pem: string(pem.EncodeToMemory(&pem.Block{
			Type:  "PUBLIC KEY",
			Bytes: []byte("invalid"),
		}))},
		{name: "non Ed25519", pem: string(pem.EncodeToMemory(&pem.Block{
			Type:  "PUBLIC KEY",
			Bytes: rsaDER,
		}))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewEdDSAVerifier(tt.pem, "sub", nil); err == nil {
				t.Fatal("NewEdDSAVerifier() should reject invalid key")
			}
		})
	}
}
