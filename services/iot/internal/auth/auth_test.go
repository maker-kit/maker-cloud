package auth

import "testing"

func TestNewOwnerAuthenticatorNotNil(t *testing.T) {
	if NewOwnerAuthenticator() == nil {
		t.Fatal("authenticator must not be nil")
	}
}
