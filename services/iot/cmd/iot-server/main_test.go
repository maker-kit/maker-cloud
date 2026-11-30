package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/identity"
	iotauth "github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/auth"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/deviceclaim"
)

type fileTicketVerifier struct{}

func (fileTicketVerifier) Verify(token string) (deviceclaim.Claims, error) {
	switch token {
	case "real-token":
		return deviceclaim.Claims{UserID: "real-user"}, nil
	case "other-token":
		return deviceclaim.Claims{UserID: "other-user"}, nil
	default:
		return deviceclaim.Claims{}, deviceclaim.ErrUnauthenticated
	}
}

type fileTicketCloud struct {
	core.Service
	uploadOwner   string
	downloadOwner string
}

func (c *fileTicketCloud) PresignUpload(_ context.Context, owner, _ string, _ time.Duration) (core.PresignedUpload, error) {
	c.uploadOwner = owner
	return core.PresignedUpload{ObjectKey: "owners/hash/object", Method: http.MethodPut}, nil
}

func (c *fileTicketCloud) PresignDownload(_ context.Context, owner, _ string, _ time.Duration) (core.PresignedDownload, error) {
	c.downloadOwner = owner
	if owner != "real-user" {
		return core.PresignedDownload{}, core.ErrForbidden
	}
	return core.PresignedDownload{Method: http.MethodGet}, nil
}

func setMinimalConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"IOT_ENV",
		"IOT_HTTP_ADDR",
		"IOT_MCP_PATH",
		"IOT_DATABASE_URL",
		"IOT_BROKER_URL",
		"IOT_BROKER_USERNAME",
		"IOT_BROKER_PASSWORD_FILE",
		"IOT_BROKER_CA_FILE",
		"IOT_S3_ENDPOINT",
		"IOT_S3_REGION",
		"IOT_S3_BUCKET",
		"IOT_S3_PATH_STYLE",
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN",
		"IOT_PRESIGN_DEFAULT_TTL",
		"IOT_PRESIGN_MAX_TTL",
		"IOT_ADMIN_ENABLED",
		"IOT_ADMIN_USER_MCP_URL",
		"IOT_DEVICE_ONBOARDING_ENABLED",
		"IOT_PUBLIC_BROKER_URL",
		"IOT_BROKER_ADMIN_USERNAME",
		"IOT_BROKER_ADMIN_PASSWORD_FILE",
		"IOT_USER_VERIFICATION_PUBLIC_KEY",
		"IOT_DEVICE_CLAIM_TTL",
		"IOT_DEVICE_SESSION_TTL",
		"IOT_DEVICE_PRESENCE_TTL",
		"IOT_COMMUNITY_ARTIFACT_OWNER_ID",
		"IOT_COMMUNITY_ARTIFACT_TOKEN_FILE",
		"IOT_BROWSER_WS_ENABLED",
		"IOT_BROWSER_ORIGINS",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("IOT_DATABASE_URL", "postgres://iot@localhost/iot")
	t.Setenv("IOT_S3_BUCKET", "iot-private")
}

func TestLoadConfigDefaultsToLoopback(t *testing.T) {
	setMinimalConfigEnv(t)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != "127.0.0.1:8080" {
		t.Fatalf("default address = %q, want loopback", cfg.HTTPAddr)
	}
	if cfg.MCPPath != "/mcp" {
		t.Fatalf("default MCP path = %q, want /mcp", cfg.MCPPath)
	}
	if cfg.BrowserWSEnabled {
		t.Fatal("browser WebSocket must default to disabled")
	}
}

func TestBrowserWebSocketRequiresUserVerificationAndExactOrigins(t *testing.T) {
	setMinimalConfigEnv(t)
	t.Setenv("IOT_BROWSER_WS_ENABLED", "true")
	if _, err := loadConfig(); err == nil {
		t.Fatal("browser transport enabled without user verification key")
	}
	t.Setenv("IOT_USER_VERIFICATION_PUBLIC_KEY", "parsed-later-at-assembly")
	t.Setenv("IOT_BROWSER_ORIGINS", "*")
	if _, err := loadConfig(); err == nil {
		t.Fatal("wildcard browser origin accepted")
	}
	t.Setenv("IOT_BROWSER_ORIGINS", "http://127.0.0.1:4173")
	cfg, err := loadConfig()
	if err != nil || !cfg.BrowserWSEnabled || len(cfg.BrowserOrigins) != 1 {
		t.Fatalf("explicit browser config rejected: %v", err)
	}
}

