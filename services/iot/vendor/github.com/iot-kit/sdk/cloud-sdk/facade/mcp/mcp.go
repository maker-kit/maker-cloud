// Package mcpfacade exposes Cloud_Core over the MCP streamable HTTP transport.
// Every tool delegates exactly once to the same service used by HTTP.
package mcpfacade

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/identity"
	mcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type ownerContextKey struct{}

type registerDeviceInput struct {
	DeviceID string `json:"device_id"`
}

type getDeviceInput struct {
	DeviceID string `json:"device_id"`
}

type registerAppInput struct {
	AppID string `json:"app_id"`
}

type getAppInput struct {
	AppID string `json:"app_id"`
}

type putGrantInput struct {
	AppID       string `json:"app_id"`
	DeviceID    string `json:"device_id"`
	AppToDevice bool   `json:"app_to_device"`
	DeviceToApp bool   `json:"device_to_app"`
}

type getGrantInput struct {
	AppID    string `json:"app_id"`
	DeviceID string `json:"device_id"`
}

type revokeGrantInput struct {
	AppID    string `json:"app_id"`
	DeviceID string `json:"device_id"`
}

type presignUploadInput struct {
	ContentType string `json:"content_type"`
}

type presignDownloadInput struct {
	ObjectKey string `json:"object_key"`
}

type sendFrameInput struct {
	AppID     string `json:"app_id"`
	FrameJSON string `json:"frame_json"`
}

type listDevicesOutput struct {
	Devices []binding.Device `json:"devices"`
}

type listAppsOutput struct {
	Apps []binding.App `json:"apps"`
}

type revokeGrantOutput struct {
	Revoked bool `json:"revoked"`
}

type sendFrameOutput struct {
	Accepted bool `json:"accepted"`
}

// New returns an MCP streamable HTTP handler. Authentication covers every
// request, including initialization and tool discovery, and stores the opaque
// upstream ownership value in the request context consumed by tool handlers.
func New(service core.Service, auth identity.OwnerAuthenticator) http.Handler {
	server := newServer(service)
	streamable := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless:    true,
			JSONResponse: true,
		},
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, err := auth.Authenticate(r.Context(), r.Header)
		if err != nil {
			writeUnauthenticated(w)
			return
		}
		ctx := context.WithValue(r.Context(), ownerContextKey{}, owner)
		streamable.ServeHTTP(w, r.WithContext(ctx))
	})
}

func newServer(service core.Service) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "iot",
		Version: "0.1.0",
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "register_device",
		Description: "Register a device within the current ownership scope.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in registerDeviceInput) (*mcp.CallToolResult, binding.Device, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[binding.Device](err)
		}
		out, err := service.RegisterDevice(ctx, owner, in.DeviceID)
		if err != nil {
			return toolFailure[binding.Device](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_device",
		Description: "Get a device within the current ownership scope.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getDeviceInput) (*mcp.CallToolResult, binding.Device, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[binding.Device](err)
		}
		out, err := service.GetDevice(ctx, owner, in.DeviceID)
		if err != nil {
			return toolFailure[binding.Device](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_devices",
		Description: "List devices within the current ownership scope.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, listDevicesOutput, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[listDevicesOutput](err)
		}
		devices, err := service.ListDevices(ctx, owner)
		if err != nil {
			return toolFailure[listDevicesOutput](err)
		}
		return nil, listDevicesOutput{Devices: devices}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "register_app",
		Description: "Register an application within the current ownership scope.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in registerAppInput) (*mcp.CallToolResult, binding.App, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[binding.App](err)
		}
		out, err := service.RegisterApp(ctx, owner, in.AppID)
		if err != nil {
			return toolFailure[binding.App](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_app",
		Description: "Get an application within the current ownership scope.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getAppInput) (*mcp.CallToolResult, binding.App, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[binding.App](err)
		}
		out, err := service.GetApp(ctx, owner, in.AppID)
		if err != nil {
			return toolFailure[binding.App](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_apps",
		Description: "List applications within the current ownership scope.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, listAppsOutput, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[listAppsOutput](err)
		}
		apps, err := service.ListApps(ctx, owner)
		if err != nil {
			return toolFailure[listAppsOutput](err)
		}
		return nil, listAppsOutput{Apps: apps}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "put_grant",
		Description: "Create or replace an app-device grant.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in putGrantInput) (*mcp.CallToolResult, binding.Grant, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[binding.Grant](err)
		}
		out, err := service.PutGrant(ctx, owner, binding.Grant{
			AppID:       in.AppID,
			DeviceID:    in.DeviceID,
			AppToDevice: in.AppToDevice,
			DeviceToApp: in.DeviceToApp,
		})
		if err != nil {
			return toolFailure[binding.Grant](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_grant",
		Description: "Get an app-device grant.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getGrantInput) (*mcp.CallToolResult, binding.Grant, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[binding.Grant](err)
		}
		out, err := service.GetGrant(ctx, owner, in.AppID, in.DeviceID)
		if err != nil {
			return toolFailure[binding.Grant](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "revoke_grant",
		Description: "Revoke an app-device grant.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in revokeGrantInput) (*mcp.CallToolResult, revokeGrantOutput, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[revokeGrantOutput](err)
		}
		if err := service.RevokeGrant(ctx, owner, in.AppID, in.DeviceID); err != nil {
			return toolFailure[revokeGrantOutput](err)
		}
		return nil, revokeGrantOutput{Revoked: true}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "presign_upload",
		Description: "Create a presigned S3-compatible upload URL.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in presignUploadInput) (*mcp.CallToolResult, core.PresignedUpload, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[core.PresignedUpload](err)
		}
		out, err := service.PresignUpload(ctx, owner, in.ContentType, 0)
		if err != nil {
			return toolFailure[core.PresignedUpload](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "presign_download",
		Description: "Create a presigned S3-compatible download URL.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in presignDownloadInput) (*mcp.CallToolResult, core.PresignedDownload, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[core.PresignedDownload](err)
		}
		out, err := service.PresignDownload(ctx, owner, in.ObjectKey, 0)
		if err != nil {
			return toolFailure[core.PresignedDownload](err)
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "send_frame",
		Description: "Relay a raw Frame JSON string through the shared cloud relay.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sendFrameInput) (*mcp.CallToolResult, sendFrameOutput, error) {
		owner, err := ownerFromContext(ctx)
		if err != nil {
			return toolFailure[sendFrameOutput](err)
		}
		if err := service.RelayAsApp(ctx, owner, in.AppID, []byte(in.FrameJSON)); err != nil {
			return toolFailure[sendFrameOutput](err)
		}
		return nil, sendFrameOutput{Accepted: true}, nil
	})

	return server
}

func ownerFromContext(ctx context.Context) (string, error) {
	owner, _ := ctx.Value(ownerContextKey{}).(string)
	if owner == "" {
		return "", core.ErrUnauthenticated
	}
	return owner, nil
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

func writeUnauthenticated(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{
		Error: struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{
			Code:    string(core.CodeUnauthenticated),
			Message: "unauthenticated",
		},
	})
}
