package deviceclaim

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listOutput struct {
	Devices []DeviceView `json:"devices"`
}

func NewMCPHandler(service *Service) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "maker-cloud/iot-devices", Version: "0.1.0"}, nil)

	mcp.AddTool(server, &mcp.Tool{Name: "device.register", Description: "在可信开发入口注册或重试设备身份。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input RegisterInput) (*mcp.CallToolResult, RegisterResult, error) {
			result, err := service.Register(ctx, input)
			return toolResult(result, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "device.claim", Description: "用真实账号 JWT 和短期 token/PIN 原子认领设备。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input ClaimInput) (*mcp.CallToolResult, ClaimResult, error) {
			result, err := service.Claim(ctx, input)
			return toolResult(result, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "device.enroll_app", Description: "为 JWT sub 已拥有的设备登记当前客户端独立 App 身份。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input EnrollAppInput) (*mcp.CallToolResult, EnrollAppResult, error) {
			result, err := service.EnrollApp(ctx, input)
			return toolResult(result, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "device.list", Description: "按 JWT sub 列出当前用户认领的设备。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input ListInput) (*mcp.CallToolResult, listOutput, error) {
			items, err := service.List(ctx, input)
			return toolResult(listOutput{Devices: items}, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "device.open_session", Description: "设备凭长期 secret 打开当前 boot 的 presence session。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input OpenSessionInput) (*mcp.CallToolResult, SessionResult, error) {
			result, err := service.OpenSession(ctx, input)
			return toolResult(result, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "device.report_presence", Description: "上报当前 session 的单调 runtime 状态。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input PresenceInput) (*mcp.CallToolResult, PresenceResult, error) {
			result, err := service.ReportPresence(ctx, input)
			return toolResult(result, err)
		})

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	})
}

func toolResult[T any](value T, err error) (*mcp.CallToolResult, T, error) {
	if err == nil {
		return nil, value, nil
	}
	code := "unavailable"
	switch {
	case errors.Is(err, ErrInvalidArgument):
		code = "invalid_argument"
	case errors.Is(err, ErrUnauthenticated):
		code = "unauthenticated"
	case errors.Is(err, ErrForbidden):
		code = "forbidden"
	case errors.Is(err, ErrNotFound):
		code = "not_found"
	case errors.Is(err, ErrConflict), errors.Is(err, ErrStalePresence):
		code = "conflict"
	case errors.Is(err, ErrExpired):
		code = "expired"
	case errors.Is(err, ErrRateLimited):
		code = "rate_limited"
	}
	var zero T
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code}}}, zero, nil
}
