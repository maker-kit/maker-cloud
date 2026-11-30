package cam

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	objectRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	keyPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	shaPattern       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	rawSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Config struct {
	ObjectRoot           string
	StateRoot            string
	WorkerArtifactSHA256 string
	Runner               Runner
	Now                  func() time.Time
}

type Service struct {
	mu                   sync.Mutex
	objectRoot           string
	store                *fileStore
	runner               Runner
	workerArtifactSHA256 string
	now                  func() time.Time
	jobs                 map[string]*jobRecord
	idempotency          map[string]string
	active               map[string]string
	succeeded            map[string]string
	running              map[string]context.CancelFunc
	queue                chan string
	startOnce            sync.Once
	started              bool
}

func NewService(cfg Config) (*Service, error) {
	if cfg.Runner == nil {
		return nil, fmt.Errorf("%w: runner is required", ErrInvalidArgument)
	}
	if !shaPattern.MatchString(cfg.WorkerArtifactSHA256) {
		return nil, fmt.Errorf("%w: trusted worker artifact SHA-256 is required", ErrInvalidArgument)
	}
	objectRoot, err := filepath.Abs(cfg.ObjectRoot)
	if err != nil || strings.TrimSpace(cfg.ObjectRoot) == "" {
		return nil, fmt.Errorf("%w: object root is required", ErrInvalidArgument)
	}
	if err := os.MkdirAll(objectRoot, 0o700); err != nil {
		return nil, err
	}
	stateRoot, err := filepath.Abs(cfg.StateRoot)
	if err != nil || strings.TrimSpace(cfg.StateRoot) == "" {
		return nil, fmt.Errorf("%w: state root is required", ErrInvalidArgument)
	}
	store, err := newFileStore(stateRoot)
	if err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	s := &Service{
		objectRoot: objectRoot, store: store, runner: cfg.Runner, now: now,
		workerArtifactSHA256: cfg.WorkerArtifactSHA256,
		jobs:                 make(map[string]*jobRecord), idempotency: make(map[string]string),
		active: make(map[string]string), succeeded: make(map[string]string),
		running: make(map[string]context.CancelFunc), queue: make(chan string, 1024),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) load() error {
	records, err := s.store.load()
	if err != nil {
		return err
	}
	for _, record := range records {
		// Legacy records have no verified owner. Do not expose, index or resume them.
		if record.OwnerID == "" {
			continue
		}
		if record.Status == StatusRunning {
			now := newTimeJSON(s.now().UnixNano())
			record.Status = StatusFailed
			record.UpdatedAt = now
			record.FinishedAt = &now
			record.Diagnostics = append(record.Diagnostics, Diagnostic{Severity: "error", Code: "service_restarted", Message: "worker process ended before publishing a final manifest"})
			if err := s.store.save(record); err != nil {
				return err
			}
		}
		s.jobs[record.JobID] = record
		s.idempotency[ownerKey(record.OwnerID, record.IdempotencyKey)] = record.JobID
		for _, key := range record.IdempotencyAliases {
			s.idempotency[ownerKey(record.OwnerID, key)] = record.JobID
		}
		s.index(record)
	}
	return nil
}

func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		s.mu.Lock()
		s.started = true
		var queued []string
		for _, record := range s.jobs {
			if record.Status == StatusQueued {
				queued = append(queued, record.JobID)
			}
		}
		s.mu.Unlock()
		go s.worker(ctx)
		for _, jobID := range queued {
			s.queue <- jobID
		}
	})
}

