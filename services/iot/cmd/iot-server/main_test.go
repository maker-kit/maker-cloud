package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iot-kit/sdk/cloud-sdk/identity"
)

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
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", true, nil, nil)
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
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", false, nil, nil)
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
	handler := newPublicHandler(nil, identity.TrustedHeaderAuthenticator{}, "/mcp", false, nil, photoHandler)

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
