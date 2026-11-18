package deviceclaim

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

const maxRequestBody = 128 << 10

type HTTPHandler struct {
	service *Service
	handler http.Handler
}

func NewHTTPHandler(service *Service) *HTTPHandler {
	h := &HTTPHandler{service: service}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/device-registrations", h.register)
	mux.HandleFunc("POST /v1/device-claims", h.claim)
	mux.HandleFunc("POST /v1/device-app-enrollments", h.enrollApp)
	mux.HandleFunc("POST /v1/device-list", h.list)
	mux.HandleFunc("POST /v1/device-sessions", h.openSession)
	mux.HandleFunc("POST /v1/device-presence", h.reportPresence)
	h.handler = mux
	return h
}

func (h *HTTPHandler) enrollApp(w http.ResponseWriter, r *http.Request) {
	var input EnrollAppInput
	if !decodeRequest(w, r, &input) {
		return
	}
	result, err := h.service.EnrollApp(r.Context(), input)
	writeResult(w, http.StatusOK, result, err)
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.handler.ServeHTTP(w, r) }

func (h *HTTPHandler) register(w http.ResponseWriter, r *http.Request) {
	var input RegisterInput
	if !decodeRequest(w, r, &input) {
		return
	}
	result, err := h.service.Register(r.Context(), input)
	writeResult(w, http.StatusOK, result, err)
}

func (h *HTTPHandler) claim(w http.ResponseWriter, r *http.Request) {
	var input ClaimInput
	if !decodeRequest(w, r, &input) {
		return
	}
	result, err := h.service.Claim(r.Context(), input)
	writeResult(w, http.StatusOK, result, err)
}

func (h *HTTPHandler) list(w http.ResponseWriter, r *http.Request) {
	var input ListInput
	if !decodeRequest(w, r, &input) {
		return
	}
	items, err := h.service.List(r.Context(), input)
	writeResult(w, http.StatusOK, struct {
		Devices []DeviceView `json:"devices"`
	}{Devices: items}, err)
}

func (h *HTTPHandler) openSession(w http.ResponseWriter, r *http.Request) {
	var input OpenSessionInput
	if !decodeRequest(w, r, &input) {
		return
	}
	result, err := h.service.OpenSession(r.Context(), input)
	writeResult(w, http.StatusOK, result, err)
}

func (h *HTTPHandler) reportPresence(w http.ResponseWriter, r *http.Request) {
	var input PresenceInput
	if !decodeRequest(w, r, &input) {
		return
	}
	result, err := h.service.ReportPresence(r.Context(), input)
	writeResult(w, http.StatusOK, result, err)
}

func decodeRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeAPIError(w, ErrInvalidArgument)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAPIError(w, ErrInvalidArgument)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAPIError(w, ErrInvalidArgument)
		return false
	}
	return true
}

func writeResult(w http.ResponseWriter, status int, result any, err error) {
	if err != nil {
		writeAPIError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

func writeAPIError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "unavailable"
	switch {
	case errors.Is(err, ErrInvalidArgument):
		status, code = http.StatusBadRequest, "invalid_argument"
	case errors.Is(err, ErrUnauthenticated):
		status, code = http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrConflict), errors.Is(err, ErrStalePresence):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, ErrExpired):
		status, code = http.StatusGone, "expired"
	case errors.Is(err, ErrRateLimited):
		status, code = http.StatusTooManyRequests, "rate_limited"
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
}
