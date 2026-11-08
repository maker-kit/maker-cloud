package photo

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/frame"
)

// BindingAwareCloud adds the maker-cloud camera/main binding check while
// preserving the cloud-sdk Service surface and relay implementation.
type BindingAwareCloud struct {
	core.Service
	photos *Service
}

func NewBindingAwareCloud(service core.Service, photos *Service) *BindingAwareCloud {
	return &BindingAwareCloud{Service: service, photos: photos}
}

func (c *BindingAwareCloud) RelayAsApp(ctx context.Context, owner, appID string, raw []byte) error {
	decoded, payload, err := inspectFrame(raw)
	if err != nil {
		return err
	}
	binding, bindingErr := c.photos.GetCamera(ctx, owner, decoded.Target.Id)
	if bindingErr != nil && core.CodeOf(bindingErr) != core.CodeNotFound {
		return bindingErr
	}
	isCameraMethod := payload != nil && strings.HasPrefix(payload.Method, "device.camera.")
	if bindingErr != nil && !isCameraMethod {
		return c.Service.RelayAsApp(ctx, owner, appID, raw)
	}
	if bindingErr != nil {
		return bindingErr
	}
	if !isCameraMethod {
		return core.ErrForbidden
	}
	if err := validateCameraPayload(*payload, binding, true); err != nil {
		return err
	}
	return c.Service.RelayAsApp(ctx, owner, appID, raw)
}

func (c *BindingAwareCloud) HandleMQTTIngress(ctx context.Context, actualTopic string, raw []byte) error {
	decoded, payload, err := inspectFrame(raw)
	if err != nil {
		return err
	}
	parts := strings.Split(actualTopic, "/")
	if len(parts) != 3 {
		return c.Service.HandleMQTTIngress(ctx, actualTopic, raw)
	}
	var cameraID string
	var outbound bool
	switch {
	case parts[0] == "app" && parts[2] == "send":
		if parts[1] != decoded.Source.Id {
			return core.ErrInvalidArgument
		}
		cameraID = decoded.Target.Id
		outbound = true
	case parts[0] == "iot" && parts[2] == "up":
		if parts[1] != decoded.Source.Id {
			return core.ErrInvalidArgument
		}
		cameraID = decoded.Source.Id
	default:
		return c.Service.HandleMQTTIngress(ctx, actualTopic, raw)
	}
	binding, bindingErr := c.photos.getCameraByID(ctx, cameraID)
	if bindingErr != nil && core.CodeOf(bindingErr) != core.CodeNotFound {
		return bindingErr
	}
	isCameraMethod := payload != nil && strings.HasPrefix(payload.Method, "device.camera.")
	if bindingErr != nil && !isCameraMethod {
		return c.Service.HandleMQTTIngress(ctx, actualTopic, raw)
	}
	if bindingErr != nil {
		return bindingErr
	}
	if !isCameraMethod {
		return core.ErrForbidden
	}
	if err := validateCameraPayload(*payload, binding, outbound); err != nil {
		return err
	}
	return c.Service.HandleMQTTIngress(ctx, actualTopic, raw)
}

type routedCameraPayload struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func inspectFrame(raw []byte) (frame.Frame, *routedCameraPayload, error) {
	decoded, err := frame.Decode(raw)
	if err != nil {
		return frame.Frame{}, nil, core.ErrInvalidArgument
	}
	var payload routedCameraPayload
	if err := json.Unmarshal(decoded.Payload, &payload); err != nil {
		return decoded, nil, nil
	}
	if payload.Method == "" {
		return decoded, nil, nil
	}
	return decoded, &payload, nil
}

func validateCameraPayload(payload routedCameraPayload, binding CameraBinding, outbound bool) error {
	var params struct {
		DeviceID *string `json:"device_id"`
		CameraID *string `json:"camera_id"`
	}
	if len(payload.Params) > 0 && string(payload.Params) != "null" {
		if err := json.Unmarshal(payload.Params, &params); err != nil {
			return core.ErrInvalidArgument
		}
	}
	if params.DeviceID != nil && *params.DeviceID != binding.DeviceID {
		return core.ErrForbidden
	}
	if params.CameraID != nil && *params.CameraID != binding.CameraID {
		return core.ErrForbidden
	}
	if outbound && payload.Method == "device.camera.capture" && params.DeviceID == nil {
		return core.ErrInvalidArgument
	}
	if !outbound && (payload.Method == "device.camera.state" || payload.Method == "device.camera.captured") &&
		(params.DeviceID == nil || params.CameraID == nil) {
		return core.ErrInvalidArgument
	}
	return nil
}
