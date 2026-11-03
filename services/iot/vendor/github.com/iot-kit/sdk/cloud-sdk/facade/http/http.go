// Package httpfacade is the HTTP+JSON management facade. It authenticates the
// upstream ownership context, delegates each use case once to Cloud_Core, and
// maps results to stable transport responses.
package httpfacade

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/identity"
)

const maxJSONBody = 1 << 20

type handler struct {
	core core.Service
	auth identity.OwnerAuthenticator
}

// New returns the HTTP management handler. /healthz does not require an owner
// context; every business route does.
func New(service core.Service, auth identity.OwnerAuthenticator) http.Handler {
	h := &handler{core: service, auth: auth}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("POST /v1/devices", h.registerDevice)
	mux.HandleFunc("GET /v1/devices/{device_id}", h.getDevice)
	mux.HandleFunc("GET /v1/devices", h.listDevices)
	mux.HandleFunc("POST /v1/apps", h.registerApp)
	mux.HandleFunc("GET /v1/apps/{app_id}", h.getApp)
	mux.HandleFunc("GET /v1/apps", h.listApps)
	mux.HandleFunc("PUT /v1/grants/{app_id}/{device_id}", h.putGrant)
	mux.HandleFunc("GET /v1/grants/{app_id}/{device_id}", h.getGrant)
	mux.HandleFunc("DELETE /v1/grants/{app_id}/{device_id}", h.revokeGrant)
	mux.HandleFunc("POST /v1/files/uploads", h.presignUpload)
	mux.HandleFunc("POST /v1/files/downloads", h.presignDownload)
	return mux
}

func (h *handler) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) registerDevice(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var body struct {
		DeviceID string `json:"device_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	device, err := h.core.RegisterDevice(r.Context(), owner, body.DeviceID)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, device)
}

func (h *handler) getDevice(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	device, err := h.core.GetDevice(r.Context(), owner, r.PathValue("device_id"))
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, device)
}

func (h *handler) listDevices(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	devices, err := h.core.ListDevices(r.Context(), owner)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Devices []binding.Device `json:"devices"`
	}{Devices: devices})
}

func (h *handler) registerApp(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var body struct {
		AppID string `json:"app_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	app, err := h.core.RegisterApp(r.Context(), owner, body.AppID)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, app)
}

func (h *handler) getApp(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	app, err := h.core.GetApp(r.Context(), owner, r.PathValue("app_id"))
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, app)
}

func (h *handler) listApps(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	apps, err := h.core.ListApps(r.Context(), owner)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Apps []binding.App `json:"apps"`
	}{Apps: apps})
}

func (h *handler) putGrant(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var body struct {
		AppToDevice bool `json:"app_to_device"`
		DeviceToApp bool `json:"device_to_app"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	grant, err := h.core.PutGrant(r.Context(), owner, binding.Grant{
		AppID:       r.PathValue("app_id"),
		DeviceID:    r.PathValue("device_id"),
		AppToDevice: body.AppToDevice,
		DeviceToApp: body.DeviceToApp,
	})
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, grant)
}

func (h *handler) getGrant(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	grant, err := h.core.GetGrant(r.Context(), owner, r.PathValue("app_id"), r.PathValue("device_id"))
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, grant)
}

func (h *handler) revokeGrant(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	if err := h.core.RevokeGrant(r.Context(), owner, r.PathValue("app_id"), r.PathValue("device_id")); err != nil {
		writeCoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) presignUpload(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var body struct {
		ContentType string `json:"content_type"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	upload, err := h.core.PresignUpload(r.Context(), owner, body.ContentType, 0)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, upload)
}

func (h *handler) presignDownload(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var body struct {
		ObjectKey string `json:"object_key"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	download, err := h.core.PresignDownload(r.Context(), owner, body.ObjectKey, 0)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, download)
}

func (h *handler) owner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := h.auth.Authenticate(r.Context(), r.Header)
	if err != nil {
		writeError(w, http.StatusUnauthorized, core.CodeUnauthenticated)
		return "", false
	}
	return owner, true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	contentType := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, core.CodeInvalidArgument)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, core.CodeInvalidArgument)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, core.CodeInvalidArgument)
		return false
	}
	return true
}

func writeCoreError(w http.ResponseWriter, err error) {
	code := core.CodeOf(err)
	status := http.StatusServiceUnavailable
	switch code {
	case core.CodeInvalidArgument:
		status = http.StatusBadRequest
	case core.CodeUnauthenticated:
		status = http.StatusUnauthorized
	case core.CodeForbidden:
		status = http.StatusForbidden
	case core.CodeNotFound:
		status = http.StatusNotFound
	case core.CodeConflict:
		status = http.StatusConflict
	case core.CodeUnavailable:
		status = http.StatusServiceUnavailable
	default:
		code = core.CodeUnavailable
	}
	writeError(w, status, code)
}

func writeError(w http.ResponseWriter, status int, code core.ErrorCode) {
	message := strings.ReplaceAll(string(code), "_", " ")
	writeJSON(w, status, struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{
		Error: struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{Code: string(code), Message: message},
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
