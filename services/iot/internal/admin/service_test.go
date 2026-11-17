package admin

import (
	"context"
	"testing"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
)

type cloudFake struct {
	owners  []string
	devices []binding.Device
	apps    []binding.App
	grants  map[string]binding.Grant
}

func (f *cloudFake) owner(owner string) { f.owners = append(f.owners, owner) }

func (f *cloudFake) RegisterDevice(_ context.Context, owner, deviceID string) (binding.Device, error) {
	f.owner(owner)
	return binding.Device{ID: deviceID, Status: binding.StatusActive}, nil
}
func (f *cloudFake) ListDevices(_ context.Context, owner string) ([]binding.Device, error) {
	f.owner(owner)
	return f.devices, nil
}
func (f *cloudFake) ListApps(_ context.Context, owner string) ([]binding.App, error) {
	f.owner(owner)
	return f.apps, nil
}
func (f *cloudFake) GetGrant(_ context.Context, owner, appID, deviceID string) (binding.Grant, error) {
	f.owner(owner)
	grant, ok := f.grants[appID+"\x00"+deviceID]
	if !ok {
		return binding.Grant{}, core.ErrNotFound
	}
	return grant, nil
}
func (f *cloudFake) PutGrant(_ context.Context, owner string, grant binding.Grant) (binding.Grant, error) {
	f.owner(owner)
	return grant, nil
}
func (f *cloudFake) RevokeGrant(_ context.Context, owner, _, _ string) error {
	f.owner(owner)
	return nil
}

type userDirectoryFake struct {
	users []PublicUser
	err   error
}

type onboardingDirectoryFake struct {
	devices  OnboardingDevicePage
	device   OnboardingDevice
	bindings DeviceBindingPage
	binding  DeviceBinding
}

func (f onboardingDirectoryFake) ListDevices(context.Context, DeviceQuery) (OnboardingDevicePage, error) {
	return f.devices, nil
}

func (f onboardingDirectoryFake) GetDevice(context.Context, string) (OnboardingDevice, error) {
	return f.device, nil
}

func (f onboardingDirectoryFake) ListBindings(context.Context, BindingQuery) (DeviceBindingPage, error) {
	return f.bindings, nil
}

func (f onboardingDirectoryFake) GetBinding(context.Context, string) (DeviceBinding, error) {
	return f.binding, nil
}

func (f userDirectoryFake) ListPublicUsers(context.Context) ([]PublicUser, error) {
	return f.users, f.err
}

func TestSnapshotKeepsIdentityDomainsSeparate(t *testing.T) {
	cloud := &cloudFake{
		devices: []binding.Device{{ID: "device-a", Status: binding.StatusActive}},
		apps:    []binding.App{{ID: "app-a", Status: binding.StatusActive}},
		grants: map[string]binding.Grant{
			"app-a\x00device-a": {AppID: "app-a", DeviceID: "device-a", AppToDevice: true},
		},
	}
	service := NewService(cloud, userDirectoryFake{users: []PublicUser{{UserID: "user-a", Name: "alice"}}})
	snapshot, err := service.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.IdentityLinked || snapshot.OwnerID != DemoOwnerID {
		t.Fatalf("identity state = %+v", snapshot)
	}
	if len(snapshot.Users) != 1 || len(snapshot.Devices) != 1 || len(snapshot.Grants) != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Devices[0].OwnerID != DemoOwnerID || snapshot.Grants[0].OwnerID != DemoOwnerID {
		t.Fatal("IoT ownership not explicit")
	}
}

func TestAllMutationsUseFixedDemoOwner(t *testing.T) {
	cloud := &cloudFake{}
	service := NewService(cloud, nil)
	if _, err := service.BindDevice(t.Context(), "device-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PutGrant(t.Context(), "app-a", "device-a", true, false); err != nil {
		t.Fatal(err)
	}
	if err := service.RevokeGrant(t.Context(), "app-a", "device-a"); err != nil {
		t.Fatal(err)
	}
	if len(cloud.owners) != 3 {
		t.Fatalf("owners = %v", cloud.owners)
	}
	for _, owner := range cloud.owners {
		if owner != DemoOwnerID {
			t.Fatalf("owner = %q", owner)
		}
	}
}

func TestUnavailableUserDirectoryIsNotReportedAsEmpty(t *testing.T) {
	service := NewService(&cloudFake{}, nil)
	snapshot, err := service.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.UserSource.Status != "unavailable" || snapshot.UserSource.Status == "empty" {
		t.Fatalf("source = %+v", snapshot.UserSource)
	}
}

func TestUserDirectorySearchAndPaginationAreAppliedBeforeExposure(t *testing.T) {
	service := NewService(&cloudFake{}, userDirectoryFake{users: []PublicUser{
		{UserID: "user-a", Name: "alice", DisplayName: "Alice"},
		{UserID: "user-b", Name: "bob", DisplayName: "Workshop"},
		{UserID: "user-c", Name: "carol", DisplayName: "Alice Team"},
	}})
	page, err := service.ListUsers(t.Context(), ListQuery{Query: "ALICE", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].UserID != "user-a" || !page.HasMore || page.NextOffset != 1 {
		t.Fatalf("page = %+v", page)
	}
	page, err = service.ListUsers(t.Context(), ListQuery{Query: "alice", Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].UserID != "user-c" || page.HasMore || page.NextOffset != 0 {
		t.Fatalf("second page = %+v", page)
	}
}

func TestOnboardingReadsRemainSeparateFromLegacySnapshot(t *testing.T) {
	device := OnboardingDevice{DeviceID: "real-device", OwnerUserID: "user-real", ClaimState: "ready"}
	binding := DeviceBinding{DeviceID: device.DeviceID, UserID: device.OwnerUserID, ClaimState: "ready"}
	service := NewService(&cloudFake{}, nil, onboardingDirectoryFake{
		devices: OnboardingDevicePage{Items: []OnboardingDevice{device}, Limit: 25},
		device:  device, bindings: DeviceBindingPage{Items: []DeviceBinding{binding}, Limit: 25}, binding: binding,
	})
	page, err := service.ListOnboardingDevices(t.Context(), DeviceQuery{})
	if err != nil || len(page.Items) != 1 || page.Items[0].OwnerUserID != "user-real" {
		t.Fatalf("devices = %+v, %v", page, err)
	}
	bindings, err := service.ListDeviceBindings(t.Context(), BindingQuery{})
	if err != nil || len(bindings.Items) != 1 || bindings.Items[0].UserID != "user-real" {
		t.Fatalf("bindings = %+v, %v", bindings, err)
	}
	snapshot, err := service.Snapshot(t.Context())
	if err != nil || snapshot.IdentityLinked || len(snapshot.Devices) != 0 {
		t.Fatalf("legacy snapshot = %+v, %v", snapshot, err)
	}
}
