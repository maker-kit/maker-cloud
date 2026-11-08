package photo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/iot-kit/sdk/cloud-sdk/objectstore"
)

type memoryRepository struct {
	mu      sync.Mutex
	cameras map[string]CameraBinding
	photos  map[string]PhotoImage
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{cameras: map[string]CameraBinding{}, photos: map[string]PhotoImage{}}
}

func (r *memoryRepository) UpsertCamera(_ context.Context, value CameraBinding) (CameraBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.cameras[value.CameraID]; ok && existing.OwnerID != value.OwnerID {
		return CameraBinding{}, ErrRepositoryForbidden
	}
	now := time.Unix(1700000000, 0).UTC()
	if existing, ok := r.cameras[value.CameraID]; ok {
		value.CreatedAt = existing.CreatedAt
	} else {
		value.CreatedAt = now
	}
	value.UpdatedAt = now
	r.cameras[value.CameraID] = value
	return value, nil
}

func (r *memoryRepository) GetCamera(_ context.Context, owner, cameraID string) (CameraBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.cameras[cameraID]
	if !ok || value.OwnerID != owner {
		return CameraBinding{}, ErrRepositoryNotFound
	}
	return value, nil
}

func (r *memoryRepository) GetCameraByID(_ context.Context, cameraID string) (CameraBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.cameras[cameraID]
	if !ok {
		return CameraBinding{}, ErrRepositoryNotFound
	}
	return value, nil
}

func (r *memoryRepository) ListCameras(_ context.Context, owner, deviceID string) ([]CameraBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := []CameraBinding{}
	for _, value := range r.cameras {
		if value.OwnerID == owner && value.DeviceID == deviceID {
			result = append(result, value)
		}
	}
	return result, nil
}

func (r *memoryRepository) CreatePhoto(_ context.Context, value PhotoImage) (PhotoImage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := value.OwnerID + "\x00" + value.CaptureID
	if existing, ok := r.photos[key]; ok {
		if existing.RequestHash != value.RequestHash {
			return PhotoImage{}, ErrRepositoryConflict
		}
		return existing, nil
	}
	for _, existing := range r.photos {
		if existing.ImageID == value.ImageID {
			return PhotoImage{}, ErrRepositoryConflict
		}
	}
	r.photos[key] = value
	return value, nil
}

func (r *memoryRepository) GetPhoto(_ context.Context, owner, captureID string) (PhotoImage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.photos[owner+"\x00"+captureID]
	if !ok {
		return PhotoImage{}, ErrRepositoryNotFound
	}
	return value, nil
}

func (r *memoryRepository) Close() {}

type fakeCloud struct {
	mu         sync.Mutex
	devices    map[string]string
	objects    map[string]string
	registered []string
}

func (c *fakeCloud) RegisterDevice(_ context.Context, owner, deviceID string) (binding.Device, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.devices[deviceID]; exists {
		return binding.Device{}, core.ErrConflict
	}
	c.devices[deviceID] = owner
	c.registered = append(c.registered, deviceID)
	return binding.Device{ID: deviceID, OwnershipRef: owner, Status: binding.StatusActive}, nil
}

func (c *fakeCloud) GetDevice(_ context.Context, owner, deviceID string) (binding.Device, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.devices[deviceID] != owner {
		return binding.Device{}, core.ErrNotFound
	}
	return binding.Device{ID: deviceID, OwnershipRef: owner, Status: binding.StatusActive}, nil
}

func (c *fakeCloud) PresignDownload(_ context.Context, owner, objectKey string, _ time.Duration) (core.PresignedDownload, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.objects[objectKey] != owner {
		return core.PresignedDownload{}, core.ErrNotFound
	}
	return core.PresignedDownload{Method: "GET", URL: "https://short.invalid"}, nil
}

type fakeObjectStore struct {
	objects map[string]objectstore.ObjectInfo
}

func (s *fakeObjectStore) Stat(_ context.Context, key string) (objectstore.ObjectInfo, error) {
	info, ok := s.objects[key]
	if !ok {
		return objectstore.ObjectInfo{}, objectstore.ErrNotFound
	}
	return info, nil
}

func testCamera() CameraBinding {
	return CameraBinding{
		CameraID: "camera-A",
		DeviceID: "A",
		Capabilities: CameraCapabilities{
			CaptureStill: true,
			ContentTypes: []string{"image/jpeg"},
			MaxWidthPX:   1920,
			MaxHeightPX:  1080,
		},
		Profile: CameraProfile{
			WorkspaceID: "bed-main", WidthMM: 500, HeightMM: 300,
			Origin: "device_profile", Axes: "device_profile", DeviceConfigRevision: "config-9",
		},
	}
}

func testPhoto() CompletePhotoInput {
	return CompletePhotoInput{
		CaptureID: "cap-uuid", ImageID: "owners/hash/object", CameraID: "camera-A", DeviceID: "A",
		WorkspaceID: "bed-main", ContentType: "image/jpeg", WidthPX: 1920, HeightPX: 1080,
		SizeBytes:  245760,
		SHA256:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		CapturedAt: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC), ClockQuality: "synchronized",
		Calibration: Calibration{
			CalibrationID: "cal-A-12", Mode: "device_rectified", Status: "valid", WorkspaceID: "bed-main",
			Workspace:          Workspace{WidthMM: 500, HeightMM: 300, Origin: "device_profile", Axes: "device_profile"},
			PixelToWorkspaceMM: []float64{1, 0, 0, 0, 1, 0, 0, 0, 1},
			ValidFor:           CalibrationValidFor{DeviceID: "A", CameraID: "camera-A", DeviceConfigRevision: "config-9"},
			MeasuredErrorMM:    0.4,
		},
		PlacementRevision: "placement-27",
	}
}