func TestBrowserFrameRouteIsOptIn(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var frameHandler http.Handler
		if enabled {
			frameHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
		}
		handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", false, nil, nil, nil, nil, nil, nil, frameHandler)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/frames/ws", nil))
		want := http.StatusNotFound
		if enabled {
			want = http.StatusNoContent
		}
		if response.Code != want {
			t.Fatalf("enabled=%v: status=%d, want=%d", enabled, response.Code, want)
		}
	}
}

func TestLoadConfigRejectsPlaintextMQTTInProd(t *testing.T) {
	setMinimalConfigEnv(t)
	t.Setenv("IOT_ENV", "prod")
	t.Setenv("IOT_BROKER_URL", "mqtt://broker:1883")
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "mqtts://") {
		t.Fatalf("error = %v, want prod mqtts validation", err)
	}
}

func TestLoadConfigMasksPasswordFileErrors(t *testing.T) {
	setMinimalConfigEnv(t)
	secretPath := filepath.Join(t.TempDir(), "broker-password-path-must-not-leak")
	t.Setenv("IOT_BROKER_PASSWORD_FILE", secretPath)
	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected missing password file error")
	}
	if strings.Contains(err.Error(), secretPath) || strings.Contains(err.Error(), "path-must-not-leak") {
		t.Fatalf("password file path leaked in error: %v", err)
	}
}

func TestLoadConfigRejectsUnsafeMCPPath(t *testing.T) {
	for _, value := range []string{"/", "/healthz", "/v1", "/v1/devices", "/admin", "/admin/mcp", "mcp", "/mcp/", "/mcp?x=1"} {
		t.Run(value, func(t *testing.T) {
			setMinimalConfigEnv(t)
			t.Setenv("IOT_MCP_PATH", value)
			if _, err := loadConfig(); err == nil {
				t.Fatalf("IOT_MCP_PATH %q unexpectedly accepted", value)
			}
		})
	}
}

func TestPublicHandlerExposesHTTPMCPHealthAndDevAdmin(t *testing.T) {
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", true, nil, nil, nil, nil, nil, nil)
	cases := []struct {
		name   string
		method string
		target string
		status int
	}{
		{name: "health", method: http.MethodGet, target: "/healthz", status: http.StatusOK},
		{name: "mcp", method: http.MethodPost, target: "/mcp", status: http.StatusUnauthorized},
		{name: "http register reaches facade", method: http.MethodPost, target: "/v1/devices", status: http.StatusUnauthorized},
		{name: "http list reaches facade", method: http.MethodGet, target: "/v1/devices", status: http.StatusUnauthorized},
		{name: "admin page", method: http.MethodGet, target: "/admin/", status: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
		})
	}
}

func TestPublicHandlerHidesAdminOutsideDev(t *testing.T) {
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", false, nil, nil, nil, nil, nil, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestPublicHandlerRoutesPhotoEndpointsWithoutReplacingExistingV1(t *testing.T) {
	photoHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", false, nil, nil, photoHandler, nil, nil, nil)

	photoRecorder := httptest.NewRecorder()
	handler.ServeHTTP(photoRecorder, httptest.NewRequest(http.MethodPost, "/v1/cameras", nil))
	if photoRecorder.Code != http.StatusTeapot {
		t.Fatalf("photo status = %d, want 418", photoRecorder.Code)
	}

	deviceRecorder := httptest.NewRecorder()
	handler.ServeHTTP(deviceRecorder, httptest.NewRequest(http.MethodGet, "/v1/devices", nil))
	if deviceRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("existing V1 status = %d, want 401", deviceRecorder.Code)
	}
}

