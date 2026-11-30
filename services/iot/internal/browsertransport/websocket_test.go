package browsertransport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/deviceclaim"
)

const browserOrigin = "http://127.0.0.1:4173"

type testVerifier struct{ expiry time.Time }

func (v testVerifier) Verify(token string) (deviceclaim.Claims, error) {
	if token == "other-owner-jwt" && v.expiry.After(time.Now()) {
		return deviceclaim.Claims{UserID: "user-b", ExpiresAt: v.expiry}, nil
	}
	if token != "fixture-jwt" || !v.expiry.After(time.Now()) {
		return deviceclaim.Claims{}, deviceclaim.ErrUnauthenticated
	}
	return deviceclaim.Claims{UserID: "user-a", ExpiresAt: v.expiry}, nil
}

type testBindings struct {
	binding.Repository
	allowed atomic.Bool
}

func (b *testBindings) GetApp(_ context.Context, owner, id string) (binding.App, error) {
	if owner != "user-a" || id != "browser-a" {
		return binding.App{}, binding.ErrNotFound
	}
	return binding.App{ID: id, OwnershipRef: owner, Status: binding.StatusActive}, nil
}

func (b *testBindings) AuthorizeRelay(_ context.Context, from, to binding.Principal) error {
	if !b.allowed.Load() {
		return binding.ErrForbidden
	}
	if (from == (binding.Principal{Kind: binding.ResourceApp, ID: "browser-a"}) && to == (binding.Principal{Kind: binding.ResourceDevice, ID: "device-a"})) ||
		(from == (binding.Principal{Kind: binding.ResourceDevice, ID: "device-a"}) && to == (binding.Principal{Kind: binding.ResourceApp, ID: "browser-a"})) {
		return nil
	}
	return binding.ErrForbidden
}

type publishedFrame struct {
	topic string
	raw   []byte
}

type testChannel struct{ published chan publishedFrame }

func (c *testChannel) Publish(topic string, raw []byte) error {
	c.published <- publishedFrame{topic, append([]byte(nil), raw...)}
	return nil
}
func (*testChannel) Subscribe(string, func(string, []byte)) error { return nil }
func (*testChannel) Close() error                                 { return nil }

type testSubscription struct {
	frames chan []byte
	done   chan struct{}
	once   sync.Once
}

func (s *testSubscription) Frames() <-chan []byte { return s.frames }
func (s *testSubscription) Done() <-chan struct{} { return s.done }
func (s *testSubscription) Close()                { s.once.Do(func() { close(s.done) }) }

type testBroker struct {
	calls atomic.Int64
	sub   *testSubscription
}

func (b *testBroker) Open(_ context.Context, id, secret string) (Subscription, error) {
	b.calls.Add(1)
	if id != "browser-a" || secret != testSecret() {
		return nil, errors.New("rejected fixture app secret")
	}
	return b.sub, nil
}

func testSecret() string { return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{42}, 32)) }

type testEnvironment struct {
	server  *httptest.Server
	broker  *testBroker
	repo    *testBindings
	channel *testChannel
	expiry  time.Time
}

func newTestEnvironment(t *testing.T, expiry time.Time) testEnvironment {
	t.Helper()
	repo := &testBindings{}
	repo.allowed.Store(true)
	ch := &testChannel{published: make(chan publishedFrame, 8)}
	cloud, err := core.New(repo, ch, nil, core.Config{})
	if err != nil {
		t.Fatal(err)
	}
	broker := &testBroker{sub: &testSubscription{frames: make(chan []byte, 8), done: make(chan struct{})}}
	ctx, cancel := context.WithCancel(context.Background())
	server := httptest.NewServer(NewHandler(ctx, cloud, testVerifier{expiry}, broker, repo, []string{browserOrigin}))
	t.Cleanup(func() { cancel(); server.Close() })
	return testEnvironment{server, broker, repo, ch, expiry}
}

