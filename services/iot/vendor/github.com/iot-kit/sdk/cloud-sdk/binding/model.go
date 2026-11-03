// Package binding owns cloud resource records, explicit grants, and file
// metadata persistence. It consumes an ownership reference supplied by an
// approved upstream contract; it does not define or authenticate user identity.
package binding

import (
	"context"
	"errors"
	"time"
)

// Status is the lifecycle state of an app or device.
type Status string

const (
	StatusActive   Status = "active"
	StatusDisabled Status = "disabled"
)

// ResourceKind is the cloud-side resource namespace used in MQTT topics and
// Frame roles. It is not an upstream identity kind.
type ResourceKind string

const (
	ResourceApp    ResourceKind = "app"
	ResourceDevice ResourceKind = "device"
)

// Principal is the cloud resource inferred from an authenticated broker topic.
type Principal struct {
	Kind ResourceKind
	ID   string
}

// Device is a registered device. OwnershipRef is an opaque value supplied by an
// approved upstream contract; this package assigns it no identity semantics.
type Device struct {
	ID           string `json:"device_id"`
	OwnershipRef string `json:"-"`
	Status       Status `json:"status"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// App is a registered application. OwnershipRef is an opaque value supplied by
// an approved upstream contract.
type App struct {
	ID           string `json:"app_id"`
	OwnershipRef string `json:"-"`
	Status       Status `json:"status"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// Grant records independent app-to-device and device-to-app permissions.
type Grant struct {
	AppID       string `json:"app_id"`
	DeviceID    string `json:"device_id"`
	AppToDevice bool   `json:"app_to_device"`
	DeviceToApp bool   `json:"device_to_app"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// FileObject is upload metadata. It stores a generated object key and the
// ownership reference that was present when the key was issued.
type FileObject struct {
	ObjectKey    string `json:"object_key"`
	OwnershipRef string `json:"-"`
	ContentType  string `json:"content_type"`
	CreatedAt    int64  `json:"created_at"`
}

var (
	ErrNotFound        = errors.New("binding: not found")
	ErrExists          = errors.New("binding: already exists")
	ErrInvalidArgument = errors.New("binding: invalid argument")
	ErrForbidden       = errors.New("binding: forbidden")
)

// Repository is the persistence boundary used by the relay and future shared
// core. All ownership-constrained queries bind both resource ID and ownership
// reference in SQL rather than filtering after a broad read.
type Repository interface {
	CreateDevice(ctx context.Context, device Device) (Device, error)
	GetDevice(ctx context.Context, ownershipRef, deviceID string) (Device, error)
	ListDevices(ctx context.Context, ownershipRef string) ([]Device, error)

	CreateApp(ctx context.Context, app App) (App, error)
	GetApp(ctx context.Context, ownershipRef, appID string) (App, error)
	ListApps(ctx context.Context, ownershipRef string) ([]App, error)

	PutGrant(ctx context.Context, ownershipRef string, grant Grant) (Grant, error)
	GetGrant(ctx context.Context, ownershipRef, appID, deviceID string) (Grant, error)
	DeleteGrant(ctx context.Context, ownershipRef, appID, deviceID string) error

	// AuthorizeRelay verifies both resources are active, share one ownership
	// reference, and the requested direction has an explicit grant.
	AuthorizeRelay(ctx context.Context, source, target Principal) error

	CreateFileObject(ctx context.Context, object FileObject) (FileObject, error)
	GetFileObject(ctx context.Context, ownershipRef, objectKey string) (FileObject, error)

	Close() error
}

// ValidID reports whether id is safe in one MQTT topic level.
func ValidID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.', r == '_', r == ':', r == '-':
		default:
			return false
		}
	}
	return true
}

func validStatus(status Status) bool {
	return status == StatusActive || status == StatusDisabled
}

func validOwnershipRef(ref string) bool {
	return ref != ""
}

func nowUnix() int64 {
	return time.Now().Unix()
}
