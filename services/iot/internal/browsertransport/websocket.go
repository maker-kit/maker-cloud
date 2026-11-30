// Package browsertransport adapts authenticated browser WebSockets to the
// existing opaque Frame relay. It has no device action or payload semantics.
package browsertransport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/frame"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/deviceclaim"
)

const maxFrameBytes = 1 << 20

type Cloud interface {
	GetApp(context.Context, string, string) (binding.App, error)
	RelayAsApp(context.Context, string, string, []byte) error
}

type Authorizer interface {
	AuthorizeRelay(context.Context, binding.Principal, binding.Principal) error
}

type Handler struct {
	ctx        context.Context
	cloud      Cloud
	verifier   deviceclaim.TokenVerifier
	broker     Broker
	authorizer Authorizer
	origins    []string
	slots      chan struct{}
}

func NewHandler(ctx context.Context, cloud Cloud, verifier deviceclaim.TokenVerifier, broker Broker, authorizer Authorizer, origins []string) *Handler {
	return &Handler{ctx: ctx, cloud: cloud, verifier: verifier, broker: broker, authorizer: authorizer, origins: origins, slots: make(chan struct{}, 64)}
}

type authentication struct {
	Type      string `json:"type"`
	Token     string `json:"token"`
	AppID     string `json:"app_id"`
	AppSecret string `json:"app_secret"`
}

type transportError struct {
	Type      string  `json:"type"`
	Code      string  `json:"code"`
	RequestID *uint64 `json:"request_id,omitempty"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.URL.ForceQuery || !allowedOrigin(r, h.origins) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, HandshakeTimeout: 5 * time.Second}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(16 << 10)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, raw, err := conn.ReadMessage()
	var auth authentication
	if err != nil || kind != websocket.TextMessage || strictJSON(raw, &auth) != nil || auth.Type != "authenticate" ||
		len(auth.Token) > 8192 || !binding.ValidID(auth.AppID) || !validAppSecret(auth.AppSecret) {
		closeSocket(conn, websocket.ClosePolicyViolation, "unauthenticated")
		return
	}
	claims, err := h.verifier.Verify(auth.Token)
	if err != nil || claims.UserID == "" || !claims.ExpiresAt.After(time.Now()) {
		closeSocket(conn, websocket.ClosePolicyViolation, "unauthenticated")
		return
	}
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	authCtx, authCancel := context.WithTimeout(ctx, 10*time.Second)
	app, err := h.cloud.GetApp(authCtx, claims.UserID, auth.AppID)
	if err != nil || app.Status != binding.StatusActive {
		authCancel()
		closeSocket(conn, websocket.ClosePolicyViolation, "unauthenticated")
		return
	}
	sub, err := h.broker.Open(authCtx, auth.AppID, auth.AppSecret)
	authCancel()
	// The caller-owned secret is never saved in the handler, events or logs.
	auth.Token, auth.AppSecret, raw = "", "", nil
	if err != nil {
		closeSocket(conn, websocket.ClosePolicyViolation, "unauthenticated")
		return
	}
	defer sub.Close()
	if !time.Now().Before(claims.ExpiresAt) {
		closeSocket(conn, websocket.ClosePolicyViolation, "authentication expired")
		return
	}
	select {
	case <-sub.Done():
		closeSocket(conn, websocket.CloseTryAgainLater, "broker disconnected")
		return
	default:
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteJSON(struct {
		Type      string    `json:"type"`
		AppID     string    `json:"app_id"`
		ExpiresAt time.Time `json:"expires_at"`
	}{"ready", auth.AppID, claims.ExpiresAt.UTC()}); err != nil {
		return
	}
	conn.SetReadLimit(maxFrameBytes)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(60 * time.Second)) })
	errorsOut := make(chan []byte, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.writeLoop(ctx, conn, sub, auth.AppID, claims.ExpiresAt, errorsOut)
		_ = conn.Close()
	}()
	defer func() { cancel(); _ = conn.Close(); <-done }()
	for {
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.TextMessage {
			closeSocket(conn, websocket.CloseUnsupportedData, "text frames required")
			return
		}
		if !time.Now().Before(claims.ExpiresAt) {
			closeSocket(conn, websocket.ClosePolicyViolation, "authentication expired")
			return
		}
		// The approved identity, never any client owner/source override, enters
		// the existing SDK relay. It checks source, direction and current grants.
		relayCtx, relayCancel := context.WithTimeout(ctx, 5*time.Second)
		err = h.cloud.RelayAsApp(relayCtx, claims.UserID, auth.AppID, raw)
		relayCancel()
		if err != nil {
			code := core.CodeOf(err)
			if code == "" {
				code = core.CodeUnavailable
			}
			f, _ := frame.Decode(raw)
			body, _ := json.Marshal(transportError{Type: "transport_error", Code: string(code), RequestID: f.RequestId})
			select {
			case errorsOut <- body:
			case <-done:
				return
			default:
				closeSocket(conn, websocket.CloseTryAgainLater, "consumer too slow")
				return
			}
		}
	}
}

func (h *Handler) writeLoop(ctx context.Context, conn *websocket.Conn, sub Subscription, appID string, expiry time.Time, errorsOut <-chan []byte) {
	timer := time.NewTimer(time.Until(expiry))
	defer timer.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		var raw []byte
		select {
		case <-ctx.Done():
			closeSocket(conn, websocket.CloseGoingAway, "server disconnected")
			return
		case <-sub.Done():
			closeSocket(conn, websocket.CloseTryAgainLater, "broker disconnected; sync required")
			return
		case <-timer.C:
			closeSocket(conn, websocket.ClosePolicyViolation, "authentication expired")
			return
		case <-ping.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
			continue
		case raw = <-errorsOut:
		case raw = <-sub.Frames():
			if !h.allowedInbound(ctx, appID, raw) {
				closeSocket(conn, websocket.ClosePolicyViolation, "frame denied; sync required")
				return
			}
		}
		if !time.Now().Before(expiry) {
			closeSocket(conn, websocket.ClosePolicyViolation, "authentication expired")
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			return
		}
	}
}

func (h *Handler) allowedInbound(ctx context.Context, appID string, raw []byte) bool {
	f, err := frame.Decode(raw)
	if err != nil || f.Target.Role != frame.RoleClient || f.Target.Id != appID || f.Source.Role != frame.RoleDevice || !binding.ValidID(f.Source.Id) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return h.authorizer.AuthorizeRelay(ctx, binding.Principal{Kind: binding.ResourceDevice, ID: f.Source.Id}, binding.Principal{Kind: binding.ResourceApp, ID: appID}) == nil
}

func closeSocket(conn *websocket.Conn, code int, reason string) {
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
}

func validAppSecret(secret string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(secret)
	return err == nil && len(decoded) == 32
}

func strictJSON(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("invalid JSON")
	}
	return nil
}
