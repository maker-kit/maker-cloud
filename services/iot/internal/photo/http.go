package photo

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/identity"
)

const maxJSONBody = 1 << 20

type HTTPHandler struct {
	service *Service
	auth    identity.OwnerAuthenticator
	handler http.Handler
}

func NewHTTPHandler(service *Service, auth identity.OwnerAuthenticator) *HTTPHandler {
	h := &HTTPHandler{service: service, auth: auth}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/cameras", h.bindCamera)
	mux.HandleFunc("GET /v1/cameras/{camera_id}", h.getCamera)
	mux.HandleFunc("GET /v1/devices/{device_id}/cameras", h.listCameras)
	mux.HandleFunc("POST /v1/photos/complete", h.completePhoto)
	mux.HandleFunc("GET /v1/photos/{capture_id}", h.getPhoto)
	h.handler = mux
	return h
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.handler.ServeHTTP(w, r)
}

func (h *HTTPHandler) bindCamera(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var input struct {
		CameraID     string             `json:"camera_id"`
		DeviceID     string             `json:"device_id"`
		Capabilities CameraCapabilities `json:"capabilities"`
		Profile      CameraProfile      `json:"profile"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	result, err := h.service.BindCamera(r.Context(), owner, CameraBinding{
		CameraID: input.CameraID, DeviceID: input.DeviceID,
		Capabilities: input.Capabilities, Profile: input.Profile,
	})
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *HTTPHandler) getCamera(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	result, err := h.service.GetCamera(r.Context(), owner, r.PathValue("camera_id"))
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *HTTPHandler) listCameras(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	result, err := h.service.ListCameras(r.Context(), owner, r.PathValue("device_id"))
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Cameras []CameraBinding `json:"cameras"`
	}{Cameras: result})
}

func (h *HTTPHandler) completePhoto(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	var input CompletePhotoInput
	if !decodeJSON(w, r, &input) {
		return
	}
	result, err := h.service.CompletePhoto(r.Context(), owner, input)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *HTTPHandler) getPhoto(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	result, err := h.service.GetPhoto(r.Context(), owner, r.PathValue("capture_id"))
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *HTTPHandler) owner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := h.auth.Authenticate(r.Context(), r.Header)
	if err != nil {
		writeError(w, http.StatusUnauthorized, core.CodeUnauthenticated)
		return "", false
	}
	return owner, true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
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
	}{Error: struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: string(code), Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
