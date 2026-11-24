package asset

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type ticketRoundTripper func(*http.Request) (*http.Response, error)

func (f ticketRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestTicketIssuerUsesPrivateRouteAndServiceCredential(t *testing.T) {
	client := &http.Client{Transport: ticketRoundTripper(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != communityDownloadPath || request.Header.Get("Authorization") != "Bearer service-secret" {
			t.Fatalf("request path=%q authorization=%q", request.URL.Path, request.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(request.Body)
		if string(body) != `{"object_key":"owners/key"}` {
			t.Fatalf("request body = %s", body)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"method":"GET","url":"https://objects.example/signed","expires_at":"2027-01-15T08:00:00Z"}`)),
		}, nil
	})}
	issuer, err := newTicketIssuer("http://iot.internal:8080", "service-secret", time.Second, client)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := issuer.IssueDownload(context.Background(), "owners/key")
	if err != nil || ticket.Method != "GET" || ticket.URL == "" || ticket.ExpiresAt.IsZero() {
		t.Fatalf("ticket=%+v err=%v", ticket, err)
	}
}
