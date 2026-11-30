package transport

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

type getInput struct {
	JobID                 string `json:"job_id" jsonschema:"CAM task identifier"`
	CurrentSourceHead     string `json:"current_source_head,omitempty" jsonschema:"Current project head token for stale comparison"`
	CurrentSourceRevision int64  `json:"current_source_revision,omitempty" jsonschema:"Current project revision for stale comparison"`
}

type cancelInput struct {
	JobID string `json:"job_id" jsonschema:"CAM task identifier"`
}

func MCPHandler(service *cam.Service, verifier TokenVerifier) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "maker-cloud/cam", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "cam.job.create", Description: "Freeze a controlled Cavo archive and enqueue virtual panel-layout or surface-local CAM."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input cam.CreateInput) (*mcp.CallToolResult, cam.CreateResult, error) {
			value, err := service.Create(ctx, input)
			return toolResult(value, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "cam.job.get", Description: "Read CAM task state and artifact metadata."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input getInput) (*mcp.CallToolResult, cam.Job, error) {
			var current *cam.SourceIdentity
			if input.CurrentSourceHead != "" || input.CurrentSourceRevision != 0 {
				if input.CurrentSourceHead == "" || input.CurrentSourceRevision <= 0 {
					return toolResult(cam.Job{}, cam.ErrInvalidArgument)
				}
				current = &cam.SourceIdentity{HeadToken: input.CurrentSourceHead, Revision: input.CurrentSourceRevision}
			}
			value, err := service.Get(ctx, input.JobID, current)
			return toolResult(value, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "cam.job.cancel", Description: "Cancel a queued or running CAM task before artifact publication."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input cancelInput) (*mcp.CallToolResult, cam.Job, error) {
			value, err := service.Cancel(ctx, input.JobID)
			return toolResult(value, err)
		})
	return authenticated(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}), verifier)
}

func toolResult[T any](value T, err error) (*mcp.CallToolResult, T, error) {
	if err == nil {
		return nil, value, nil
	}
	code := "internal_error"
	switch {
	case errors.Is(err, cam.ErrUnauthenticated):
		code = "unauthenticated"
	case errors.Is(err, cam.ErrInvalidArgument):
		code = "invalid_argument"
	case errors.Is(err, cam.ErrObjectNotFound):
		code = "archive_not_found"
	case errors.Is(err, cam.ErrArchiveMismatch):
		code = "archive_mismatch"
	case errors.Is(err, cam.ErrIdempotencyConflict):
		code = "idempotency_conflict"
	case errors.Is(err, cam.ErrJobNotFound):
		code = "job_not_found"
	case errors.Is(err, cam.ErrJobNotCancellable):
		code = "job_not_cancellable"
	}
	var zero T
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code}}}, zero, nil
}