func (s *Service) Create(ctx context.Context, input CreateInput) (CreateResult, error) {
	owner := ownerFromContext(ctx)
	if owner == "" {
		return CreateResult{}, ErrUnauthenticated
	}
	if err := validateCreateInput(input); err != nil {
		return CreateResult{}, err
	}
	digest, err := inputDigest(input, s.workerArtifactSHA256)
	if err != nil {
		return CreateResult{}, err
	}
	jobID, err := newJobID()
	if err != nil {
		return CreateResult{}, err
	}
	jobDir := s.store.jobDir(jobID)
	archivePath := filepath.Join(jobDir, "input", "source.cavo")
	if err := s.freezeArchive(owner, input.Archive, archivePath); err != nil {
		_ = os.RemoveAll(jobDir)
		return CreateResult{}, err
	}

	s.mu.Lock()
	idempotencyKey, cacheKey := ownerKey(owner, input.IdempotencyKey), ownerKey(owner, digest)
	if existingID, ok := s.idempotency[idempotencyKey]; ok {
		existing := s.jobs[existingID]
		if existing.InputDigest != digest {
			s.mu.Unlock()
			_ = os.RemoveAll(jobDir)
			return CreateResult{}, ErrIdempotencyConflict
		}
		result := CreateResult{Job: s.view(existing, nil), Reused: true, CacheHit: existing.Status == StatusSucceeded}
		s.mu.Unlock()
		_ = os.RemoveAll(jobDir)
		return result, nil
	}
	if existingID, ok := s.active[cacheKey]; ok {
		existing := s.jobs[existingID]
		s.idempotency[idempotencyKey] = existingID
		existing.IdempotencyAliases = append(existing.IdempotencyAliases, input.IdempotencyKey)
		_ = s.store.save(existing)
		result := CreateResult{Job: s.view(existing, nil), Reused: true}
		s.mu.Unlock()
		_ = os.RemoveAll(jobDir)
		return result, nil
	}
	if existingID, ok := s.succeeded[cacheKey]; ok {
		existing := s.jobs[existingID]
		s.idempotency[idempotencyKey] = existingID
		existing.IdempotencyAliases = append(existing.IdempotencyAliases, input.IdempotencyKey)
		_ = s.store.save(existing)
		result := CreateResult{Job: s.view(existing, nil), Reused: true, CacheHit: true}
		s.mu.Unlock()
		_ = os.RemoveAll(jobDir)
		return result, nil
	}
	now := newTimeJSON(s.now().UnixNano())
	record := &jobRecord{
		OwnerID: owner,
		JobID:   jobID, IdempotencyKey: input.IdempotencyKey, Status: StatusQueued, InputDigest: digest,
		FrozenInput: FrozenInput{
			Archive: input.Archive, Source: input.Source, CAMRequest: input.CAMRequest, SDKVersion: input.SDKVersion,
			WorkerArtifactSHA256: s.workerArtifactSHA256,
		},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.save(record); err != nil {
		s.mu.Unlock()
		_ = os.RemoveAll(jobDir)
		return CreateResult{}, err
	}
	s.jobs[jobID] = record
	s.idempotency[idempotencyKey] = jobID
	s.active[cacheKey] = jobID
	result := CreateResult{Job: s.view(record, nil)}
	started := s.started
	s.mu.Unlock()
	if started {
		s.queue <- jobID
	}
	return result, nil
}

// UploadArchive stores bytes under a server-generated opaque reference.
// Callers never choose a filesystem path or object reference.
func (s *Service) UploadArchive(ctx context.Context, source io.Reader) (UploadResult, error) {
	owner := ownerFromContext(ctx)
	if owner == "" {
		return UploadResult{}, ErrUnauthenticated
	}
	if source == nil {
		return UploadResult{}, ErrInvalidArgument
	}
	objectRoot := s.ownerObjectRoot(owner)
	if err := os.MkdirAll(objectRoot, 0o700); err != nil {
		return UploadResult{}, err
	}
	tmp, err := os.CreateTemp(objectRoot, ".upload-*.cavo")
	if err != nil {
		return UploadResult{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return UploadResult{}, err
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(&contextReader{ctx: ctx, source: source}, MaxArchiveBytes+1))
	if written <= MaxArchiveBytes && copyErr == nil {
		copyErr = tmp.Sync()
	}
	if closeErr := tmp.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if written > MaxArchiveBytes {
		return UploadResult{}, ErrArchiveTooLarge
	}
	if copyErr != nil {
		return UploadResult{}, copyErr
	}
	if written == 0 {
		return UploadResult{}, ErrInvalidArgument
	}
	for attempts := 0; attempts < 8; attempts++ {
		objectRef, err := newOpaqueID("camobj_")
		if err != nil {
			return UploadResult{}, err
		}
		if err := os.Link(tmpName, filepath.Join(objectRoot, objectRef+".cavo")); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return UploadResult{}, err
		}
		return UploadResult{Archive: ArchiveRef{
			ObjectRef: objectRef, SHA256: "sha256:" + hex.EncodeToString(hash.Sum(nil)),
			SizeBytes: written, MIMEType: ArchiveMIME,
		}}, nil
	}
	return UploadResult{}, errors.New("cam: could not allocate archive reference")
}

func (s *Service) Get(ctx context.Context, jobID string, current *SourceIdentity) (Job, error) {
	owner := ownerFromContext(ctx)
	if owner == "" {
		return Job{}, ErrUnauthenticated
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.jobs[jobID]
	if !ok || record.OwnerID != owner {
		return Job{}, ErrJobNotFound
	}
	return s.view(record, current), nil
}

func (s *Service) Cancel(ctx context.Context, jobID string) (Job, error) {
	owner := ownerFromContext(ctx)
	if owner == "" {
		return Job{}, ErrUnauthenticated
	}
	s.mu.Lock()
	record, ok := s.jobs[jobID]
	if !ok || record.OwnerID != owner {
		s.mu.Unlock()
		return Job{}, ErrJobNotFound
	}
	if record.Status != StatusQueued && record.Status != StatusRunning {
		s.mu.Unlock()
		return Job{}, ErrJobNotCancellable
	}
	record.CancellationAsked = true
	record.UpdatedAt = newTimeJSON(s.now().UnixNano())
	if record.Status == StatusQueued {
		now := newTimeJSON(s.now().UnixNano())
		record.Status = StatusCancelled
		record.FinishedAt = &now
		delete(s.active, ownerKey(record.OwnerID, record.InputDigest))
		_ = s.store.save(record)
		result := s.view(record, nil)
		s.mu.Unlock()
		s.cleanupUnpublished(jobID)
		return result, nil
	}
	cancel := s.running[jobID]
	_ = s.store.save(record)
	result := s.view(record, nil)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return result, nil
}

func (s *Service) ArtifactPath(ctx context.Context, jobID, kind string) (Artifact, string, error) {
	owner := ownerFromContext(ctx)
	if owner == "" {
		return Artifact{}, "", ErrUnauthenticated
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.jobs[jobID]
	if !ok || record.OwnerID != owner {
		return Artifact{}, "", ErrJobNotFound
	}
	if record.Status != StatusSucceeded {
		return Artifact{}, "", ErrArtifactNotFound
	}
	for _, artifact := range record.Artifacts {
		if artifact.Kind == kind {
			return s.publicArtifact(record.JobID, artifact), filepath.Join(s.store.jobDir(jobID), "artifacts", artifact.FileName), nil
		}
	}
	return Artifact{}, "", ErrArtifactNotFound
}

func (s *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case jobID := <-s.queue:
			s.runJob(ctx, jobID)
		}
	}
}

func (s *Service) runJob(parent context.Context, jobID string) {
	s.mu.Lock()
	record, ok := s.jobs[jobID]
	if !ok || record.Status != StatusQueued {
		s.mu.Unlock()
		return
	}
	now := newTimeJSON(s.now().UnixNano())
	record.Status = StatusRunning
	record.StartedAt = &now
	record.UpdatedAt = now
	ctx, cancel := context.WithCancel(parent)
	s.running[jobID] = cancel
	_ = s.store.save(record)
	request := s.workerRequest(record)
	frozen := record.FrozenInput
	s.mu.Unlock()

	workDir := filepath.Join(s.store.jobDir(jobID), "work")
	_ = os.RemoveAll(workDir)
	if err := os.MkdirAll(filepath.Join(workDir, "input"), 0o700); err != nil {
		s.finishFailed(jobID, nil, err)
		return
	}
	if err := copyFile(filepath.Join(s.store.jobDir(jobID), "input", "source.cavo"), filepath.Join(workDir, request.Archive)); err != nil {
		s.finishFailed(jobID, nil, err)
		return
	}
	manifest, progress, err := s.runner.Run(ctx, request, filepath.Join(workDir, "worker-request.json"))
	wasCancelled := ctx.Err() != nil || isContextCancellation(err)
	cancel()
	if wasCancelled {
		s.finishCancelled(jobID, progress)
		return
	}
	if err != nil {
		s.finishFailed(jobID, progress, err)
		return
	}
	manifestDiagnostics := diagnosticsFromManifest(manifest.Diagnostics)
	artifacts, importedSource, execution, workerIdentity, err := validateManifest(request, frozen, manifest)
	if err != nil {
		s.finishFailed(jobID, append(progress, manifestDiagnostics...), err)
		return
	}
	workerOutputDir := filepath.Join(request.TaskRoot, request.OutputDirectory)
	artifactDir := filepath.Join(s.store.jobDir(jobID), "artifacts")
	_ = os.RemoveAll(artifactDir)
	if err := os.Rename(workerOutputDir, artifactDir); err != nil {
		s.finishFailed(jobID, progress, err)
		return
	}
	_ = os.RemoveAll(workDir)

	s.mu.Lock()
	record = s.jobs[jobID]
	if record.CancellationAsked {
		s.mu.Unlock()
		_ = os.RemoveAll(artifactDir)
		s.finishCancelled(jobID, progress)
		return
	}
	now = newTimeJSON(s.now().UnixNano())
	record.Status = StatusSucceeded
	record.ImportedSource = &importedSource
	record.Execution = &execution
	record.Worker = &workerIdentity
	record.Artifacts = artifacts
	record.Diagnostics = append(progress, manifestDiagnostics...)
	record.UpdatedAt = now
	record.FinishedAt = &now
	delete(s.running, jobID)
	delete(s.active, ownerKey(record.OwnerID, record.InputDigest))
	s.succeeded[ownerKey(record.OwnerID, record.InputDigest)] = jobID
	_ = s.store.save(record)
	s.mu.Unlock()
}

func (s *Service) finishFailed(jobID string, diagnostics []Diagnostic, err error) {
	s.cleanupUnpublished(jobID)
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.jobs[jobID]
	now := newTimeJSON(s.now().UnixNano())
	record.Status = StatusFailed
	record.Diagnostics = append(diagnostics, Diagnostic{Severity: "error", Code: errorCode(err), Message: err.Error()})
	record.UpdatedAt = now
	record.FinishedAt = &now
	delete(s.running, jobID)
	delete(s.active, ownerKey(record.OwnerID, record.InputDigest))
	_ = s.store.save(record)
}

func (s *Service) finishCancelled(jobID string, diagnostics []Diagnostic) {
	s.cleanupUnpublished(jobID)
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.jobs[jobID]
	now := newTimeJSON(s.now().UnixNano())
	record.Status = StatusCancelled
	record.CancellationAsked = true
	record.Diagnostics = append(diagnostics, Diagnostic{Severity: "info", Code: "cancelled", Message: "job cancelled before artifact publication"})
	record.UpdatedAt = now
	record.FinishedAt = &now
	delete(s.running, jobID)
	delete(s.active, ownerKey(record.OwnerID, record.InputDigest))
	_ = s.store.save(record)
}

func (s *Service) cleanupUnpublished(jobID string) {
	_ = os.RemoveAll(filepath.Join(s.store.jobDir(jobID), "work"))
	_ = os.RemoveAll(filepath.Join(s.store.jobDir(jobID), "artifacts"))
}

func (s *Service) workerRequest(record *jobRecord) WorkerRequest {
	workDir := filepath.Join(s.store.jobDir(record.JobID), "work")
	return WorkerRequest{
		SchemaVersion: 1,
		TaskRoot:      workDir,
		Archive:       filepath.Join("input", "project.cavo"),
		ArchiveSHA256: strings.TrimPrefix(record.FrozenInput.Archive.SHA256, "sha256:"),
		Source: WorkerSourceRequest{
			ExpectedHeadToken: record.FrozenInput.Source.HeadToken, ClaimedSavedRevision: record.FrozenInput.Source.Revision,
		},
		CAMRequest: record.FrozenInput.CAMRequest, OutputDirectory: "output", CancelFile: "cancel",
	}
}

func (s *Service) freezeArchive(owner string, ref ArchiveRef, destination string) error {
	source := filepath.Join(s.ownerObjectRoot(owner), ref.ObjectRef+".cavo")
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return ErrObjectNotFound
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return ErrObjectNotFound
	}
	if info.Size() != ref.SizeBytes {
		return ErrArchiveMismatch
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".archive-*.cavo")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(in, MaxArchiveBytes+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if written != ref.SizeBytes || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != ref.SHA256 {
		return ErrArchiveMismatch
	}
	return os.Rename(tmpName, destination)
}

func validateCreateInput(input CreateInput) error {
	if input.SchemaVersion != APISchemaVersion || !keyPattern.MatchString(input.IdempotencyKey) ||
		!objectRefPattern.MatchString(input.Archive.ObjectRef) || !shaPattern.MatchString(input.Archive.SHA256) ||
		input.Archive.SizeBytes <= 0 || input.Archive.SizeBytes > MaxArchiveBytes || input.Archive.MIMEType != ArchiveMIME ||
		!shaPattern.MatchString(input.Source.HeadToken) || input.Source.Revision <= 0 ||
		len(input.SDKVersion) == 0 || len(input.SDKVersion) > 128 {
		return ErrInvalidArgument
	}
	request := input.CAMRequest
	panel := strings.TrimSpace(request.PanelLayoutID)
	surface := strings.TrimSpace(request.SurfaceBindingID)
	if request.SchemaVersion != 1 || request.SourceRevision != input.Source.Revision ||
		request.MachineProfile.ID != "cavo-virtual-c-v1" || request.MachineProfile.Version != "1" ||
		request.ToleranceMM <= 0 || request.ToleranceMM > 1 || (panel == "") == (surface == "") ||
		panel != request.PanelLayoutID || surface != request.SurfaceBindingID || len(panel) > 128 || len(surface) > 128 {
		return ErrInvalidArgument
	}
	return nil
}

func inputDigest(input CreateInput, workerArtifactSHA256 string) (string, error) {
	canonical := struct {
		Archive              ArchiveRef     `json:"archive"`
		Source               SourceIdentity `json:"source"`
		CAMRequest           CamRequest     `json:"cam_request"`
		SDKVersion           string         `json:"sdk_version"`
		WorkerArtifactSHA256 string         `json:"worker_artifact_sha256"`
	}{input.Archive, input.Source, input.CAMRequest, input.SDKVersion, workerArtifactSHA256}
	data, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func validateManifest(request WorkerRequest, frozen FrozenInput, manifest WorkerManifest) ([]artifactRecord, SourceIdentity, ExecutionIdentity, WorkerIdentity, error) {
	zeroSource := SourceIdentity{}
	zeroExecution := ExecutionIdentity{}
	zeroWorker := WorkerIdentity{}
	expectedExecuted := request.CAMRequest
	expectedExecuted.SourceRevision = manifest.Source.SDKSourceRevision
	if manifest.SchemaVersion != 1 || manifest.State != "succeeded" ||
		manifest.SDK.Package != "maker-sdk" || manifest.SDK.PackageVersion != frozen.SDKVersion ||
		manifest.SDK.ABIVersion == 0 || !rawSHA256Pattern.MatchString(manifest.SDK.CapabilitiesSHA256) ||
		manifest.Source.ArchiveSHA256 != request.ArchiveSHA256 || manifest.Source.ArchiveSize != frozen.Archive.SizeBytes ||
		manifest.Source.ExpectedHeadToken != request.Source.ExpectedHeadToken ||
		manifest.Source.ImportedHeadToken != request.Source.ExpectedHeadToken || !manifest.Source.HeadTokenVerified ||
		manifest.Source.ClaimedSavedRevision != request.Source.ClaimedSavedRevision ||
		manifest.Source.SDKSourceRevision <= 0 || (manifest.Source.FormatVersion != 3 && manifest.Source.FormatVersion != 4) ||
		manifest.Source.CheckState != "unchanged" ||
		manifest.CAM.Requested != request.CAMRequest || manifest.CAM.Executed != expectedExecuted ||
		manifest.CAM.Terminal.SchemaVersion != 1 || manifest.CAM.Terminal.State != "succeeded" || manifest.CAM.Terminal.Stale ||
		manifest.CAM.Terminal.SourceRevision != manifest.Source.SDKSourceRevision ||
		manifest.CAM.Terminal.PlanHash != manifest.CAM.PlanHash || manifest.CAM.Terminal.PhysicalMachine ||
		manifest.CAM.Terminal.Validation != "virtual-runtime-only" ||
		!shaPattern.MatchString(manifest.CAM.PlanHash) || manifest.CAM.PhysicalMachine ||
		manifest.CAM.Validation != "virtual-runtime-only" {
		return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
	}
	isSurface := request.CAMRequest.SurfaceBindingID != ""
	if isSurface {
		if manifest.CAM.Terminal.SurfaceBindingID != request.CAMRequest.SurfaceBindingID ||
			manifest.CAM.Terminal.PanelLayoutID != "" || !rawSHA256Pattern.MatchString(manifest.CAM.Terminal.JobSHA256) ||
			manifest.CAM.Terminal.JobProfile == nil || *manifest.CAM.Terminal.JobProfile != request.CAMRequest.MachineProfile ||
			manifest.CAM.Terminal.JobCoordinateSpace != "surface-local" || manifest.CAM.Terminal.JobUnit != "mm" ||
			!validSurfacePlacement(manifest.CAM.SurfacePlacement) {
			return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
		}
	} else if manifest.CAM.Terminal.PanelLayoutID != request.CAMRequest.PanelLayoutID ||
		manifest.CAM.Terminal.SurfaceBindingID != "" || manifest.CAM.Terminal.JobSHA256 != "" ||
		manifest.CAM.Terminal.JobProfile != nil || manifest.CAM.Terminal.JobCoordinateSpace != "" ||
		manifest.CAM.Terminal.JobUnit != "" || len(manifest.CAM.SurfacePlacement) != 0 {
		return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
	}

	outputRoot := filepath.Join(request.TaskRoot, request.OutputDirectory)
	validateArtifact := func(kind string, artifact ManifestArtifact, expectedPath, expectedMIME string, formatVersion *int) (artifactRecord, error) {
		clean := filepath.Clean(artifact.Path)
		if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) ||
			clean != expectedPath || artifact.MIMEType != expectedMIME || !rawSHA256Pattern.MatchString(artifact.SHA256) || artifact.Size <= 0 {
			return artifactRecord{}, ErrWorkerContract
		}
		path := filepath.Join(outputRoot, clean)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() != artifact.Size {
			return artifactRecord{}, ErrWorkerContract
		}
		actual, err := fileSHA256(path)
		if err != nil || strings.TrimPrefix(actual, "sha256:") != artifact.SHA256 {
			return artifactRecord{}, ErrWorkerContract
		}
		physical := false
		return artifactRecord{
			Kind: kind, FileName: clean, MIMEType: artifact.MIMEType, SHA256: "sha256:" + artifact.SHA256,
			SizeBytes: artifact.Size, FormatVersion: formatVersion, PlanHash: manifest.CAM.PlanHash,
			PhysicalMachine: &physical, Validation: manifest.CAM.Validation,
		}, nil
	}

	planVersion := 3
	if isSurface {
		planVersion = 2
	}
	plan, err := validateArtifact("plan", manifest.CAM.Plan, "plan.json", "application/json", &planVersion)
	if err != nil {
		return nil, zeroSource, zeroExecution, zeroWorker, err
	}
	var planHeader struct {
		SchemaVersion   int    `json:"schemaVersion"`
		SourceRevision  int64  `json:"sourceRevision"`
		PlanHash        string `json:"planHash"`
		PhysicalMachine bool   `json:"physicalMachine"`
		Validation      string `json:"validation"`
		CoordinateSpace string `json:"coordinateSpace"`
		Unit            string `json:"unit"`
		PanelLayoutID   string `json:"panelLayoutId"`
		SurfaceBinding  struct {
			ID string `json:"id"`
		} `json:"surfaceBinding"`
		SurfacePlacement json.RawMessage `json:"surfacePlacement"`
	}
	planBytes, err := os.ReadFile(filepath.Join(outputRoot, plan.FileName))
	if err != nil || json.Unmarshal(planBytes, &planHeader) != nil || planHeader.SchemaVersion != planVersion ||
		planHeader.SourceRevision != manifest.Source.SDKSourceRevision || planHeader.PlanHash != manifest.CAM.PlanHash ||
		planHeader.PhysicalMachine || planHeader.Validation != "virtual-runtime-only" || planHeader.Unit != "mm" {
		return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
	}
	if isSurface {
		if planHeader.CoordinateSpace != "surface-local" || planHeader.PanelLayoutID != "" ||
			planHeader.SurfaceBinding.ID != request.CAMRequest.SurfaceBindingID ||
			!equalJSON(planHeader.SurfacePlacement, manifest.CAM.SurfacePlacement) {
			return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
		}
	} else if planHeader.CoordinateSpace != "sheet-layout" ||
		planHeader.PanelLayoutID != request.CAMRequest.PanelLayoutID || planHeader.SurfaceBinding.ID != "" ||
		len(planHeader.SurfacePlacement) != 0 {
		return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
	}
	previewVersion := 1
	preview, err := validateArtifact("preview", manifest.CAM.Preview, "preview.cbor-seq", "application/vnd.cavo.preview+cbor-seq;version=1", &previewVersion)
	if err != nil {
		return nil, zeroSource, zeroExecution, zeroWorker, err
	}
	if manifest.CAM.Terminal.PreviewBytes != preview.SizeBytes {
		return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
	}
	artifacts := []artifactRecord{plan, preview}
	if manifest.CAM.Job != nil {
		job, err := validateArtifact("job", *manifest.CAM.Job, "job.gcode", "text/x-gcode", nil)
		if err != nil {
			return nil, zeroSource, zeroExecution, zeroWorker, err
		}
		if manifest.CAM.Terminal.JobBytes != job.SizeBytes || manifest.CAM.Terminal.JobMIME != "text/x-gcode" ||
			manifest.CAM.Terminal.JobExtension != ".gcode" {
			return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
		}
		if isSurface && manifest.CAM.Terminal.JobSHA256 != strings.TrimPrefix(job.SHA256, "sha256:") {
			return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
		}
		artifacts = append(artifacts, job)
	} else if manifest.CAM.Terminal.JobBytes != 0 || manifest.CAM.Terminal.JobMIME != "" || manifest.CAM.Terminal.JobExtension != "" || isSurface {
		return nil, zeroSource, zeroExecution, zeroWorker, ErrWorkerContract
	}
	imported := SourceIdentity{HeadToken: manifest.Source.ImportedHeadToken, Revision: manifest.Source.SDKSourceRevision}
	execution := ExecutionIdentity{
		Requested: manifest.CAM.Requested, Executed: manifest.CAM.Executed,
		FormatVersion: manifest.Source.FormatVersion, CheckState: manifest.Source.CheckState,
	}
	if isSurface {
		execution.SurfacePlacement = append(json.RawMessage(nil), manifest.CAM.SurfacePlacement...)
		execution.JobSHA256 = "sha256:" + manifest.CAM.Terminal.JobSHA256
		profile := *manifest.CAM.Terminal.JobProfile
		execution.JobProfile = &profile
		execution.JobCoordinateSpace = manifest.CAM.Terminal.JobCoordinateSpace
		execution.JobUnit = manifest.CAM.Terminal.JobUnit
	}
	worker := WorkerIdentity{
		Engine: "maker-sdk-cloud-cam-worker", WorkerArtifactSHA256: frozen.WorkerArtifactSHA256,
		SDKPackage: manifest.SDK.Package, SDKPackageVersion: manifest.SDK.PackageVersion,
		SDKABIVersion: manifest.SDK.ABIVersion, CapabilitiesSHA256: "sha256:" + manifest.SDK.CapabilitiesSHA256,
	}
	return artifacts, imported, execution, worker, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func newJobID() (string, error) {
	return newOpaqueID("cam_")
}

func newOpaqueID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r *contextReader) Read(buffer []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
		return r.source.Read(buffer)
	}
}

