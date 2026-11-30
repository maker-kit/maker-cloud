package transport

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

// TokenVerifier adapts the existing User EdDSA/sub/exp verification contract.
// It does not accept owner headers or create a separate identity system.
type TokenVerifier interface {
	Verify(string) (string, error)
}

type UserVerifier struct {
	key ed25519.PublicKey
	now func() time.Time
}

func NewUserVerifier(publicPEM string, now func() time.Time) (*UserVerifier, error) {
	block, _ := pem.Decode([]byte(publicPEM))
	if block == nil {
		return nil, errors.New("cam: invalid User verification public key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("cam: invalid User verification public key")
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("cam: User verification key must be Ed25519")
	}
	if now == nil {
		now = time.Now
	}
	return &UserVerifier{key: key, now: now}, nil
}

func (v *UserVerifier) Verify(raw string) (string, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", cam.ErrUnauthenticated
	}
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	var protected struct {
		Alg string `json:"alg"`
	}
	if err != nil || json.Unmarshal(header, &protected) != nil || protected.Alg != "EdDSA" {
		return "", cam.ErrUnauthenticated
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Subject string `json:"sub"`
		Expiry  int64  `json:"exp"`
	}
	if err != nil || json.Unmarshal(payload, &claims) != nil || strings.TrimSpace(claims.Subject) == "" ||
		claims.Expiry <= 0 || !v.now().Before(time.Unix(claims.Expiry, 0)) {
		return "", cam.ErrUnauthenticated
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(v.key, []byte(parts[0]+"."+parts[1]), signature) {
		return "", cam.ErrUnauthenticated
	}
	return claims.Subject, nil
}

func authenticated(next http.Handler, verifier TokenVerifier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if verifier == nil || len(values) != 1 || len(values[0]) > 16<<10 {
			unauthenticated(w)
			return
		}
		parts := strings.Fields(values[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			unauthenticated(w)
			return
		}
		owner, err := verifier.Verify(parts[1])
		if err != nil || strings.TrimSpace(owner) == "" {
			unauthenticated(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(cam.WithOwner(r.Context(), owner)))
	})
}

func unauthenticated(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, cam.ErrUnauthenticated)
}
