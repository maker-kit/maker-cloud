package cam

import (
	"encoding/json"
	"time"
)

const (
	APISchemaVersion = 1
	ArchiveMIME      = "application/vnd.cavo.project+zip"
	MaxArchiveBytes  = int64(512 * 1024 * 1024)
)

type UploadResult struct {
	Archive ArchiveRef `json:"archive"`
}

type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

type ArchiveRef struct {
	ObjectRef string `json:"object_ref"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MIMEType  string `json:"mime_type"`
}

type SourceIdentity struct {
	HeadToken string `json:"head_token"`
	Revision  int64  `json:"revision"`
}

type MachineProfile struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// CamRequest mirrors the approved maker-sdk virtual CAM union. Exactly one of
// panelLayoutId and surfaceBindingId is required. Unknown JSON fields are
// rejected by the transport before the request reaches the core.
type CamRequest struct {
	SchemaVersion    int            `json:"schemaVersion"`
	SourceRevision   int64          `json:"sourceRevision"`
	MachineProfile   MachineProfile `json:"machineProfile"`
	ToleranceMM      float64        `json:"toleranceMm"`
	PanelLayoutID    string         `json:"panelLayoutId,omitempty"`
	SurfaceBindingID string         `json:"surfaceBindingId,omitempty"`
}

type CreateInput struct {
	SchemaVersion  int            `json:"schema_version"`
	IdempotencyKey string         `json:"idempotency_key"`
	Archive        ArchiveRef     `json:"archive"`
	Source         SourceIdentity `json:"source"`
	CAMRequest     CamRequest     `json:"cam_request"`
	SDKVersion     string         `json:"sdk_version"`
}

type Diagnostic struct {
	Severity string         `json:"severity"`
	Code     string         `json:"code"`
	Message  string         `json:"message"`
	Details  map[string]any `json:"details,omitempty"`
}

type WorkerIdentity struct {
	Engine               string `json:"engine"`
	WorkerArtifactSHA256 string `json:"worker_artifact_sha256"`
	SDKPackage           string `json:"sdk_package"`
	SDKPackageVersion    string `json:"sdk_package_version"`
	SDKABIVersion        uint32 `json:"sdk_abi_version"`
	CapabilitiesSHA256   string `json:"capabilities_sha256"`
}

type Artifact struct {
	Kind            string         `json:"kind"`
	MIMEType        string         `json:"mime_type"`
	SHA256          string         `json:"sha256"`
	SizeBytes       int64          `json:"size_bytes"`
	FormatVersion   *int           `json:"format_version,omitempty"`
	PlanHash        string         `json:"plan_hash,omitempty"`
	PhysicalMachine *bool          `json:"physical_machine,omitempty"`
	Validation      string         `json:"validation,omitempty"`
	Download        ArtifactAccess `json:"download"`
}

type ArtifactAccess struct {
	Method string `json:"method"`
	URL    string `json:"url"`
}

type FrozenInput struct {
	Archive              ArchiveRef     `json:"archive"`
	Source               SourceIdentity `json:"source"`
	CAMRequest           CamRequest     `json:"cam_request"`
	SDKVersion           string         `json:"sdk_version"`
	WorkerArtifactSHA256 string         `json:"worker_artifact_sha256"`
}

type ExecutionIdentity struct {
	Requested          CamRequest      `json:"requested"`
	Executed           CamRequest      `json:"executed"`
	FormatVersion      int             `json:"format_version"`
	CheckState         string          `json:"check_state"`
	SurfacePlacement   json.RawMessage `json:"surface_placement,omitempty"`
	JobSHA256          string          `json:"job_sha256,omitempty"`
	JobProfile         *MachineProfile `json:"job_profile,omitempty"`
	JobCoordinateSpace string          `json:"job_coordinate_space,omitempty"`
	JobUnit            string          `json:"job_unit,omitempty"`
}

type Job struct {
	JobID             string             `json:"job_id"`
	Status            Status             `json:"status"`
	InputDigest       string             `json:"input_digest"`
	FrozenInput       FrozenInput        `json:"frozen_input"`
	ImportedSource    *SourceIdentity    `json:"imported_source,omitempty"`
	Execution         *ExecutionIdentity `json:"execution,omitempty"`
	Worker            *WorkerIdentity    `json:"worker,omitempty"`
	Artifacts         []Artifact         `json:"artifacts,omitempty"`
	Diagnostics       []Diagnostic       `json:"diagnostics,omitempty"`
	CancellationAsked bool               `json:"cancellation_requested,omitempty"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
	StartedAt         *time.Time         `json:"started_at,omitempty"`
	FinishedAt        *time.Time         `json:"finished_at,omitempty"`
	Stale             *bool              `json:"stale,omitempty"`
}

