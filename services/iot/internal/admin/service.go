// Package admin provides the local demo administration application boundary.
// It keeps maker-specific concepts outside cloud-sdk and fixes every mutation
// to the dev-only demo owner.
package admin

import (
	"context"
	"errors"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
)

const DemoOwnerID = "demo-owner"

var ErrUnavailable = errors.New("admin: service unavailable")

// Cloud is the narrow subset of IoT capabilities needed by local admin.
type Cloud interface {
	RegisterDevice(ctx context.Context, ownershipRef, deviceID string) (binding.Device, error)
	ListDevices(ctx context.Context, ownershipRef string) ([]binding.Device, error)
	ListApps(ctx context.Context, ownershipRef string) ([]binding.App, error)
	GetGrant(ctx context.Context, ownershipRef, appID, deviceID string) (binding.Grant, error)
	PutGrant(ctx context.Context, ownershipRef string, grant binding.Grant) (binding.Grant, error)
	RevokeGrant(ctx context.Context, ownershipRef, appID, deviceID string) error
}

// UserDirectory is the approved application contract implemented by the
// services/user MCP adapter.
type UserDirectory interface {
	ListPublicUsers(ctx context.Context) ([]PublicUser, error)
}

type Service struct {
	cloud      Cloud
	users      UserDirectory
	onboarding OnboardingDirectory
}

func NewService(cloud Cloud, users UserDirectory, onboarding ...OnboardingDirectory) *Service {
	service := &Service{cloud: cloud, users: users}
	if len(onboarding) > 0 {
		service.onboarding = onboarding[0]
	}
	return service
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	if s == nil || s.cloud == nil {
		return Snapshot{}, ErrUnavailable
	}

	devices, err := s.cloud.ListDevices(ctx, DemoOwnerID)
	if err != nil {
		return Snapshot{}, err
	}
	apps, err := s.cloud.ListApps(ctx, DemoOwnerID)
	if err != nil {
		return Snapshot{}, err
	}
	grants, err := s.listGrants(ctx, apps, devices)
	if err != nil {
		return Snapshot{}, err
	}

	users, source := s.listUsers(ctx)
	return Snapshot{
		OwnerID:        DemoOwnerID,
		IdentityLinked: false,
		IdentityNote:   "账号用户与 IoT owner 尚未接通；demo-owner 是 dev-only 可信 owner，不代表任一账号用户。",
		UserSource:     source,
		Users:          users,
		Devices:        toDevices(devices),
		Apps:           toApps(apps),
		Grants:         grants,
	}, nil
}

func (s *Service) BindDevice(ctx context.Context, deviceID string) (Device, error) {
	if s == nil || s.cloud == nil {
		return Device{}, ErrUnavailable
	}
	device, err := s.cloud.RegisterDevice(ctx, DemoOwnerID, deviceID)
	if err != nil {
		return Device{}, err
	}
	return toDevice(device), nil
}

func (s *Service) PutGrant(ctx context.Context, appID, deviceID string, appToDevice, deviceToApp bool) (Grant, error) {
	if s == nil || s.cloud == nil {
		return Grant{}, ErrUnavailable
	}
	grant, err := s.cloud.PutGrant(ctx, DemoOwnerID, binding.Grant{
		AppID:       appID,
		DeviceID:    deviceID,
		AppToDevice: appToDevice,
		DeviceToApp: deviceToApp,
	})
	if err != nil {
		return Grant{}, err
	}
	return toGrant(grant), nil
}

func (s *Service) RevokeGrant(ctx context.Context, appID, deviceID string) error {
	if s == nil || s.cloud == nil {
		return ErrUnavailable
	}
	return s.cloud.RevokeGrant(ctx, DemoOwnerID, appID, deviceID)
}

func (s *Service) ListUsers(ctx context.Context, query ListQuery) (PublicUserPage, error) {
	query = normalizeListQuery(query)
	if err := validateListQuery(query); err != nil {
		return PublicUserPage{}, err
	}
	if s == nil || s.users == nil {
		return PublicUserPage{}, ErrUnavailable
	}
	users, err := s.users.ListPublicUsers(ctx)
	if err != nil {
		return PublicUserPage{}, ErrUnavailable
	}
	filtered := make([]PublicUser, 0, len(users))
	needle := strings.ToLower(query.Query)
	for _, user := range users {
		if needle == "" || strings.Contains(strings.ToLower(user.UserID), needle) ||
			strings.Contains(strings.ToLower(user.Name), needle) ||
			strings.Contains(strings.ToLower(user.DisplayName), needle) {
			filtered = append(filtered, user)
		}
	}
	if query.Offset >= len(filtered) {
		return PublicUserPage{Items: []PublicUser{}, Offset: query.Offset, Limit: query.Limit}, nil
	}
	end := min(len(filtered), query.Offset+query.Limit+1)
	items, hasMore := trimPage(filtered[query.Offset:end], query.Limit)
	return PublicUserPage{
		Items: items, Offset: query.Offset, Limit: query.Limit,
		HasMore: hasMore, NextOffset: nextOffset(query.Offset, len(items), hasMore),
	}, nil
}

