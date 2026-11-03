// Package objectstore defines the object storage boundary. Implementations
// issue presigned URLs and inspect object metadata; file bytes never pass
// through the cloud service.
package objectstore

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalidArgument = errors.New("objectstore: invalid argument")
	ErrNotFound        = errors.New("objectstore: not found")
	ErrUnavailable     = errors.New("objectstore: unavailable")
)

type ObjectInfo struct {
	Size        int64
	ContentType string
}

type ObjectStore interface {
	PresignPut(ctx context.Context, key, contentType string, expiry time.Duration) (string, map[string]string, error)
	PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error)
	Stat(ctx context.Context, key string) (ObjectInfo, error)
}
