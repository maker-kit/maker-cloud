package cam

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
)

type ownerContextKey struct{}

// WithOwner is for trusted transport adapters after verifying the User JWT.
// Ownership is deliberately absent from client request schemas.
func WithOwner(ctx context.Context, owner string) context.Context {
	return context.WithValue(ctx, ownerContextKey{}, owner)
}

func ownerFromContext(ctx context.Context) string {
	owner, _ := ctx.Value(ownerContextKey{}).(string)
	return owner
}

func ownerKey(owner, value string) string {
	return fmt.Sprintf("%x:%s", sha256.Sum256([]byte(owner)), value)
}

func (s *Service) ownerObjectRoot(owner string) string {
	return filepath.Join(s.objectRoot, fmt.Sprintf("%x", sha256.Sum256([]byte(owner))))
}
