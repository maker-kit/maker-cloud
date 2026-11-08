package photo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/objectstore"
)

type Repository interface {
	UpsertCamera(context.Context, CameraBinding) (CameraBinding, error)
	GetCamera(context.Context, string, string) (CameraBinding, error)
	GetCameraByID(context.Context, string) (CameraBinding, error)
	ListCameras(context.Context, string, string) ([]CameraBinding, error)
	CreatePhoto(context.Context, PhotoImage) (PhotoImage, error)
	GetPhoto(context.Context, string, string) (PhotoImage, error)
	Close()
}

func (s *Service) getCameraByID(ctx context.Context, cameraID string) (CameraBinding, error) {
	result, err := s.repo.GetCameraByID(ctx, cameraID)
	return result, mapRepositoryError(err)
}

type Cloud interface {
	RegisterDevice(context.Context, string, string) (binding.Device, error)
	GetDevice(context.Context, string, string) (binding.Device, error)
	PresignDownload(context.Context, string, string, time.Duration) (core.PresignedDownload, error)
}

type ObjectStore interface {
	Stat(context.Context, string) (objectstore.ObjectInfo, error)
}

type Service struct {
	repo    Repository
	cloud   Cloud
	objects ObjectStore
	now     func() time.Time
}

func NewService(repo Repository, cloud Cloud, objects ObjectStore) *Service {
	return &Service{repo: repo, cloud: cloud, objects: objects, now: time.Now}
}

func (s *Service) BindCamera(ctx context.Context, owner string, input CameraBinding) (CameraBinding, error) {
	if strings.TrimSpace(owner) == "" || !validCameraBinding(input) {
		return CameraBinding{}, core.ErrInvalidArgument
	}
	mainDevice, err := s.cloud.GetDevice(ctx, owner, input.DeviceID)
	if err != nil {
		return CameraBinding{}, err
	}
	if mainDevice.Status != binding.StatusActive {
		return CameraBinding{}, core.ErrForbidden
	}
	cameraDevice, err := s.cloud.GetDevice(ctx, owner, input.CameraID)
	if err != nil {
		if core.CodeOf(err) != core.CodeNotFound {
			return CameraBinding{}, err
		}
		cameraDevice, err = s.cloud.RegisterDevice(ctx, owner, input.CameraID)
		if err != nil {
			return CameraBinding{}, err
		}
	}
	if cameraDevice.Status != binding.StatusActive {
		return CameraBinding{}, core.ErrForbidden
	}

	input.OwnerID = owner
	input.Status = "active"
	input.BindingRevision = cameraRevision(input)
	input.Provision = provision(input.CameraID)
	stored, err := s.repo.UpsertCamera(ctx, input)
	return stored, mapRepositoryError(err)
}

func (s *Service) GetCamera(ctx context.Context, owner, cameraID string) (CameraBinding, error) {
	if strings.TrimSpace(owner) == "" || !binding.ValidID(cameraID) {
		return CameraBinding{}, core.ErrInvalidArgument
	}
	result, err := s.repo.GetCamera(ctx, owner, cameraID)
	return result, mapRepositoryError(err)
}

func (s *Service) ListCameras(ctx context.Context, owner, deviceID string) ([]CameraBinding, error) {
	if strings.TrimSpace(owner) == "" || !binding.ValidID(deviceID) {
		return nil, core.ErrInvalidArgument
	}
	if _, err := s.cloud.GetDevice(ctx, owner, deviceID); err != nil {
		return nil, err
	}
	items, err := s.repo.ListCameras(ctx, owner, deviceID)
	if items == nil {
		items = []CameraBinding{}
	}
	return items, mapRepositoryError(err)
}

func (s *Service) CompletePhoto(ctx context.Context, owner string, input CompletePhotoInput) (PhotoImage, error) {
	if strings.TrimSpace(owner) == "" || !validPhotoInput(input) {
		return PhotoImage{}, core.ErrInvalidArgument
	}
	camera, err := s.repo.GetCamera(ctx, owner, input.CameraID)
	if err != nil {
		return PhotoImage{}, mapRepositoryError(err)
	}
	if camera.DeviceID != input.DeviceID || camera.Status != "active" ||
		camera.Profile.WorkspaceID != input.WorkspaceID || !supports(camera.Capabilities, input) ||
		!validCalibration(input.Calibration, camera, input.WorkspaceID) {
		return PhotoImage{}, core.ErrForbidden
	}

	// The existing cloud call proves owner metadata and object existence before issuing a short ticket.
	if _, err := s.cloud.PresignDownload(ctx, owner, input.ImageID, 0); err != nil {
		return PhotoImage{}, err
	}
	info, err := s.objects.Stat(ctx, input.ImageID)
	if err != nil {
		return PhotoImage{}, mapObjectError(err)
	}
	if info.Size != input.SizeBytes || info.ContentType != input.ContentType {
		return PhotoImage{}, core.ErrConflict
	}

	image := PhotoImage{
		CompletePhotoInput: input,
		OwnerID:            owner,
		Status:             "ready",
		CreatedAt:          s.now().UTC(),
	}
	image.RequestHash = photoRequestHash(input)
	stored, err := s.repo.CreatePhoto(ctx, image)
	return stored, mapRepositoryError(err)
}

func (s *Service) GetPhoto(ctx context.Context, owner, captureID string) (PhotoImage, error) {
	if strings.TrimSpace(owner) == "" || !binding.ValidID(captureID) {
		return PhotoImage{}, core.ErrInvalidArgument
	}
	image, err := s.repo.GetPhoto(ctx, owner, captureID)
	return image, mapRepositoryError(err)
}

