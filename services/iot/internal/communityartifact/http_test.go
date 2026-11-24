package communityartifact

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/core"
)

const validObjectKey = "owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/11111111111111111111111111111111"

type ticketService struct {
	core.Service
	owner     string
	objectKey string
	ticket    core.PresignedDownload
	err       error
}

func (s *ticketService) PresignDownload(_ context.Context, owner, objectKey string, _ time.Duration) (core.PresignedDownload, error) {
	s.owner = owner
	s.objectKey = objectKey
	return s.ticket, s.err
}

func TestHandlerRequiresServiceCredentialAndUsesConfiguredOwner(t *testing.T) {
	service := &ticketService{ticket: core.PresignedDownload{
		Method: "GET", URL: "https://objects.example/signed", ExpiresAt: time.Unix(1800000000, 0).UTC(),
	}}
	handler, err := NewHandler(service, "demo-owner", "service-secret")
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/internal/v1/community-artifact-downloads", strings.NewReader(`{"object_key":"`+validObjectKey+`"}`))
	request.Header.Set("Authorization", "Bearer service-secret")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || service.owner != "demo-owner" || service.objectKey != validObjectKey {
		t.Fatalf("status=%d owner=%q key=%q body=%s", recorder.Code, service.owner, service.objectKey, recorder.Body.String())
	}
	var ticket core.PresignedDownload
	if err := json.NewDecoder(recorder.Body).Decode(&ticket); err != nil || ticket.Method != "GET" || ticket.URL == "" {
		t.Fatalf("ticket=%+v err=%v", ticket, err)
	}

	unauthorized := httptest.NewRequest(http.MethodPost, "/internal/v1/community-artifact-downloads", strings.NewReader(`{"object_key":"`+validObjectKey+`"}`))
	unauthorized.Header.Set("Authorization", "Bearer wrong")
	unauthorized.Header.Set("Content-Type", "application/json")
	unauthorizedRecorder := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedRecorder, unauthorized)
	if unauthorizedRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorizedRecorder.Code)
	}
}

func TestHandlerRejectsArbitraryKeysAndUnknownFields(t *testing.T) {
	service := &ticketService{}
	handler, err := NewHandler(service, "demo-owner", "service-secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"object_key":"owners/other"}`,
		`{"object_key":"` + validObjectKey + `","owner":"other"}`,
		`{"object_key":"` + validObjectKey + `"}{}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/internal/v1/community-artifact-downloads", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer service-secret")
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d response=%s", body, recorder.Code, recorder.Body.String())
		}
	}
	if service.objectKey != "" {
		t.Fatalf("invalid request reached signer with key %q", service.objectKey)
	}
}

func TestHandlerMapsMissingObjectWithoutLeakingOwner(t *testing.T) {
	service := &ticketService{err: core.ErrNotFound}
	handler, err := NewHandler(service, "demo-owner", "service-secret")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/community-artifact-downloads", strings.NewReader(`{"object_key":"`+validObjectKey+`"}`))
	request.Header.Set("Authorization", "Bearer service-secret")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound || strings.Contains(recorder.Body.String(), "demo-owner") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