func (s *Service) view(record *jobRecord, current *SourceIdentity) Job {
	job := Job{
		JobID: record.JobID, Status: record.Status, InputDigest: record.InputDigest, FrozenInput: record.FrozenInput,
		ImportedSource: cloneSource(record.ImportedSource), Worker: cloneWorker(record.Worker),
		Execution:   cloneExecution(record.Execution),
		Diagnostics: append([]Diagnostic(nil), record.Diagnostics...), CancellationAsked: record.CancellationAsked,
		CreatedAt: time.Unix(0, record.CreatedAt.Value).UTC(), UpdatedAt: time.Unix(0, record.UpdatedAt.Value).UTC(),
	}
	if record.StartedAt != nil {
		value := time.Unix(0, record.StartedAt.Value).UTC()
		job.StartedAt = &value
	}
	if record.FinishedAt != nil {
		value := time.Unix(0, record.FinishedAt.Value).UTC()
		job.FinishedAt = &value
	}
	for _, artifact := range record.Artifacts {
		job.Artifacts = append(job.Artifacts, s.publicArtifact(record.JobID, artifact))
	}
	if current != nil {
		stale := *current != record.FrozenInput.Source
		job.Stale = &stale
	}
	return job
}

func (s *Service) publicArtifact(jobID string, record artifactRecord) Artifact {
	return Artifact{
		Kind: record.Kind, MIMEType: record.MIMEType, SHA256: record.SHA256, SizeBytes: record.SizeBytes,
		FormatVersion: record.FormatVersion, PlanHash: record.PlanHash, PhysicalMachine: record.PhysicalMachine,
		Validation: record.Validation,
		Download:   ArtifactAccess{Method: "GET", URL: "/v1/cam/jobs/" + jobID + "/artifacts/" + record.Kind},
	}
}

