package photo

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iot-kit/sdk/cloud-sdk/identity"
)

func TestHTTPRequiresOwner(t *testing.T) {
	service, _, _, _ := testService()
	handler := NewHTTPHandler(service, identity.TrustedHeaderAuthenticator{})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/cameras", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
}

func TestHTTPBindsAndReadsCamera(t *testing.T) {
	service, _, _, _ := testService()
	handler := NewHTTPHandler(service, identity.TrustedHeaderAuthenticator{})
	body := `{
		"camera_id":"camera-A",
		"device_id":"A",
		"capabilities":{"capture_still":true,"content_types":["image/jpeg"],"max_width_px":1920,"max_height_px":1080},
		"profile":{"workspace_id":"bed-main","width_mm":500,"height_mm":300,"origin":"device_profile","axes":"device_profile","device_config_revision":"config-9"}
	}`
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/cameras", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(identity.OwnerHeader, "demo-owner")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"mqtt_username":"device:camera-A"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/v1/cameras/camera-A", nil)
	request.Header.Set(identity.OwnerHeader, "demo-owner")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"binding_revision"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestHTTPRejectsUnknownFields(t *testing.T) {
	service, _, _, _ := testService()
	handler := NewHTTPHandler(service, identity.TrustedHeaderAuthenticator{})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/cameras", strings.NewReader(`{"unexpected":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(identity.OwnerHeader, "demo-owner")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
