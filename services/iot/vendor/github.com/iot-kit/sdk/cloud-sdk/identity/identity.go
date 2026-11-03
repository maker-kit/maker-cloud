// Package identity adapts the trusted owner context injected by the upstream
// trust boundary. It does not define, authenticate, or interpret upstream user
// identity.
package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

const OwnerHeader = "X-Iot-Owner-Id"

var ErrUnauthenticated = errors.New("identity: unauthenticated")

// OwnerAuthenticator is the replaceable consumption boundary for an opaque
// owner key. A future token-verifying adapter can implement this interface
// without changing Cloud_Core or either HTTP-facing facade.
type OwnerAuthenticator interface {
	Authenticate(context.Context, http.Header) (string, error)
}

// TrustedHeaderAuthenticator consumes one owner value supplied by a trusted
// gateway or internal service. It deliberately performs no signature, claims,
// or format interpretation.
type TrustedHeaderAuthenticator struct{}

func (TrustedHeaderAuthenticator) Authenticate(_ context.Context, headers http.Header) (string, error) {
	values := headers.Values(OwnerHeader)
	if len(values) != 1 {
		return "", ErrUnauthenticated
	}
	value := values[0]
	if value == "" || strings.TrimSpace(value) == "" || !utf8.ValidString(value) || len(value) > 512 {
		return "", ErrUnauthenticated
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", ErrUnauthenticated
		}
	}
	return value, nil
}
