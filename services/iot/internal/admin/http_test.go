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
