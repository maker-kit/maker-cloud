package admin

import (
	"context"
	"net/http"

	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bindDeviceInput struct {
	DeviceID string `json:"device_id" jsonschema:"要绑定到 demo-owner 的设备标识"`
}

type putGrantInput struct {
	AppID       string `json:"app_id"`
	DeviceID    string `json:"device_id"`
	AppToDevice bool   `json:"app_to_device"`
	DeviceToApp bool   `json:"device_to_app"`
}

type revokeGrantInput struct {
	AppID    string `json:"app_id"`
	DeviceID string `json:"device_id"`
}

type revokeGrantOutput struct {
	Revoked bool `json:"revoked"`
}

type userIDInput struct {
	UserID string `json:"user_id"`
}

type deviceIDInput struct {
	DeviceID string `json:"device_id"`
}

func NewMCPHandler(service *Service) http.Handler {
	server := newMCPServer(service)
	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
}

func newMCPServer(service *Service) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "maker-cloud/iot-admin",
		Version: "0.1.0",
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.snapshot",
		Description: "读取 demo-owner 的设备、App、双向授权，以及用户目录连接状态。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, Snapshot, error) {
		out, err := service.Snapshot(ctx)
		if err != nil {
			return toolFailure[Snapshot](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.list_users",
		Description: "分页筛选 User 服务公开账号目录，不返回任何凭据字段。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListQuery) (*mcp.CallToolResult, PublicUserPage, error) {
		out, err := service.ListUsers(ctx, in)
		if err != nil {
			return toolFailure[PublicUserPage](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.get_user",
		Description: "按 user_id 读取公开账号详情。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in userIDInput) (*mcp.CallToolResult, PublicUser, error) {
		out, err := service.GetUser(ctx, in.UserID)
		if err != nil {
			return toolFailure[PublicUser](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.list_onboarding_devices",
		Description: "分页筛选真实 onboarding 设备的安全状态投影。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in DeviceQuery) (*mcp.CallToolResult, OnboardingDevicePage, error) {
		out, err := service.ListOnboardingDevices(ctx, in)
		if err != nil {
			return toolFailure[OnboardingDevicePage](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.get_onboarding_device",
		Description: "按 device_id 读取真实 onboarding 设备详情。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deviceIDInput) (*mcp.CallToolResult, OnboardingDevice, error) {
		out, err := service.GetOnboardingDevice(ctx, in.DeviceID)
		if err != nil {
			return toolFailure[OnboardingDevice](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.list_device_bindings",
		Description: "分页筛选 JWT claim 建立的用户与设备绑定；不是 legacy grant。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in BindingQuery) (*mcp.CallToolResult, DeviceBindingPage, error) {
		out, err := service.ListDeviceBindings(ctx, in)
		if err != nil {
			return toolFailure[DeviceBindingPage](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.get_device_binding",
		Description: "按 device_id 读取 JWT claim 建立的用户与设备绑定详情。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deviceIDInput) (*mcp.CallToolResult, DeviceBinding, error) {
		out, err := service.GetDeviceBinding(ctx, in.DeviceID)
		if err != nil {
			return toolFailure[DeviceBinding](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.bind_device",
		Description: "把一个新设备绑定到固定的 demo-owner。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bindDeviceInput) (*mcp.CallToolResult, Device, error) {
		out, err := service.BindDevice(ctx, in.DeviceID)
		if err != nil {
			return toolFailure[Device](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.put_grant",
		Description: "创建或替换 demo-owner 内一个 App 与设备的双向授权。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in putGrantInput) (*mcp.CallToolResult, Grant, error) {
		out, err := service.PutGrant(ctx, in.AppID, in.DeviceID, in.AppToDevice, in.DeviceToApp)
		if err != nil {
			return toolFailure[Grant](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin.revoke_grant",
		Description: "撤销 demo-owner 内指定 App 与设备之间的全部方向授权。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in revokeGrantInput) (*mcp.CallToolResult, revokeGrantOutput, error) {
		if err := service.RevokeGrant(ctx, in.AppID, in.DeviceID); err != nil {
			return toolFailure[revokeGrantOutput](err)
		}
		return nil, revokeGrantOutput{Revoked: true}, nil
	})

	return server
}

func toolFailure[T any](err error) (*mcp.CallToolResult, T, error) {
	var zero T
	code := core.CodeOf(err)
	if code == "" {
		code = core.CodeUnavailable
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: string(code)}},
	}, zero, nil
}