func (e testEnvironment) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.server.URL, "http")+"/v1/frames/ws", http.Header{"Origin": {browserOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	return conn
}

func authenticate(t *testing.T, conn *websocket.Conn, auth authentication) {
	t.Helper()
	if err := conn.WriteJSON(auth); err != nil {
		t.Fatal(err)
	}
}

func (e testEnvironment) ready(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	authenticate(t, conn, authentication{"authenticate", "fixture-jwt", "browser-a", testSecret()})
	var ready struct {
		Type      string    `json:"type"`
		AppID     string    `json:"app_id"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := conn.ReadJSON(&ready); err != nil {
		t.Fatal(err)
	}
	if ready.Type != "ready" || ready.AppID != "browser-a" || !ready.ExpiresAt.Equal(e.expiry) || e.broker.calls.Load() != 1 {
		t.Fatalf("invalid ready or missing broker authentication: %+v", ready)
	}
}

func TestNativeWebSocketUsesExistingRelayAndCurrentBidirectionalGrants(t *testing.T) {
	e := newTestEnvironment(t, time.Now().Add(time.Hour))
	conn := e.dial(t)
	if e.broker.calls.Load() != 0 {
		t.Fatal("subscribed before authenticating")
	}
	e.ready(t, conn)
	raw := []byte(`{ "source":{"role":"client","id":"browser-a"},"target":{"role":"device","id":"device-a"},"kind":"req","request_id":42,"payload": {"method":"fixture.read","params":{"opaque":true}} }`)
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatal(err)
	}
	select {
	case sent := <-e.channel.published:
		if sent.topic != "iot/device-a/down" || !bytes.Equal(sent.raw, raw) {
			t.Fatal("Frame bytes or SDK relay target changed")
		}
	case <-time.After(time.Second):
		t.Fatal("outbound Frame not relayed")
	}
	inbound := []byte(`{"source":{"role":"device","id":"device-a"},"target":{"role":"client","id":"browser-a"},"kind":"resp","request_id":42,"payload":{"opaque":true}}`)
	e.broker.sub.frames <- inbound
	_, got, err := conn.ReadMessage()
	if err != nil || !bytes.Equal(got, inbound) {
		t.Fatalf("opaque inbound Frame changed: %v", err)
	}
	spoofed := bytes.Replace(raw, []byte(`"id":"browser-a"`), []byte(`"id":"another-app"`), 1)
	_ = conn.WriteMessage(websocket.TextMessage, spoofed)
	var denied transportError
	if err := conn.ReadJSON(&denied); err != nil || denied.Type != "transport_error" || denied.RequestID == nil || *denied.RequestID != 42 {
		t.Fatalf("source mismatch accepted: %+v, %v", denied, err)
	}
	e.repo.allowed.Store(false)
	_ = conn.WriteMessage(websocket.TextMessage, raw)
	if err := conn.ReadJSON(&denied); err != nil || denied.Type != "transport_error" {
		t.Fatalf("revoked outbound grant accepted: %+v, %v", denied, err)
	}
	e.broker.sub.frames <- inbound
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("revoked inbound grant accepted: %v", err)
	}
	if len(e.channel.published) != 0 {
		t.Fatal("a denied Frame was published")
	}
}

func TestAuthenticationCannotSubscribeOrInjectIdentity(t *testing.T) {
	for _, name := range []string{"bad JWT", "expired JWT", "wrong owner", "other app", "wrong app secret", "owner injection", "frame before auth"} {
		t.Run(name, func(t *testing.T) {
			expiry := time.Now().Add(time.Hour)
			if name == "expired JWT" {
				expiry = time.Now().Add(-time.Second)
			}
			e := newTestEnvironment(t, expiry)
			conn := e.dial(t)
			auth := authentication{"authenticate", "fixture-jwt", "browser-a", testSecret()}
			switch name {
			case "bad JWT":
				auth.Token = "invalid"
			case "wrong owner":
				auth.Token = "other-owner-jwt"
			case "other app":
				auth.AppID = "another-app"
			case "wrong app secret":
				auth.AppSecret = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{43}, 32))
			}
			raw, _ := json.Marshal(auth)
			if name == "owner injection" {
				raw = append(raw[:len(raw)-1], []byte(`,"owner":"user-b"}`)...)
			}
			if name == "frame before auth" {
				raw = []byte(`{"source":{"role":"client","id":"browser-a"}}`)
			}
			_ = conn.WriteMessage(websocket.TextMessage, raw)
			if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
				t.Fatalf("unauthenticated connection not closed: %v", err)
			}
			if name != "wrong app secret" && e.broker.calls.Load() != 0 {
				t.Fatal("broker subscription attempted before user/app ownership proof")
			}
			if len(e.channel.published) != 0 {
				t.Fatal("unauthenticated Frame published")
			}
		})
	}
}

func TestJWTExpiryBrokerLossAndCrossAppInboundCloseWithoutReplay(t *testing.T) {
	for _, cause := range []string{"expiry", "broker loss", "cross-app inbound"} {
		t.Run(cause, func(t *testing.T) {
			expiry := time.Now().Add(time.Hour)
			if cause == "expiry" {
				expiry = time.Now().Add(150 * time.Millisecond)
			}
			e := newTestEnvironment(t, expiry)
			conn := e.dial(t)
			e.ready(t, conn)
			if cause == "broker loss" {
				e.broker.sub.Close()
			}
			if cause == "cross-app inbound" {
				e.broker.sub.frames <- []byte(`{"source":{"role":"device","id":"device-a"},"target":{"role":"client","id":"another-app"},"kind":"event","payload":{}}`)
			}
			_, _, err := conn.ReadMessage()
			if !websocket.IsCloseError(err, websocket.ClosePolicyViolation, websocket.CloseTryAgainLater) {
				t.Fatalf("connection retained after %s: %v", cause, err)
			}
			if len(e.channel.published) != 0 {
				t.Fatal("disconnect manufactured/replayed an outbound Frame")
			}
		})
	}
}

func TestOriginAndQueryAreRejectedBeforeUpgrade(t *testing.T) {
	e := newTestEnvironment(t, time.Now().Add(time.Hour))
	for _, test := range []struct{ origin, query string }{
		{"https://evil.example", ""}, {"http://localhost:4173", ""}, {"null", ""}, {"", ""}, {browserOrigin, "?token=forbidden"},
	} {
		conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.server.URL, "http")+"/v1/frames/ws"+test.query, http.Header{"Origin": {test.origin}})
		if conn != nil {
			conn.Close()
		}
		if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
			t.Fatalf("origin/query accepted: %+v", test)
		}
		response.Body.Close()
	}
	for _, raw := range []string{"*", "http://127.0.0.1:4173/", "https://user:password@example.com", "https://example.com?token=x", "https://*.example.com", "null"} {
		if _, err := ParseOrigins(raw, false); err == nil {
			t.Fatalf("invalid origin accepted: %q", raw)
		}
	}
	if _, err := ParseOrigins(browserOrigin, true); err == nil {
		t.Fatal("prod allowed plaintext origin")
	}
	if origins, err := ParseOrigins(browserOrigin+",https://studio.example.com", false); err != nil || len(origins) != 2 {
		t.Fatal("exact configured origins rejected")
	}
}