type CreateResult struct {
	Job      Job  `json:"job"`
	Reused   bool `json:"reused"`
	CacheHit bool `json:"cache_hit"`
}

type WorkerRequest struct {
	SchemaVersion   int                 `json:"schemaVersion"`
	TaskRoot        string              `json:"taskRoot"`
	Archive         string              `json:"archive"`
	ArchiveSHA256   string              `json:"archiveSha256"`
	Source          WorkerSourceRequest `json:"source"`
	CAMRequest      CamRequest          `json:"camRequest"`
	OutputDirectory string              `json:"outputDirectory"`
	CancelFile      string              `json:"cancelFile,omitempty"`
}

type WorkerSourceRequest struct {
	ExpectedHeadToken    string `json:"expectedHeadToken"`
	ClaimedSavedRevision int64  `json:"claimedSavedRevision"`
}

type ManifestArtifact struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	MIMEType string `json:"mime"`
}

type WorkerSDKManifest struct {
	Package            string `json:"package"`
	PackageVersion     string `json:"packageVersion"`
	ABIVersion         uint32 `json:"abiVersion"`
	CapabilitiesSHA256 string `json:"capabilitiesSha256"`
}

type WorkerSourceManifest struct {
	ArchiveSHA256        string `json:"archiveSha256"`
	ArchiveSize          int64  `json:"archiveSize"`
	ExpectedHeadToken    string `json:"expectedHeadToken"`
	ImportedHeadToken    string `json:"importedHeadToken"`
	HeadTokenVerified    bool   `json:"headTokenVerified"`
	ClaimedSavedRevision int64  `json:"claimedSavedRevision"`
	SDKSourceRevision    int64  `json:"sdkSourceRevision"`
	FormatVersion        int    `json:"formatVersion"`
	CheckState           string `json:"checkState"`
}

type WorkerTerminal struct {
	SchemaVersion      int             `json:"schemaVersion"`
	State              string          `json:"state"`
	Stale              bool            `json:"stale"`
	SourceRevision     int64           `json:"sourceRevision"`
	PlanHash           string          `json:"planHash"`
	PhysicalMachine    bool            `json:"physicalMachine"`
	Validation         string          `json:"validation"`
	PreviewBytes       int64           `json:"previewBytes"`
	JobBytes           int64           `json:"jobBytes"`
	JobMIME            string          `json:"jobMime"`
	JobExtension       string          `json:"jobExtension"`
	PanelLayoutID      string          `json:"panelLayoutId,omitempty"`
	SurfaceBindingID   string          `json:"surfaceBindingId,omitempty"`
	JobSHA256          string          `json:"jobSha256,omitempty"`
	JobProfile         *MachineProfile `json:"jobProfile,omitempty"`
	JobCoordinateSpace string          `json:"jobCoordinateSpace,omitempty"`
	JobUnit            string          `json:"jobUnit,omitempty"`
}

type WorkerCAMManifest struct {
	Requested        CamRequest        `json:"requested"`
	Executed         CamRequest        `json:"executed"`
	Terminal         WorkerTerminal    `json:"terminal"`
	PlanHash         string            `json:"planHash"`
	PhysicalMachine  bool              `json:"physicalMachine"`
	Validation       string            `json:"validation"`
	SurfacePlacement json.RawMessage   `json:"surfacePlacement,omitempty"`
	Plan             ManifestArtifact  `json:"plan"`
	Preview          ManifestArtifact  `json:"preview"`
	Job              *ManifestArtifact `json:"job,omitempty"`
}

type WorkerManifest struct {
	SchemaVersion int                  `json:"schemaVersion"`
	State         string               `json:"state"`
	SDK           WorkerSDKManifest    `json:"sdk"`
	Source        WorkerSourceManifest `json:"source"`
	CAM           WorkerCAMManifest    `json:"cam"`
	Diagnostics   []map[string]any     `json:"diagnostics"`
}
