package photo

import "time"

type CameraCapabilities struct {
	CaptureStill bool     `json:"capture_still"`
	ContentTypes []string `json:"content_types"`
	MaxWidthPX   int      `json:"max_width_px"`
	MaxHeightPX  int      `json:"max_height_px"`
}

type CameraProfile struct {
	WorkspaceID          string  `json:"workspace_id"`
	WidthMM              float64 `json:"width_mm"`
	HeightMM             float64 `json:"height_mm"`
	Origin               string  `json:"origin"`
	Axes                 string  `json:"axes"`
	DeviceConfigRevision string  `json:"device_config_revision"`
}

type CameraBinding struct {
	CameraID        string             `json:"camera_id"`
	DeviceID        string             `json:"device_id"`
	Status          string             `json:"status"`
	Capabilities    CameraCapabilities `json:"capabilities"`
	Profile         CameraProfile      `json:"profile"`
	BindingRevision string             `json:"binding_revision"`
	Provision       CameraProvision    `json:"provision"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
	OwnerID         string             `json:"-"`
}

type CameraProvision struct {
	PrincipalKind  string `json:"principal_kind"`
	PrincipalID    string `json:"principal_id"`
	MQTTUsername   string `json:"mqtt_username"`
	PublishTopic   string `json:"publish_topic"`
	SubscribeTopic string `json:"subscribe_topic"`
}

type Workspace struct {
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
	Origin   string  `json:"origin"`
	Axes     string  `json:"axes"`
}

type CalibrationValidFor struct {
	DeviceID             string `json:"device_id"`
	CameraID             string `json:"camera_id"`
	DeviceConfigRevision string `json:"device_config_revision"`
}

type Calibration struct {
	CalibrationID      string              `json:"calibration_id"`
	Mode               string              `json:"mode"`
	Status             string              `json:"status"`
	WorkspaceID        string              `json:"workspace_id"`
	Workspace          Workspace           `json:"workspace"`
	PixelToWorkspaceMM []float64           `json:"pixel_to_workspace_mm"`
	CalibrationAssetID *string             `json:"calibration_asset_id"`
	ValidFor           CalibrationValidFor `json:"valid_for"`
	MeasuredErrorMM    float64             `json:"measured_error_mm"`
}

type CompletePhotoInput struct {
	CaptureID         string      `json:"capture_id"`
	ImageID           string      `json:"image_id"`
	CameraID          string      `json:"camera_id"`
	DeviceID          string      `json:"device_id"`
	WorkspaceID       string      `json:"workspace_id"`
	ContentType       string      `json:"content_type"`
	WidthPX           int         `json:"width_px"`
	HeightPX          int         `json:"height_px"`
	SizeBytes         int64       `json:"size_bytes"`
	SHA256            string      `json:"sha256"`
	CapturedAt        time.Time   `json:"captured_at"`
	ClockQuality      string      `json:"clock_quality"`
	Calibration       Calibration `json:"calibration"`
	PlacementRevision string      `json:"placement_revision"`
	Simulated         bool        `json:"simulated"`
}

type PhotoImage struct {
	CompletePhotoInput
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	OwnerID     string    `json:"-"`
	RequestHash string    `json:"-"`
}

func provision(cameraID string) CameraProvision {
	return CameraProvision{
		PrincipalKind:  "device",
		PrincipalID:    cameraID,
		MQTTUsername:   "device:" + cameraID,
		PublishTopic:   "iot/" + cameraID + "/up",
		SubscribeTopic: "iot/" + cameraID + "/down",
	}
}
