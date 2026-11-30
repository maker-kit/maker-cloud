package deviceclaim

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const secretBytes = 32

type Claims struct {
	UserID    string
	ExpiresAt time.Time
}

type TokenVerifier interface {
	Verify(string) (Claims, error)
}

type EdDSAVerifier struct {
	publicKey ed25519.PublicKey
	now       func() time.Time
}

func NewEdDSAVerifier(publicKeyPEM string, now func() time.Time) (*EdDSAVerifier, error) {
	block, _ := pem.Decode([]byte(publicKeyPEM))
	if block == nil {
		return nil, fmt.Errorf("deviceclaim: decode verification key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("deviceclaim: parse verification key: %w", err)
	}
	publicKey, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("deviceclaim: verification key is not Ed25519")
	}
	if now == nil {
		now = time.Now
	}
	return &EdDSAVerifier{publicKey: publicKey, now: now}, nil
}

func (v *EdDSAVerifier) Verify(raw string) (Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Claims{}, ErrUnauthenticated
	}
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, ErrUnauthenticated
	}
	var protected struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(header, &protected) != nil || protected.Alg != "EdDSA" {
		return Claims{}, ErrUnauthenticated
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrUnauthenticated
	}
	var body struct {
		Subject string          `json:"sub"`
		Expiry  json.RawMessage `json:"exp"`
	}
	if json.Unmarshal(payload, &body) != nil || strings.TrimSpace(body.Subject) == "" || len(body.Expiry) == 0 {
		return Claims{}, ErrUnauthenticated
	}
	expiry, err := parseNumericDate(body.Expiry)
	if err != nil || !v.now().Before(time.Unix(expiry, 0)) {
		return Claims{}, ErrUnauthenticated
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(v.publicKey, []byte(parts[0]+"."+parts[1]), signature) {
		return Claims{}, ErrUnauthenticated
	}
	return Claims{UserID: body.Subject, ExpiresAt: time.Unix(expiry, 0)}, nil
}

func parseNumericDate(raw json.RawMessage) (int64, error) {
	var number json.Number
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&number); err != nil {
		return 0, err
	}
	value, err := strconv.ParseFloat(number.String(), 64)
	return int64(value), err
}

func newRandomToken(size int) (string, error) {
	value := make([]byte, size)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func newPIN() (string, error) {
	value := make([]byte, 4)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	n := uint64(value[0])<<24 | uint64(value[1])<<16 | uint64(value[2])<<8 | uint64(value[3])
	return fmt.Sprintf("%08d", n%100000000), nil
}

func newSalt() ([]byte, error) {
	value := make([]byte, 16)
	_, err := rand.Read(value)
	return value, err
}

func hashCredential(secret string, salt []byte) []byte {
	// The contract requires a uniformly random 256-bit secret, so a salted
	// SHA-256 verifier is sufficient without retaining recoverable material.
	return hashCode(secret, salt)
}

func verifyCredential(secret string, salt, expected []byte) bool {
	if len(salt) == 0 || len(expected) == 0 {
		return false
	}
	actual := hashCredential(secret, salt)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func hashCode(value string, salt []byte) []byte {
	h := sha256.New()
	_, _ = h.Write(salt)
	_, _ = h.Write([]byte(value))
	return h.Sum(nil)
}

func verifyCode(value string, salt, expected []byte) bool {
	actual := hashCode(value, salt)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func validSecret(value string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == secretBytes
}