func validCameraBinding(value CameraBinding) bool {
	if !binding.ValidID(value.CameraID) || !binding.ValidID(value.DeviceID) || value.CameraID == value.DeviceID ||
		!value.Capabilities.CaptureStill || value.Capabilities.MaxWidthPX <= 0 || value.Capabilities.MaxWidthPX > 65535 ||
		value.Capabilities.MaxHeightPX <= 0 || value.Capabilities.MaxHeightPX > 65535 {
		return false
	}
	contentTypes := map[string]bool{}
	for _, contentType := range value.Capabilities.ContentTypes {
		if contentType != "image/jpeg" && contentType != "image/png" {
			return false
		}
		contentTypes[contentType] = true
	}
	profile := value.Profile
	return len(contentTypes) > 0 && binding.ValidID(profile.WorkspaceID) &&
		finitePositive(profile.WidthMM) && finitePositive(profile.HeightMM) &&
		validText(profile.Origin, 64) && validText(profile.Axes, 64) &&
		binding.ValidID(profile.DeviceConfigRevision)
}

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validPhotoInput(value CompletePhotoInput) bool {
	return binding.ValidID(value.CaptureID) && validOpaqueKey(value.ImageID) &&
		binding.ValidID(value.CameraID) && binding.ValidID(value.DeviceID) && binding.ValidID(value.WorkspaceID) &&
		(value.ContentType == "image/jpeg" || value.ContentType == "image/png") &&
		value.WidthPX > 0 && value.WidthPX <= 65535 && value.HeightPX > 0 && value.HeightPX <= 65535 &&
		value.SizeBytes > 0 && digestPattern.MatchString(value.SHA256) && !value.CapturedAt.IsZero() &&
		(value.ClockQuality == "synchronized" || value.ClockQuality == "unsynchronized") &&
		binding.ValidID(value.PlacementRevision)
}

func validOpaqueKey(value string) bool {
	return len(value) > 0 && len(value) <= 512 && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}

func supports(capabilities CameraCapabilities, input CompletePhotoInput) bool {
	if input.WidthPX > capabilities.MaxWidthPX || input.HeightPX > capabilities.MaxHeightPX {
		return false
	}
	for _, contentType := range capabilities.ContentTypes {
		if contentType == input.ContentType {
			return true
		}
	}
	return false
}

func validCalibration(value Calibration, camera CameraBinding, workspaceID string) bool {
	if !binding.ValidID(value.CalibrationID) || value.Status != "valid" || value.WorkspaceID != workspaceID ||
		(value.Mode != "device_rectified" && value.Mode != "client_rectification_required") ||
		value.ValidFor.DeviceID != camera.DeviceID || value.ValidFor.CameraID != camera.CameraID ||
		value.ValidFor.DeviceConfigRevision != camera.Profile.DeviceConfigRevision ||
		!sameWorkspace(value.Workspace, camera.Profile) || len(value.PixelToWorkspaceMM) != 9 ||
		math.IsNaN(value.MeasuredErrorMM) || math.IsInf(value.MeasuredErrorMM, 0) || value.MeasuredErrorMM < 0 {
		return false
	}
	if value.Mode == "client_rectification_required" && (value.CalibrationAssetID == nil || !validOpaqueKey(*value.CalibrationAssetID)) {
		return false
	}
	for _, number := range value.PixelToWorkspaceMM {
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return false
		}
	}
	m := value.PixelToWorkspaceMM
	determinant := m[0]*(m[4]*m[8]-m[5]*m[7]) - m[1]*(m[3]*m[8]-m[5]*m[6]) + m[2]*(m[3]*m[7]-m[4]*m[6])
	return math.Abs(determinant) > 1e-12
}

func sameWorkspace(workspace Workspace, profile CameraProfile) bool {
	return workspace.WidthMM == profile.WidthMM && workspace.HeightMM == profile.HeightMM &&
		workspace.Origin == profile.Origin && workspace.Axes == profile.Axes
}

func finitePositive(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validText(value string, max int) bool {
	return value != "" && len(value) <= max && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}

func cameraRevision(value CameraBinding) string {
	raw, _ := json.Marshal(struct {
		CameraID     string             `json:"camera_id"`
		DeviceID     string             `json:"device_id"`
		Capabilities CameraCapabilities `json:"capabilities"`
		Profile      CameraProfile      `json:"profile"`
	}{value.CameraID, value.DeviceID, value.Capabilities, value.Profile})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func photoRequestHash(value CompletePhotoInput) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

var (
	ErrRepositoryNotFound  = errors.New("photo repository: not found")
	ErrRepositoryConflict  = errors.New("photo repository: conflict")
	ErrRepositoryForbidden = errors.New("photo repository: forbidden")
)

func mapRepositoryError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrRepositoryNotFound):
		return core.ErrNotFound
	case errors.Is(err, ErrRepositoryConflict):
		return core.ErrConflict
	case errors.Is(err, ErrRepositoryForbidden):
		return core.ErrForbidden
	default:
		return &core.Error{Code: core.CodeUnavailable, Err: fmt.Errorf("photo repository: %w", err)}
	}
}

func mapObjectError(err error) error {
	switch {
	case errors.Is(err, objectstore.ErrNotFound):
		return core.ErrNotFound
	case errors.Is(err, objectstore.ErrInvalidArgument):
		return core.ErrInvalidArgument
	default:
		return core.ErrUnavailable
	}
}
