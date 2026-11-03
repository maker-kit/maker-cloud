// Package core composes cloud use cases shared by HTTP, MQTT, and MCP.
// Facades provide transport input and map results; business rules stay here.
package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/channel"
	"github.com/iot-kit/sdk/cloud-sdk/objectstore"
	"github.com/iot-kit/sdk/cloud-sdk/relay"
)

const (
	DefaultPresignTTL = 15 * time.Minute
	MaxPresignTTL     = 60 * time.Minute
)

type Config struct {
	DefaultPresignTTL time.Duration
	MaxPresignTTL     time.Duration
}

type PresignedUpload struct {
	ObjectKey string            `json:"object_key"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expires_at"`
}

type PresignedDownload struct {
	Method    string    `json:"method"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Service is the single business capability surface consumed by facades.
// OwnershipRef values can only come from an approved upstream contract.
type Service interface {
	RegisterDevice(ctx context.Context, ownershipRef, deviceID string) (binding.Device, error)
	GetDevice(ctx context.Context, ownershipRef, deviceID string) (binding.Device, error)
	ListDevices(ctx context.Context, ownershipRef string) ([]binding.Device, error)

	RegisterApp(ctx context.Context, ownershipRef, appID string) (binding.App, error)
	GetApp(ctx context.Context, ownershipRef, appID string) (binding.App, error)
	ListApps(ctx context.Context, ownershipRef string) ([]binding.App, error)

	PutGrant(ctx context.Context, ownershipRef string, grant binding.Grant) (binding.Grant, error)
	GetGrant(ctx context.Context, ownershipRef, appID, deviceID string) (binding.Grant, error)
	RevokeGrant(ctx context.Context, ownershipRef, appID, deviceID string) error

	HandleMQTTIngress(ctx context.Context, actualTopic string, raw []byte) error
	RelayAsApp(ctx context.Context, ownershipRef, appID string, raw []byte) error

	PresignUpload(ctx context.Context, ownershipRef, contentType string, ttl time.Duration) (PresignedUpload, error)
	PresignDownload(ctx context.Context, ownershipRef, objectKey string, ttl time.Duration) (PresignedDownload, error)
}

type Cloud struct {
	repo       binding.Repository
	relay      *relay.Relay
	objects    objectstore.ObjectStore
	defaultTTL time.Duration
	maxTTL     time.Duration
	now        func() time.Time
	random     io.Reader
}

func New(repo binding.Repository, ch channel.Channel, objects objectstore.ObjectStore, cfg Config) (*Cloud, error) {
	if repo == nil || ch == nil {
		return nil, fmt.Errorf("%w: repository and channel are required", ErrInvalidArgument)
	}
	if cfg.DefaultPresignTTL <= 0 {
		cfg.DefaultPresignTTL = DefaultPresignTTL
	}
	if cfg.MaxPresignTTL <= 0 {
		cfg.MaxPresignTTL = MaxPresignTTL
	}
	if cfg.DefaultPresignTTL > cfg.MaxPresignTTL || cfg.MaxPresignTTL > MaxPresignTTL {
		return nil, fmt.Errorf("%w: invalid presign TTL", ErrInvalidArgument)
	}
	return &Cloud{
		repo:       repo,
		relay:      relay.New(repo, ch),
		objects:    objects,
		defaultTTL: cfg.DefaultPresignTTL,
		maxTTL:     cfg.MaxPresignTTL,
		now:        time.Now,
		random:     rand.Reader,
	}, nil
}

func (c *Cloud) RegisterDevice(ctx context.Context, ownershipRef, deviceID string) (binding.Device, error) {
	if err := validateOwnerAndID(ownershipRef, deviceID); err != nil {
		return binding.Device{}, err
	}
	device, err := c.repo.CreateDevice(ctx, binding.Device{
		ID:           deviceID,
		OwnershipRef: ownershipRef,
		Status:       binding.StatusActive,
	})
	return device, mapBindingError(err)
}

func (c *Cloud) GetDevice(ctx context.Context, ownershipRef, deviceID string) (binding.Device, error) {
	if err := validateOwnerAndID(ownershipRef, deviceID); err != nil {
		return binding.Device{}, err
	}
	device, err := c.repo.GetDevice(ctx, ownershipRef, deviceID)
	return device, mapBindingError(err)
}

func (c *Cloud) ListDevices(ctx context.Context, ownershipRef string) ([]binding.Device, error) {
	if err := validateOwner(ownershipRef); err != nil {
		return nil, err
	}
	devices, err := c.repo.ListDevices(ctx, ownershipRef)
	if devices == nil {
		devices = []binding.Device{}
	}
	return devices, mapBindingError(err)
}

func (c *Cloud) RegisterApp(ctx context.Context, ownershipRef, appID string) (binding.App, error) {
	if err := validateOwnerAndID(ownershipRef, appID); err != nil {
		return binding.App{}, err
	}
	app, err := c.repo.CreateApp(ctx, binding.App{
		ID:           appID,
		OwnershipRef: ownershipRef,
		Status:       binding.StatusActive,
	})
	return app, mapBindingError(err)
}

func (c *Cloud) GetApp(ctx context.Context, ownershipRef, appID string) (binding.App, error) {
	if err := validateOwnerAndID(ownershipRef, appID); err != nil {
		return binding.App{}, err
	}
	app, err := c.repo.GetApp(ctx, ownershipRef, appID)
	return app, mapBindingError(err)
}

func (c *Cloud) ListApps(ctx context.Context, ownershipRef string) ([]binding.App, error) {
	if err := validateOwner(ownershipRef); err != nil {
		return nil, err
	}
	apps, err := c.repo.ListApps(ctx, ownershipRef)
	if apps == nil {
		apps = []binding.App{}
	}
	return apps, mapBindingError(err)
}

func (c *Cloud) PutGrant(ctx context.Context, ownershipRef string, grant binding.Grant) (binding.Grant, error) {
	if err := validateOwner(ownershipRef); err != nil {
		return binding.Grant{}, err
	}
	if !binding.ValidID(grant.AppID) || !binding.ValidID(grant.DeviceID) ||
		(!grant.AppToDevice && !grant.DeviceToApp) {
		return binding.Grant{}, ErrInvalidArgument
	}
	created, err := c.repo.PutGrant(ctx, ownershipRef, grant)
	return created, mapBindingError(err)
}

func (c *Cloud) GetGrant(ctx context.Context, ownershipRef, appID, deviceID string) (binding.Grant, error) {
	if err := validateGrantKey(ownershipRef, appID, deviceID); err != nil {
		return binding.Grant{}, err
	}
	grant, err := c.repo.GetGrant(ctx, ownershipRef, appID, deviceID)
	return grant, mapBindingError(err)
}

func (c *Cloud) RevokeGrant(ctx context.Context, ownershipRef, appID, deviceID string) error {
	if err := validateGrantKey(ownershipRef, appID, deviceID); err != nil {
		return err
	}
	return mapBindingError(c.repo.DeleteGrant(ctx, ownershipRef, appID, deviceID))
}

func (c *Cloud) HandleMQTTIngress(ctx context.Context, actualTopic string, raw []byte) error {
	return mapRelayError(c.relay.HandleIngress(ctx, actualTopic, raw))
}

func (c *Cloud) RelayAsApp(ctx context.Context, ownershipRef, appID string, raw []byte) error {
	if err := validateOwnerAndID(ownershipRef, appID); err != nil {
		return err
	}
	return mapRelayError(c.relay.RelayAsApp(ctx, ownershipRef, appID, raw))
}

func (c *Cloud) PresignUpload(ctx context.Context, ownershipRef, contentType string, ttl time.Duration) (PresignedUpload, error) {
	if err := validateOwner(ownershipRef); err != nil {
		return PresignedUpload{}, err
	}
	if c.objects == nil {
		return PresignedUpload{}, ErrUnavailable
	}
	normalizedType, err := normalizeContentType(contentType)
	if err != nil {
		return PresignedUpload{}, err
	}
	effectiveTTL, err := c.effectiveTTL(ttl)
	if err != nil {
		return PresignedUpload{}, err
	}
	key, err := newObjectKey(ownershipRef, c.random)
	if err != nil {
		return PresignedUpload{}, ErrUnavailable
	}
	if _, err := c.repo.CreateFileObject(ctx, binding.FileObject{
		ObjectKey:    key,
		OwnershipRef: ownershipRef,
		ContentType:  normalizedType,
	}); err != nil {
		return PresignedUpload{}, mapBindingError(err)
	}
	url, headers, err := c.objects.PresignPut(ctx, key, normalizedType, effectiveTTL)
	if err != nil {
		return PresignedUpload{}, mapObjectStoreError(err)
	}
	if headers == nil {
		headers = map[string]string{}
	}
	return PresignedUpload{
		ObjectKey: key,
		Method:    "PUT",
		URL:       url,
		Headers:   headers,
		ExpiresAt: c.now().Add(effectiveTTL).UTC(),
	}, nil
}

func (c *Cloud) PresignDownload(ctx context.Context, ownershipRef, objectKey string, ttl time.Duration) (PresignedDownload, error) {
	if err := validateOwner(ownershipRef); err != nil {
		return PresignedDownload{}, err
	}
	if strings.TrimSpace(objectKey) == "" {
		return PresignedDownload{}, ErrInvalidArgument
	}
	if c.objects == nil {
		return PresignedDownload{}, ErrUnavailable
	}
	effectiveTTL, err := c.effectiveTTL(ttl)
	if err != nil {
		return PresignedDownload{}, err
	}
	if _, err := c.repo.GetFileObject(ctx, ownershipRef, objectKey); err != nil {
		return PresignedDownload{}, mapBindingError(err)
	}
	if _, err := c.objects.Stat(ctx, objectKey); err != nil {
		return PresignedDownload{}, mapObjectStoreError(err)
	}
	url, err := c.objects.PresignGet(ctx, objectKey, effectiveTTL)
	if err != nil {
		return PresignedDownload{}, mapObjectStoreError(err)
	}
	return PresignedDownload{
		Method:    "GET",
		URL:       url,
		ExpiresAt: c.now().Add(effectiveTTL).UTC(),
	}, nil
}

func (c *Cloud) effectiveTTL(ttl time.Duration) (time.Duration, error) {
	if ttl == 0 {
		ttl = c.defaultTTL
	}
	if ttl < 0 || ttl > c.maxTTL {
		return 0, ErrInvalidArgument
	}
	return ttl, nil
}

func normalizeContentType(value string) (string, error) {
	mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(value))
	if err != nil || mediaType == "" {
		return "", ErrInvalidArgument
	}
	return mime.FormatMediaType(mediaType, params), nil
}

func newObjectKey(ownershipRef string, random io.Reader) (string, error) {
	sum := sha256.Sum256([]byte(ownershipRef))
	var suffix [16]byte
	if _, err := io.ReadFull(random, suffix[:]); err != nil {
		return "", err
	}
	return "owners/" + hex.EncodeToString(sum[:]) + "/" + hex.EncodeToString(suffix[:]), nil
}

func validateOwner(ownershipRef string) error {
	if strings.TrimSpace(ownershipRef) == "" {
		return ErrUnauthenticated
	}
	return nil
}

func validateOwnerAndID(ownershipRef, id string) error {
	if err := validateOwner(ownershipRef); err != nil {
		return err
	}
	if !binding.ValidID(id) {
		return ErrInvalidArgument
	}
	return nil
}

func validateGrantKey(ownershipRef, appID, deviceID string) error {
	if err := validateOwner(ownershipRef); err != nil {
		return err
	}
	if !binding.ValidID(appID) || !binding.ValidID(deviceID) {
		return ErrInvalidArgument
	}
	return nil
}

func mapBindingError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, binding.ErrInvalidArgument):
		return wrap(CodeInvalidArgument, err)
	case errors.Is(err, binding.ErrNotFound):
		return wrap(CodeNotFound, err)
	case errors.Is(err, binding.ErrExists):
		return wrap(CodeConflict, err)
	case errors.Is(err, binding.ErrForbidden):
		return wrap(CodeForbidden, err)
	default:
		return wrap(CodeUnavailable, err)
	}
}

func mapRelayError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, relay.ErrForbidden), errors.Is(err, relay.ErrDenied):
		return wrap(CodeForbidden, err)
	case errors.Is(err, relay.ErrInvalidIngress),
		errors.Is(err, relay.ErrBadFrame),
		errors.Is(err, relay.ErrSourceMismatch),
		errors.Is(err, relay.ErrInvalidTarget):
		return wrap(CodeInvalidArgument, err)
	default:
		return wrap(CodeUnavailable, err)
	}
}

func mapObjectStoreError(err error) error {
	switch {
	case errors.Is(err, objectstore.ErrInvalidArgument):
		return wrap(CodeInvalidArgument, err)
	case errors.Is(err, objectstore.ErrNotFound):
		return wrap(CodeNotFound, err)
	default:
		return wrap(CodeUnavailable, err)
	}
}