func TestPublicHandlerKeepsOnboardingSeparateFromLegacyDeviceRoutes(t *testing.T) {
	deviceHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", false, nil, nil, nil, deviceHandler, deviceHandler, nil)

	newRecorder := httptest.NewRecorder()
	handler.ServeHTTP(newRecorder, httptest.NewRequest(http.MethodPost, "/v1/device-registrations", nil))
	if newRecorder.Code != http.StatusAccepted {
		t.Fatalf("onboarding status = %d, want 202", newRecorder.Code)
	}

	enrollRecorder := httptest.NewRecorder()
	handler.ServeHTTP(enrollRecorder, httptest.NewRequest(http.MethodPost, "/v1/device-app-enrollments", nil))
	if enrollRecorder.Code != http.StatusAccepted {
		t.Fatalf("app enrollment status = %d, want 202", enrollRecorder.Code)
	}

	legacyRecorder := httptest.NewRecorder()
	handler.ServeHTTP(legacyRecorder, httptest.NewRequest(http.MethodGet, "/v1/devices", nil))
	if legacyRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("legacy status = %d, want 401", legacyRecorder.Code)
	}
}

func TestRealUserFileTicketsUseJWTSubjectWithoutHeaderDowngrade(t *testing.T) {
	cloud := &fileTicketCloud{}
	authenticator := iotauth.NewOwnerAuthenticator(fileTicketVerifier{})
	handler := newPublicHandler(cloud, authenticator, "/mcp", false, nil, nil, nil, nil, nil, nil)

	upload := httptest.NewRequest(http.MethodPost, "/v1/files/uploads", strings.NewReader(`{"content_type":"application/octet-stream"}`))
	upload.Header.Set("Content-Type", "application/json")
	upload.Header.Set("Authorization", "Bearer real-token")
	upload.Header.Set(identity.OwnerHeader, "demo-owner")
	uploadRecorder := httptest.NewRecorder()
	handler.ServeHTTP(uploadRecorder, upload)
	if uploadRecorder.Code != http.StatusOK || cloud.uploadOwner != "real-user" {
		t.Fatalf("upload status=%d owner=%q body=%s", uploadRecorder.Code, cloud.uploadOwner, uploadRecorder.Body.String())
	}

	download := httptest.NewRequest(http.MethodPost, "/v1/files/downloads", strings.NewReader(`{"object_key":"owners/hash/object"}`))
	download.Header.Set("Content-Type", "application/json")
	download.Header.Set("Authorization", "Bearer real-token")
	downloadRecorder := httptest.NewRecorder()
	handler.ServeHTTP(downloadRecorder, download)
	if downloadRecorder.Code != http.StatusOK || cloud.downloadOwner != "real-user" {
		t.Fatalf("download status=%d owner=%q body=%s", downloadRecorder.Code, cloud.downloadOwner, downloadRecorder.Body.String())
	}

	invalid := httptest.NewRequest(http.MethodPost, "/v1/files/uploads", strings.NewReader(`{"content_type":"application/octet-stream"}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalid.Header.Set("Authorization", "Bearer invalid-token")
	invalid.Header.Set(identity.OwnerHeader, "demo-owner")
	invalidRecorder := httptest.NewRecorder()
	handler.ServeHTTP(invalidRecorder, invalid)
	if invalidRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("invalid bearer status=%d, want 401", invalidRecorder.Code)
	}
	if cloud.uploadOwner != "real-user" {
		t.Fatalf("invalid bearer downgraded to owner %q", cloud.uploadOwner)
	}

	forbidden := httptest.NewRequest(http.MethodPost, "/v1/files/downloads", strings.NewReader(`{"object_key":"owners/hash/object"}`))
	forbidden.Header.Set("Content-Type", "application/json")
	forbidden.Header.Set("Authorization", "Bearer other-token")
	forbiddenRecorder := httptest.NewRecorder()
	handler.ServeHTTP(forbiddenRecorder, forbidden)
	if forbiddenRecorder.Code != http.StatusForbidden || cloud.downloadOwner != "other-user" {
		t.Fatalf("cross-owner download status=%d owner=%q", forbiddenRecorder.Code, cloud.downloadOwner)
	}
}

func TestLoadConfigRejectsOnboardingWithoutExplicitTrustInputs(t *testing.T) {
	setMinimalConfigEnv(t)
	t.Setenv("IOT_DEVICE_ONBOARDING_ENABLED", "true")
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "device onboarding requires") {
		t.Fatalf("error = %v, want onboarding fail-fast", err)
	}
}

func TestLoadConfigAcceptsExplicitDevOnboardingInputs(t *testing.T) {
	setMinimalConfigEnv(t)
	secretFile := filepath.Join(t.TempDir(), "dynsec-admin")
	if err := os.WriteFile(secretFile, []byte("admin-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IOT_DEVICE_ONBOARDING_ENABLED", "true")
	t.Setenv("IOT_PUBLIC_BROKER_URL", "mqtt://127.0.0.1:1883")
	t.Setenv("IOT_BROKER_ADMIN_USERNAME", "dynsec-admin")
	t.Setenv("IOT_BROKER_ADMIN_PASSWORD_FILE", secretFile)
	t.Setenv("IOT_USER_VERIFICATION_PUBLIC_KEY", "verification-key")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DeviceOnboardingEnabled || cfg.BrokerAdminPassword != "admin-secret" {
		t.Fatalf("unexpected onboarding config: enabled=%v password=%q", cfg.DeviceOnboardingEnabled, cfg.BrokerAdminPassword)
	}
}

func TestLoadConfigRejectsOnboardingInProd(t *testing.T) {
	setMinimalConfigEnv(t)
	t.Setenv("IOT_ENV", "prod")
	t.Setenv("IOT_BROKER_URL", "mqtts://broker:8883")
	t.Setenv("IOT_DEVICE_ONBOARDING_ENABLED", "true")
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "dev-only") {
		t.Fatalf("error = %v, want dev-only rejection", err)
	}
}

func TestLoadConfigRejectsAdminUserURLOutsideDev(t *testing.T) {
	setMinimalConfigEnv(t)
	t.Setenv("IOT_ENV", "prod")
	t.Setenv("IOT_BROKER_URL", "mqtts://broker:8883")
	t.Setenv("IOT_ADMIN_ENABLED", "true")
	t.Setenv("IOT_ADMIN_USER_MCP_URL", "http://127.0.0.1:8081")
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "IOT_ADMIN_ENABLED is dev-only") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadConfigRequiresCompleteCommunityArtifactTrustPair(t *testing.T) {
	setMinimalConfigEnv(t)
	t.Setenv("IOT_COMMUNITY_ARTIFACT_OWNER_ID", "demo-owner")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "configured together") {
		t.Fatalf("error = %v, want incomplete trust pair rejection", err)
	}

	setMinimalConfigEnv(t)
	secretFile := filepath.Join(t.TempDir(), "community-ticket")
	if err := os.WriteFile(secretFile, []byte("service-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IOT_COMMUNITY_ARTIFACT_OWNER_ID", "demo-owner")
	t.Setenv("IOT_COMMUNITY_ARTIFACT_TOKEN_FILE", secretFile)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CommunityArtifactOwner != "demo-owner" || cfg.CommunityArtifactToken != "service-secret" {
		t.Fatalf("community artifact config = owner %q token %q", cfg.CommunityArtifactOwner, cfg.CommunityArtifactToken)
	}
}

func TestLoadConfigDefaultsAdminOff(t *testing.T) {
	setMinimalConfigEnv(t)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminEnabled {
		t.Fatal("admin must default off")
	}
}

func TestRedactSchemeDropsBrokerLocationAndCredentials(t *testing.T) {
	got := redactScheme("mqtts://user:password@broker.internal:8883?token=session-token")
	if got != "mqtts://…" {
		t.Fatalf("redacted broker = %q", got)
	}
	for _, secret := range []string{"user", "password", "broker.internal", "session-token"} {
		if strings.Contains(got, secret) {
			t.Fatalf("redacted broker leaked %q: %q", secret, got)
		}
	}
}
