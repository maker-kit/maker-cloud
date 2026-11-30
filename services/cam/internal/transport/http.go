package transport

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

type HTTPOptions struct {
	ArchiveUploadEnabled bool
	Verifier             TokenVerifier
}

func HTTPHandler(service *cam.Service, configured ...HTTPOptions) http.Handler {
	var options HTTPOptions
	if len(configured) > 0 {
		options = configured[0]
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	if options.ArchiveUploadEnabled {
		mux.HandleFunc("POST /v1/cam/archives", func(w http.ResponseWriter, r *http.Request) {
			mediaType, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mediaType != cam.ArchiveMIME || len(parameters) != 0 || r.Header.Get("Content-Encoding") != "" {
				writeError(w, cam.ErrInvalidArgument)
				return
			}
			if r.ContentLength > cam.MaxArchiveBytes {
				writeError(w, cam.ErrArchiveTooLarge)
				return
			}
			defer r.Body.Close()
			result, err := service.UploadArchive(r.Context(), http.MaxBytesReader(w, r.Body, cam.MaxArchiveBytes+1))
			if err != nil {
				writeError(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, result)
		})
	}
	mux.HandleFunc("POST /v1/cam/jobs", func(w http.ResponseWriter, r *http.Request) {
		var input cam.CreateInput
		if err := decodeStrict(w, r, &input); err != nil {
			writeError(w, cam.ErrInvalidArgument)
			return
		}
		result, err := service.Create(r.Context(), input)
		if err != nil {
			writeError(w, err)
			return
		}
		status := http.StatusAccepted
		if result.Reused {
			status = http.StatusOK
		}
		writeJSON(w, status, result)
	})
	mux.HandleFunc("GET /v1/cam/jobs/{job_id}", func(w http.ResponseWriter, r *http.Request) {
		current, err := currentSource(r)
		if err != nil {
			writeError(w, cam.ErrInvalidArgument)
			return
		}
		job, err := service.Get(r.Context(), r.PathValue("job_id"), current)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, job)
	})
	mux.HandleFunc("POST /v1/cam/jobs/{job_id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > 0 {
			writeError(w, cam.ErrInvalidArgument)
			return
		}
		job, err := service.Cancel(r.Context(), r.PathValue("job_id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	})
	mux.HandleFunc("GET /v1/cam/jobs/{job_id}/artifacts/{kind}", func(w http.ResponseWriter, r *http.Request) {
		artifact, path, err := service.ArtifactPath(r.Context(), r.PathValue("job_id"), r.PathValue("kind"))
		if err != nil {
			writeError(w, err)
			return
		}
		file, err := os.Open(path)
		if err != nil {
			writeError(w, cam.ErrArtifactNotFound)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", artifact.MIMEType)
		w.Header().Set("Content-Length", strconv.FormatInt(artifact.SizeBytes, 10))
		w.Header().Set("ETag", "\""+strings.TrimPrefix(artifact.SHA256, "sha256:")+"\"")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, file)
	})
	protected := authenticated(mux, options.Verifier)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
			mux.ServeHTTP(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func decodeStrict(w http.ResponseWriter, r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return cam.ErrInvalidArgument
	}
	return nil
}

func currentSource(r *http.Request) (*cam.SourceIdentity, error) {
	head := r.URL.Query().Get("current_source_head")
	revisionText := r.URL.Query().Get("current_source_revision")
	if head == "" && revisionText == "" {
		return nil, nil
	}
	if head == "" || revisionText == "" {
		return nil, cam.ErrInvalidArgument
	}
	revision, err := strconv.ParseInt(revisionText, 10, 64)
	if err != nil || revision <= 0 {
		return nil, cam.ErrInvalidArgument
	}
	return &cam.SourceIdentity{HeadToken: head, Revision: revision}, nil
}

func writeError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, cam.ErrUnauthenticated):
		status, code = http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, cam.ErrInvalidArgument):
		status, code = http.StatusBadRequest, "invalid_argument"
	case errors.Is(err, cam.ErrArchiveTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "archive_too_large"
	case errors.Is(err, cam.ErrObjectNotFound):
		status, code = http.StatusNotFound, "archive_not_found"
	case errors.Is(err, cam.ErrArchiveMismatch):
		status, code = http.StatusUnprocessableEntity, "archive_mismatch"
	case errors.Is(err, cam.ErrIdempotencyConflict):
		status, code = http.StatusConflict, "idempotency_conflict"
	case errors.Is(err, cam.ErrJobNotFound):
		status, code = http.StatusNotFound, "job_not_found"
	case errors.Is(err, cam.ErrJobNotCancellable):
		status, code = http.StatusConflict, "job_not_cancellable"
	case errors.Is(err, cam.ErrArtifactNotFound):
		status, code = http.StatusNotFound, "artifact_not_found"
	}
	writeJSON(w, status, map[string]string{"code": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
