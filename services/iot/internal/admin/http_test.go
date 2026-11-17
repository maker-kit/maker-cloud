package admin

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPageAndSnapshotAreServed(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, nil))
	for _, target := range []string{"/admin/", "/admin/api/snapshot"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d", target, recorder.Code)
		}
	}
}

func TestAdminWriteRejectsCrossOrigin(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, nil))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/admin/api/devices", bytes.NewBufferString(`{"device_id":"device-a"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://evil.example")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestSnapshotJSONCannotContainCredentialFields(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, userDirectoryFake{
		users: []PublicUser{{UserID: "user-a", Name: "alice", DisplayName: "Alice"}},
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/api/snapshot", nil))
	body := recorder.Body.String()
	for _, forbidden := range []string{"password", "token", "secret", "private_key"} {
		if strings.Contains(strings.ToLower(body), forbidden) {
			t.Fatalf("snapshot leaked forbidden field %q: %s", forbidden, body)
		}
	}
}

func TestReadOnlyManagementRoutesExposeCredentialFreePagesAndDetails(t *testing.T) {
	device := OnboardingDevice{
		DeviceID: "device-real", DeviceName: "Laser", OwnerUserID: "user-a",
		AppID: "app-real", ProvisioningState: "ready", ClaimState: "ready", Presence: "online",
	}
	binding := DeviceBinding{
		UserID: "user-a", DeviceID: device.DeviceID, DeviceName: device.DeviceName,
		AppID: device.AppID, ProvisioningState: "ready", ClaimState: "ready", Presence: "online",
	}
	handler := NewHTTPHandler(NewService(&cloudFake{}, userDirectoryFake{
		users: []PublicUser{{UserID: "user-a", Name: "alice", DisplayName: "Alice"}},
	}, onboardingDirectoryFake{
		devices: OnboardingDevicePage{Items: []OnboardingDevice{device}, Limit: 25},
		device:  device, bindings: DeviceBindingPage{Items: []DeviceBinding{binding}, Limit: 25}, binding: binding,
	}))
	for _, target := range []string{
		"/admin/api/users?offset=0&limit=25&q=ali",
		"/admin/api/users/user-a",
		"/admin/api/onboarding/devices?claim_state=ready&presence=online",
		"/admin/api/onboarding/devices/device-real",
		"/admin/api/onboarding/bindings?user_id=user-a",
		"/admin/api/onboarding/bindings/device-real",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", target, recorder.Code, recorder.Body.String())
		}
		body := strings.ToLower(recorder.Body.String())
		for _, forbidden := range []string{"password", "credential_hash", "credential_salt", "claim_token", "claim_pin", "session_token", "private_key"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s leaked %q: %s", target, forbidden, body)
			}
		}
		if recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s Cache-Control = %q", target, recorder.Header().Get("Cache-Control"))
		}
	}
}

func TestReadOnlyManagementRoutesRejectInvalidPagination(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, userDirectoryFake{}, onboardingDirectoryFake{}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/api/users?limit=101", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestEmbeddedAdminUIUsesOnlyReadManagementAPIs(t *testing.T) {
	app, err := embeddedWeb.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(app)
	for _, endpoint := range []string{"./api/users", "./api/onboarding/devices", "./api/onboarding/bindings"} {
		if !strings.Contains(source, endpoint) {
			t.Fatalf("admin UI does not use %s", endpoint)
		}
	}
	for _, forbidden := range []string{"api/snapshot", "api/grants", `method: "POST"`, `method: "PUT"`, `method: "DELETE"`, "sample-user", "sample-device"} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("admin UI contains forbidden write or prototype marker %q", forbidden)
		}
	}
}
