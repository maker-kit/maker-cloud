package admin

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/core"
)

const maxRequestBody = 64 << 10

//go:embed web/*
var embeddedWeb embed.FS

func NewHTTPHandler(service *Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/", http.StatusPermanentRedirect)
	})
	mux.HandleFunc("GET /admin/api/snapshot", func(w http.ResponseWriter, r *http.Request) {
		snapshot, err := service.Snapshot(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, snapshot)
	})
	mux.HandleFunc("GET /admin/api/users", func(w http.ResponseWriter, r *http.Request) {
		query, err := parseListQuery(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		page, err := service.ListUsers(r.Context(), query)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("GET /admin/api/users/{user_id}", func(w http.ResponseWriter, r *http.Request) {
		user, err := service.GetUser(r.Context(), r.PathValue("user_id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, user)
	})
	mux.HandleFunc("GET /admin/api/onboarding/devices", func(w http.ResponseWriter, r *http.Request) {
		list, err := parseListQuery(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		page, err := service.ListOnboardingDevices(r.Context(), DeviceQuery{
			ListQuery: list, ProvisioningState: r.URL.Query().Get("provisioning_state"),
			ClaimState: r.URL.Query().Get("claim_state"), Presence: r.URL.Query().Get("presence"),
		})
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("GET /admin/api/onboarding/devices/{device_id}", func(w http.ResponseWriter, r *http.Request) {
		device, err := service.GetOnboardingDevice(r.Context(), r.PathValue("device_id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, device)
	})
	mux.HandleFunc("GET /admin/api/onboarding/bindings", func(w http.ResponseWriter, r *http.Request) {
		list, err := parseListQuery(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		page, err := service.ListDeviceBindings(r.Context(), BindingQuery{
			ListQuery: list, UserID: r.URL.Query().Get("user_id"),
			ClaimState: r.URL.Query().Get("claim_state"),
		})
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("GET /admin/api/onboarding/bindings/{device_id}", func(w http.ResponseWriter, r *http.Request) {
		binding, err := service.GetDeviceBinding(r.Context(), r.PathValue("device_id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, binding)
	})
	mux.HandleFunc("POST /admin/api/devices", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOrigin(w, r) {
			return
		}
		var body struct {
			DeviceID string `json:"device_id"`
		}
		if !decodeJSON(w, r, &body) {
			return
		}
		device, err := service.BindDevice(r.Context(), body.DeviceID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, device)
	})
	mux.HandleFunc("PUT /admin/api/grants/{app_id}/{device_id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOrigin(w, r) {
			return
		}
		var body struct {
			AppToDevice bool `json:"app_to_device"`
			DeviceToApp bool `json:"device_to_app"`
		}
		if !decodeJSON(w, r, &body) {
			return
		}
		grant, err := service.PutGrant(
			r.Context(), r.PathValue("app_id"), r.PathValue("device_id"),
			body.AppToDevice, body.DeviceToApp,
		)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, grant)
	})
	mux.HandleFunc("DELETE /admin/api/grants/{app_id}/{device_id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOrigin(w, r) {
			return
		}
		if err := service.RevokeGrant(r.Context(), r.PathValue("app_id"), r.PathValue("device_id")); err != nil {
			writeServiceError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	web, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		panic(err)
	}
	static := http.StripPrefix("/admin/", http.FileServer(http.FS(web)))
	mux.Handle("GET /admin/", noStore(static))
	return mux
}

func parseListQuery(r *http.Request) (ListQuery, error) {
	query := ListQuery{Query: r.URL.Query().Get("q")}
	var err error
	if value := r.URL.Query().Get("offset"); value != "" {
		query.Offset, err = strconv.Atoi(value)
		if err != nil {
			return ListQuery{}, core.ErrInvalidArgument
		}
	}
	if value := r.URL.Query().Get("limit"); value != "" {
		query.Limit, err = strconv.Atoi(value)
		if err != nil {
			return ListQuery{}, core.ErrInvalidArgument
		}
	}
	query = normalizeListQuery(query)
	if err := validateListQuery(query); err != nil {
		return ListQuery{}, err
	}
	return query, nil
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "请求必须是 application/json。")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "请求 JSON 无效。")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_argument", "请求只能包含一个 JSON 对象。")
		return false
	}
	return true
}

func allowSameOrigin(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host != r.Host || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		writeError(w, http.StatusForbidden, "forbidden", "管理写入只接受同源请求。")
		return false
	}
	return true
}

func writeServiceError(w http.ResponseWriter, err error) {
	code := core.CodeOf(err)
	switch code {
	case core.CodeInvalidArgument:
		writeError(w, http.StatusBadRequest, string(code), "请求参数无效。")
	case core.CodeNotFound:
		writeError(w, http.StatusNotFound, string(code), "对象不存在或不可访问。")
	case core.CodeConflict:
		writeError(w, http.StatusConflict, string(code), "对象已绑定。")
	case core.CodeForbidden:
		writeError(w, http.StatusForbidden, string(code), "对象状态不允许该操作。")
	default:
		writeError(w, http.StatusServiceUnavailable, "unavailable", "IoT 服务暂时不可用。")
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{Error: struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
