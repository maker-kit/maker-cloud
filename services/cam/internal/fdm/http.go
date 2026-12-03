package fdm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/transport"
)

type ownerKey struct{}
type jobInput struct {
	ID string `json:"job_id"`
}

type createResult struct {
	Job    Job  `json:"job"`
	Reused bool `json:"reused"`
}

func Handler(service *Service, verifier transport.TokenVerifier) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/fdm/archives", func(w http.ResponseWriter, r *http.Request) {
		media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != ModelMIME || len(params) != 0 || r.Header.Get("Content-Encoding") != "" {
			write(w, 415, map[string]string{"code": "unsupported_media_type"})
			return
		}
		if r.ContentLength > MaxInput {
			writeError(w, errTooLarge)
			return
		}
		archive, err := service.Upload(owner(r.Context()), r.Body)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 201, map[string]Archive{"archive": archive})
	})
	mux.HandleFunc("POST /v1/fdm/jobs", func(w http.ResponseWriter, r *http.Request) {
		var input CreateInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		decoder.DisallowUnknownFields()
		var trailing any
		if decoder.Decode(&input) != nil || decoder.Decode(&trailing) != io.EOF {
			writeError(w, errArgument)
			return
		}
		job, reused, err := service.Create(owner(r.Context()), input)
		if err != nil {
			writeError(w, err)
			return
		}
		status := 202
		if reused {
			status = 200
		}
		write(w, status, createResult{Job: job, Reused: reused})
	})
	mux.HandleFunc("GET /v1/fdm/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		job, err := service.Get(owner(r.Context()), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, job)
	})
	mux.HandleFunc("POST /v1/fdm/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Body.Read(make([]byte, 1)); err != io.EOF {
			writeError(w, errArgument)
			return
		}
		job, err := service.Cancel(owner(r.Context()), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 202, job)
	})
	mux.HandleFunc("GET /v1/fdm/jobs/{id}/artifacts/{kind}", func(w http.ResponseWriter, r *http.Request) {
		file, artifact, err := service.Artifact(owner(r.Context()), r.PathValue("id"), r.PathValue("kind"))
		if err != nil {
			writeError(w, err)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", artifact.MIMEType)
		w.Header().Set("Content-Length", strconv.FormatInt(artifact.SizeBytes, 10))
		w.Header().Set("ETag", `"`+strings.TrimPrefix(artifact.SHA256, "sha256:")+`"`)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		_, _ = io.Copy(w, file)
	})
	mux.Handle("/mcp", mcpHandler(service))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/healthz" {
			write(w, 200, map[string]string{"status": "ok"})
			return
		}
		header := r.Header.Values("Authorization")
		var subject string
		if len(header) == 1 && len(header[0]) < 16<<10 && verifier != nil {
			fields := strings.Fields(header[0])
			if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
				if verified, err := verifier.Verify(fields[1]); err == nil {
					subject = verified
				}
			}
		}
		if subject == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			write(w, 401, map[string]string{"code": "unauthenticated"})
			return
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ownerKey{}, subject)))
	})
}

func mcpHandler(service *Service) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "maker-cloud/fdm", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "fdm.job.create", Description: "Slice an uploaded placement-only 3MF."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input CreateInput) (*mcp.CallToolResult, createResult, error) {
			job, reused, err := service.Create(owner(ctx), input)
			return toolResult(createResult{Job: job, Reused: reused}, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "fdm.job.get", Description: "Read an FDM task and artifact metadata."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input jobInput) (*mcp.CallToolResult, Job, error) {
			job, err := service.Get(owner(ctx), input.ID)
			return toolResult(job, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "fdm.job.cancel", Description: "Cancel a queued or running FDM task."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input jobInput) (*mcp.CallToolResult, Job, error) {
			job, err := service.Cancel(owner(ctx), input.ID)
			return toolResult(job, err)
		})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func owner(ctx context.Context) string {
	id, _ := ctx.Value(ownerKey{}).(string)
	return id
}

func toolResult[T any](value T, err error) (*mcp.CallToolResult, T, error) {
	if err == nil {
		return nil, value, nil
	}
	_, code := classify(err)
	var zero T
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code}}}, zero, nil
}

func classify(err error) (int, string) {
	switch {
	case errors.Is(err, errArgument):
		return 400, "invalid_argument"
	case errors.Is(err, errTooLarge):
		return 413, "archive_too_large"
	case errors.Is(err, errModel):
		return 422, "invalid_3mf"
	case errors.Is(err, errMissing):
		return 404, "not_found"
	case errors.Is(err, errConflict):
		return 409, "conflict"
	case errors.Is(err, errCapacity):
		return 429, "capacity"
	default:
		return 500, "internal_error"
	}
}

func writeError(w http.ResponseWriter, err error) {
	status, code := classify(err)
	write(w, status, map[string]string{"code": code})
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
