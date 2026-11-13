package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/xt-line/maker-kit/maker-cloud/services/shop/internal/catalog"
)

func HTTPHandler(store *catalog.Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /v1/products", func(w http.ResponseWriter, r *http.Request) {
		limit, limitErr := integerQuery(r, "limit", 20)
		offset, offsetErr := integerQuery(r, "offset", 0)
		if limitErr != nil || offsetErr != nil {
			writeError(w, catalog.ErrInvalidArgument)
			return
		}
		result, err := store.List(catalog.ListQuery{Category: r.URL.Query().Get("category"), Limit: limit, Offset: offset})
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /v1/products/{id}", func(w http.ResponseWriter, r *http.Request) {
		product, err := store.Get(r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, product)
	})
	return mux
}

func integerQuery(r *http.Request, name string, fallback int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}

func writeError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadRequest, "invalid_argument"
	if errors.Is(err, catalog.ErrNotFound) {
		status, code = http.StatusNotFound, "not_found"
	}
	writeJSON(w, status, map[string]string{"code": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
