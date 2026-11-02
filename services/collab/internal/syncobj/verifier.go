package syncobj

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	algEdDSA    = "EdDSA"
	userIDClaim = "sub"
)

// EdDSAVerifier verifies user-issued JWTs locally with an injected Ed25519
// public key. It verifies only; collab never signs identity tokens.
type EdDSAVerifier struct {
	publicKey   ed25519.PublicKey
	userIDClaim string
	timeFunc    func() time.Time
}

var _ TokenVerifier = (*EdDSAVerifier)(nil)

// NewEdDSAVerifier parses a PKIX Ed25519 public key in PEM form. Invalid keys
// fail during assembly so the service never starts with an unusable verifier.
func NewEdDSAVerifier(
	pemPublicKey string,
	userIDClaimName string,
	timeFunc func() time.Time,
) (*EdDSAVerifier, error) {
	publicKey, err := parseEd25519PublicPEM(pemPublicKey)
	if err != nil {
		return nil, err
	}
	if userIDClaimName == "" {
		userIDClaimName = userIDClaim
	}
	if timeFunc == nil {
		timeFunc = time.Now
	}
	return &EdDSAVerifier{
		publicKey:   publicKey,
		userIDClaim: userIDClaimName,
		timeFunc:    timeFunc,
	}, nil
}

// Verify locks JWT parsing to EdDSA and requires expiration. All token failures
// are mapped to ErrInvalidToken so callers cannot distinguish parsing details.
func (v *EdDSAVerifier) Verify(rawToken string) (Claims, error) {
	var claims jwt.MapClaims
	token, err := jwt.ParseWithClaims(
		rawToken,
		&claims,
		func(token *jwt.Token) (any, error) {
			if _, ok := token.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, fmt.Errorf("syncobj: unexpected signing method %v", token.Header["alg"])
			}
			return v.publicKey, nil
		},
		jwt.WithValidMethods([]string{algEdDSA}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(v.timeFunc),
	)
	if err != nil || !token.Valid {
		return Claims{}, ErrInvalidToken
	}

	userID, ok := claims[v.userIDClaim].(string)
	if !ok || userID == "" {
		return Claims{}, ErrInvalidToken
	}

	return Claims{UserID: userID}, nil
}

func parseEd25519PublicPEM(pemValue string) (ed25519.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemValue))
	if block == nil {
		return nil, errors.New("syncobj: 验签公钥 PEM 解码失败")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("syncobj: 验签公钥解析失败: %w", err)
	}
	publicKey, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("syncobj: 验签公钥不是 Ed25519")
	}
	return publicKey, nil
}
