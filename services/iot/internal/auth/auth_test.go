package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/iot-kit/sdk/cloud-sdk/identity"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/deviceclaim"
)

type verifierStub struct{}

func (verifierStub) Verify(token string) (deviceclaim.Claims, error) {
	if token != "valid-token" {
		return deviceclaim.Claims{}, deviceclaim.ErrUnauthenticated
	}
	return deviceclaim.Claims{UserID: "real-user"}, nil
}

func TestOwnerAuthenticatorUsesBearerJWTSubject(t *testing.T) {
	authenticator := NewOwnerAuthenticator(verifierStub{})
	headers := http.Header{"Authorization": {"Bearer valid-token"}, identity.OwnerHeader: {"demo-owner"}}
	owner, err := authenticator.Authenticate(context.Background(), headers)
	if err != nil || owner != "real-user" {
		t.Fatalf("Authenticate() = %q, %v", owner, err)
	}
}

func TestOwnerAuthenticatorDoesNotDowngradeInvalidBearer(t *testing.T) {
	authenticator := NewOwnerAuthenticator(verifierStub{})
	headers := http.Header{"Authorization": {"Bearer invalid-token"}, identity.OwnerHeader: {"demo-owner"}}
	if _, err := authenticator.Authenticate(context.Background(), headers); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatalf("Authenticate() error = %v", err)
	}
}

func TestOwnerAuthenticatorRetainsLegacyTrustedHeader(t *testing.T) {
	authenticator := NewOwnerAuthenticator(verifierStub{})
	headers := http.Header{identity.OwnerHeader: {"demo-owner"}}
	owner, err := authenticator.Authenticate(context.Background(), headers)
	if err != nil || owner != "demo-owner" {
		t.Fatalf("Authenticate() = %q, %v", owner, err)
	}
}
