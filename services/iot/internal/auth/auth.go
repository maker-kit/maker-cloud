// Package auth adapts real user JWTs and the legacy trusted owner header to
// cloud-sdk's opaque owner authentication boundary.
package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/identity"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/deviceclaim"
)

type ownerAuthenticator struct {
	verifier deviceclaim.TokenVerifier
	legacy   identity.TrustedHeaderAuthenticator
}

// NewOwnerAuthenticator enables JWT authentication when a verifier is
// configured while retaining the explicitly trusted dev header.
func NewOwnerAuthenticator(verifier deviceclaim.TokenVerifier) identity.OwnerAuthenticator {
	return &ownerAuthenticator{verifier: verifier}
}

func (a *ownerAuthenticator) Authenticate(ctx context.Context, headers http.Header) (string, error) {
	values := headers.Values("Authorization")
	if len(values) == 0 {
		return a.legacy.Authenticate(ctx, headers)
	}
	if len(values) != 1 || a.verifier == nil {
		return "", identity.ErrUnauthenticated
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", identity.ErrUnauthenticated
	}
	claims, err := a.verifier.Verify(parts[1])
	if err != nil || strings.TrimSpace(claims.UserID) == "" {
		return "", identity.ErrUnauthenticated
	}
	return claims.UserID, nil
}