func (s *Service) index(record *jobRecord) {
	switch record.Status {
	case StatusQueued, StatusRunning:
		s.active[ownerKey(record.OwnerID, record.InputDigest)] = record.JobID
	case StatusSucceeded:
		s.succeeded[ownerKey(record.OwnerID, record.InputDigest)] = record.JobID
	}
}

func cloneSource(value *SourceIdentity) *SourceIdentity {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneWorker(value *WorkerIdentity) *WorkerIdentity {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneExecution(value *ExecutionIdentity) *ExecutionIdentity {
	if value == nil {
		return nil
	}
	copy := *value
	copy.SurfacePlacement = append(json.RawMessage(nil), value.SurfacePlacement...)
	if value.JobProfile != nil {
		profile := *value.JobProfile
		copy.JobProfile = &profile
	}
	return &copy
}

func equalJSON(left, right json.RawMessage) bool {
	if len(left) == 0 || len(right) == 0 {
		return len(left) == len(right)
	}
	var leftValue, rightValue any
	if json.Unmarshal(left, &leftValue) != nil || json.Unmarshal(right, &rightValue) != nil {
		return false
	}
	return reflect.DeepEqual(leftValue, rightValue)
}

type surfacePlacementContract struct {
	SchemaVersion      int    `json:"schemaVersion"`
	CoordinateSpace    string `json:"coordinateSpace"`
	Unit               string `json:"unit"`
	TargetDefinitionID string `json:"targetDefinitionId"`
	Origin             struct {
		Kind string    `json:"kind"`
		UVMM []float64 `json:"uvMm"`
	} `json:"origin"`
	Axes struct {
		UInDefinition       []float64 `json:"uInDefinition"`
		VInDefinition       []float64 `json:"vInDefinition"`
		OutwardInDefinition []float64 `json:"outwardInDefinition"`
	} `json:"axes"`
	Instances []struct {
		NodeID            string    `json:"nodeId"`
		DefinitionToWorld []float64 `json:"definitionToWorld"`
		Mirrored          bool      `json:"mirrored"`
	} `json:"instances"`
	SheetLayout *struct {
		Mapping              string    `json:"mapping"`
		LayoutID             string    `json:"layoutId"`
		GeneratorID          string    `json:"generatorId"`
		GeneratorVersion     string    `json:"generatorVersion"`
		PartID               string    `json:"partId"`
		LayoutObjectID       string    `json:"layoutObjectId"`
		SheetBoundsMM        bounds2D  `json:"sheetBoundsMm"`
		DefinitionToSheet    []float64 `json:"definitionToSheet"`
		SurfaceToSheet       []float64 `json:"surfaceToSheet"`
		ExecutionCoordinates bool      `json:"executionCoordinates"`
	} `json:"sheetLayout,omitempty"`
}

type bounds2D struct {
	Min []float64 `json:"min"`
	Max []float64 `json:"max"`
}

func validSurfacePlacement(raw json.RawMessage) bool {
	var placement surfacePlacementContract
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if len(raw) == 0 || decoder.Decode(&placement) != nil || decoder.Decode(&struct{}{}) != io.EOF || placement.SchemaVersion != 1 ||
		placement.CoordinateSpace != "surface-local" || placement.Unit != "mm" ||
		placement.Origin.Kind != "binding-plane" || len(placement.Origin.UVMM) != 2 || placement.Origin.UVMM[0] != 0 || placement.Origin.UVMM[1] != 0 ||
		strings.TrimSpace(placement.TargetDefinitionID) == "" || len(placement.Axes.UInDefinition) != 3 ||
		len(placement.Axes.VInDefinition) != 3 || len(placement.Axes.OutwardInDefinition) != 3 {
		return false
	}
	finite := func(values ...float64) bool {
		for _, value := range values {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return false
			}
		}
		return true
	}
	if !finite(placement.Axes.UInDefinition...) || !finite(placement.Axes.VInDefinition...) ||
		!finite(placement.Axes.OutwardInDefinition...) {
		return false
	}
	for _, instance := range placement.Instances {
		if strings.TrimSpace(instance.NodeID) == "" || len(instance.DefinitionToWorld) != 16 || !finite(instance.DefinitionToWorld...) {
			return false
		}
	}
	if sheet := placement.SheetLayout; sheet != nil {
		if sheet.Mapping != "audited-finger-joint-translation-v1" || sheet.GeneratorID != "finger-joint-box" ||
			strings.TrimSpace(sheet.LayoutID) == "" || strings.TrimSpace(sheet.GeneratorVersion) == "" ||
			strings.TrimSpace(sheet.PartID) == "" || strings.TrimSpace(sheet.LayoutObjectID) == "" || sheet.ExecutionCoordinates ||
			len(sheet.SheetBoundsMM.Min) != 2 || len(sheet.SheetBoundsMM.Max) != 2 || len(sheet.DefinitionToSheet) != 6 ||
			len(sheet.SurfaceToSheet) != 6 || !finite(sheet.SheetBoundsMM.Min...) || !finite(sheet.SheetBoundsMM.Max...) ||
			!finite(sheet.DefinitionToSheet...) || !finite(sheet.SurfaceToSheet...) {
			return false
		}
	}
	return true
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func diagnosticsFromManifest(values []map[string]any) []Diagnostic {
	result := make([]Diagnostic, 0, len(values))
	for _, value := range values {
		severity, _ := value["severity"].(string)
		code, _ := value["code"].(string)
		message, _ := value["message"].(string)
		if severity == "" {
			severity = "info"
		}
		if code == "" {
			code = "sdk_diagnostic"
		}
		if message == "" {
			message = code
		}
		details := make(map[string]any, len(value))
		for key, item := range value {
			if key != "severity" && key != "code" && key != "message" {
				details[key] = item
			}
		}
		if len(details) == 0 {
			details = nil
		}
		result = append(result, Diagnostic{Severity: severity, Code: code, Message: message, Details: details})
	}
	return result
}

func errorCode(err error) string {
	switch {
	case errors.Is(err, ErrWorkerContract):
		return "worker_contract_violation"
	case errors.Is(err, ErrWorkerFailed):
		return "worker_failed"
	default:
		return "internal_error"
	}
}