func testService() (*Service, *memoryRepository, *fakeCloud, *fakeObjectStore) {
	repo := newMemoryRepository()
	cloud := &fakeCloud{
		devices: map[string]string{"A": "demo-owner"},
		objects: map[string]string{"owners/hash/object": "demo-owner"},
	}
	objects := &fakeObjectStore{objects: map[string]objectstore.ObjectInfo{
		"owners/hash/object": {Size: 245760, ContentType: "image/jpeg"},
	}}
	return NewService(repo, cloud, objects), repo, cloud, objects
}

func TestBindCameraCreatesIndependentDevicePrincipal(t *testing.T) {
	service, _, cloud, _ := testService()
	result, err := service.BindCamera(context.Background(), "demo-owner", testCamera())
	if err != nil {
		t.Fatal(err)
	}
	if len(cloud.registered) != 1 || cloud.registered[0] != "camera-A" {
		t.Fatalf("registered = %v", cloud.registered)
	}
	if result.Provision.MQTTUsername != "device:camera-A" || result.Provision.PublishTopic != "iot/camera-A/up" {
		t.Fatalf("provision = %+v", result.Provision)
	}
	if len(result.BindingRevision) != 64 {
		t.Fatalf("binding revision = %q", result.BindingRevision)
	}
}

func TestBindCameraRejectsCrossOwnerMainDevice(t *testing.T) {
	service, repo, _, _ := testService()
	_, err := service.BindCamera(context.Background(), "other-owner", testCamera())
	if core.CodeOf(err) != core.CodeNotFound || len(repo.cameras) != 0 {
		t.Fatalf("error = %v cameras=%d", err, len(repo.cameras))
	}
}

func TestCompletePhotoRequiresStoredObjectAndWritesReady(t *testing.T) {
	service, repo, _, _ := testService()
	if _, err := service.BindCamera(context.Background(), "demo-owner", testCamera()); err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 11, 8, 12, 1, 0, 0, time.UTC) }
	result, err := service.CompletePhoto(context.Background(), "demo-owner", testPhoto())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "ready" || result.ImageID != "owners/hash/object" || len(repo.photos) != 1 {
		t.Fatalf("result = %+v photos=%d", result, len(repo.photos))
	}
}

func TestCompletePhotoRejectsMissingObject(t *testing.T) {
	service, repo, cloud, _ := testService()
	if _, err := service.BindCamera(context.Background(), "demo-owner", testCamera()); err != nil {
		t.Fatal(err)
	}
	delete(cloud.objects, "owners/hash/object")
	_, err := service.CompletePhoto(context.Background(), "demo-owner", testPhoto())
	if core.CodeOf(err) != core.CodeNotFound || len(repo.photos) != 0 {
		t.Fatalf("error = %v photos=%d", err, len(repo.photos))
	}
}

func TestCompletePhotoRejectsObjectMetadataMismatch(t *testing.T) {
	service, repo, _, objects := testService()
	if _, err := service.BindCamera(context.Background(), "demo-owner", testCamera()); err != nil {
		t.Fatal(err)
	}
	objects.objects["owners/hash/object"] = objectstore.ObjectInfo{Size: 1, ContentType: "image/jpeg"}
	_, err := service.CompletePhoto(context.Background(), "demo-owner", testPhoto())
	if core.CodeOf(err) != core.CodeConflict || len(repo.photos) != 0 {
		t.Fatalf("error = %v photos=%d", err, len(repo.photos))
	}
}

func TestCompletePhotoRejectsMismatchedCalibrationBinding(t *testing.T) {
	service, repo, _, _ := testService()
	if _, err := service.BindCamera(context.Background(), "demo-owner", testCamera()); err != nil {
		t.Fatal(err)
	}
	input := testPhoto()
	input.Calibration.ValidFor.CameraID = "camera-other"
	_, err := service.CompletePhoto(context.Background(), "demo-owner", input)
	if core.CodeOf(err) != core.CodeForbidden || len(repo.photos) != 0 {
		t.Fatalf("error = %v photos=%d", err, len(repo.photos))
	}
}

func TestCompletePhotoIsIdempotentByCaptureID(t *testing.T) {
	service, repo, _, _ := testService()
	if _, err := service.BindCamera(context.Background(), "demo-owner", testCamera()); err != nil {
		t.Fatal(err)
	}
	first, err := service.CompletePhoto(context.Background(), "demo-owner", testPhoto())
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CompletePhoto(context.Background(), "demo-owner", testPhoto())
	if err != nil {
		t.Fatal(err)
	}
	if first.RequestHash != second.RequestHash || len(repo.photos) != 1 {
		t.Fatalf("first=%+v second=%+v", first, second)
	}

	changed := testPhoto()
	changed.SHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	_, err = service.CompletePhoto(context.Background(), "demo-owner", changed)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("changed replay error = %v", err)
	}
}
