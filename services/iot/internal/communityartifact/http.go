package communityartifact

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/core"
)

const maxJSONBody = 64 << 10

var objectKeyPattern = regexp.MustCompile(`^owners/[0-9a-f]{64}/[0-9a-f]{32}$`)

type Handler struct {
	service core.Service
	owner   string
	token   string
}

func NewHandler(service core.Service, owner, token string) (*Handler, error) {
	if service == nil || strings.TrimSpace(owner) == "" || strings.TrimSpace(token) == "" {
		return nil, errors.New("community artifact handler requires service, owner, and token")
	}
	return &Handler{service: service, owner: owner, token: token}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, "invalid_argument")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var body struct {
		ObjectKey string `json:"object_key"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || !objectKeyPattern.MatchString(body.ObjectKey) {
		writeError(w, http.StatusBadRequest, "invalid_argument")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_argument")
		return
	}
	ticket, err := h.service.PresignDownload(r.Context(), h.owner, body.ObjectKey, 0)
	if err != nil {
		writeCoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ticket)
}

func (h *Handler) authorized(r *http.Request) bool {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return false
	}
	want := "Bearer " + h.token
	return len(values[0]) == len(want) && subtle.ConstantTimeCompare([]byte(values[0]), []byte(want)) == 1
}

func writeCoreError(w http.ResponseWriter, err error) {
	switch core.CodeOf(err) {
	case core.CodeInvalidArgument:
		writeError(w, http.StatusBadRequest, "invalid_argument")
	case core.CodeUnauthenticated:
		writeError(w, http.StatusUnauthorized, "unauthenticated")
	case core.CodeForbidden:
		writeError(w, http.StatusForbidden, "forbidden")
	case core.CodeNotFound:
		writeError(w, http.StatusNotFound, "not_found")
	default:
		writeError(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