func (s *Service) GetUser(ctx context.Context, userID string) (PublicUser, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return PublicUser{}, core.ErrInvalidArgument
	}
	if s == nil || s.users == nil {
		return PublicUser{}, ErrUnavailable
	}
	users, err := s.users.ListPublicUsers(ctx)
	if err != nil {
		return PublicUser{}, ErrUnavailable
	}
	for _, user := range users {
		if user.UserID == userID {
			return user, nil
		}
	}
	return PublicUser{}, core.ErrNotFound
}

func (s *Service) ListOnboardingDevices(ctx context.Context, query DeviceQuery) (OnboardingDevicePage, error) {
	if s == nil || s.onboarding == nil {
		return OnboardingDevicePage{}, ErrUnavailable
	}
	return s.onboarding.ListDevices(ctx, query)
}

func (s *Service) GetOnboardingDevice(ctx context.Context, deviceID string) (OnboardingDevice, error) {
	if s == nil || s.onboarding == nil {
		return OnboardingDevice{}, ErrUnavailable
	}
	return s.onboarding.GetDevice(ctx, deviceID)
}

func (s *Service) ListDeviceBindings(ctx context.Context, query BindingQuery) (DeviceBindingPage, error) {
	if s == nil || s.onboarding == nil {
		return DeviceBindingPage{}, ErrUnavailable
	}
	return s.onboarding.ListBindings(ctx, query)
}

func (s *Service) GetDeviceBinding(ctx context.Context, deviceID string) (DeviceBinding, error) {
	if s == nil || s.onboarding == nil {
		return DeviceBinding{}, ErrUnavailable
	}
	return s.onboarding.GetBinding(ctx, deviceID)
}

func (s *Service) listUsers(ctx context.Context) ([]PublicUser, SourceState) {
	if s.users == nil {
		return []PublicUser{}, SourceState{
			Status:  "unavailable",
			Message: "用户服务未连接。",
		}
	}
	users, err := s.users.ListPublicUsers(ctx)
	if err != nil {
		return []PublicUser{}, SourceState{
			Status:  "unavailable",
			Message: "用户服务未连接。",
		}
	}
	if users == nil {
		users = []PublicUser{}
	}
	if len(users) == 0 {
		return users, SourceState{Status: "empty", Message: "用户服务已连接，当前没有账号。"}
	}
	return users, SourceState{Status: "ready", Message: "用户服务已连接。"}
}

func (s *Service) listGrants(ctx context.Context, apps []binding.App, devices []binding.Device) ([]Grant, error) {
	grants := []Grant{}
	for _, app := range apps {
		for _, device := range devices {
			grant, err := s.cloud.GetGrant(ctx, DemoOwnerID, app.ID, device.ID)
			if errors.Is(err, core.ErrNotFound) || core.CodeOf(err) == core.CodeNotFound {
				continue
			}
			if err != nil {
				return nil, err
			}
			grants = append(grants, toGrant(grant))
		}
	}
	return grants, nil
}

func toDevices(in []binding.Device) []Device {
	out := make([]Device, 0, len(in))
	for _, device := range in {
		out = append(out, toDevice(device))
	}
	return out
}

func toDevice(device binding.Device) Device {
	return Device{
		DeviceID: device.ID,
		OwnerID:  DemoOwnerID,
		Status:   string(device.Status),
		Created:  device.CreatedAt,
		Updated:  device.UpdatedAt,
	}
}

func toApps(in []binding.App) []App {
	out := make([]App, 0, len(in))
	for _, app := range in {
		out = append(out, App{
			AppID:   app.ID,
			OwnerID: DemoOwnerID,
			Status:  string(app.Status),
			Created: app.CreatedAt,
			Updated: app.UpdatedAt,
		})
	}
	return out
}

func toGrant(grant binding.Grant) Grant {
	return Grant{
		AppID:       grant.AppID,
		DeviceID:    grant.DeviceID,
		OwnerID:     DemoOwnerID,
		AppToDevice: grant.AppToDevice,
		DeviceToApp: grant.DeviceToApp,
		Created:     grant.CreatedAt,
		Updated:     grant.UpdatedAt,
	}
}
