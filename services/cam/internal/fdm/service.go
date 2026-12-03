package fdm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

const retention = time.Hour
const maxObjects = 16
const maxJobs = 16

type EngineRunner interface {
	Identity() Identity
	Run(context.Context, string, []Slot, [2]bool) (*Stats, error)
}

type Archive struct {
	ObjectRef string `json:"object_ref"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MIMEType  string `json:"mime_type"`
}

type Source struct {
	Revision    int64  `json:"revision"`
	ModelDigest string `json:"model_digest"`
}

type CreateInput struct {
	Archive        Archive `json:"archive"`
	Source         Source  `json:"source"`
	Slots          []Slot  `json:"slots"`
	IdempotencyKey string  `json:"idempotency_key"`
}

type Artifact struct {
	Kind      string `json:"kind"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MIMEType  string `json:"mime_type"`
	URL       string `json:"url"`
}

type Job struct {
	ID              string     `json:"job_id"`
	Status          string     `json:"status"`
	InputDigest     string     `json:"input_digest"`
	Source          Source     `json:"source"`
	Engine          Identity   `json:"engine"`
	Slots           []Slot     `json:"slots"`
	Stats           *Stats     `json:"stats,omitempty"`
	Artifacts       []Artifact `json:"artifacts,omitempty"`
	Failure         string     `json:"failure,omitempty"`
	CancelRequested bool       `json:"cancel_requested,omitempty"`
}

type object struct {
	archive     Archive
	owner, path string
	expires     time.Time
	slots       [2]bool
}

type task struct {
	value           Job
	owner, key, dir string
	expires         time.Time
	required        [2]bool
	cancel          context.CancelFunc
}

type Service struct {
	root    string
	engine  EngineRunner
	mu      sync.Mutex
	objects map[string]object
	jobs    map[string]*task
	queue   chan *task
	intake  chan struct{}
	done    chan struct{}
}

var (
	errMissing   = errors.New("not_found")
	errArgument  = errors.New("invalid_argument")
	errTooLarge  = errors.New("archive_too_large")
	errCapacity  = errors.New("capacity")
	errConflict  = errors.New("conflict")
	shaPattern   = regexp.MustCompile("^sha256:[a-f0-9]{64}$")
	colorPattern = regexp.MustCompile("^#[a-fA-F0-9]{6}$")
)

func NewService(ctx context.Context, root string, engine EngineRunner) *Service {
	service := &Service{root: root, engine: engine, objects: make(map[string]object), jobs: make(map[string]*task),
		queue: make(chan *task, maxJobs), intake: make(chan struct{}, 1), done: make(chan struct{})}
	go service.work(ctx)
	return service
}

func (s *Service) Wait() { <-s.done }

func (s *Service) Upload(owner string, body io.Reader) (Archive, error) {
	select {
	case s.intake <- struct{}{}:
		defer func() { <-s.intake }()
	default:
		return Archive{}, errCapacity
	}
	s.mu.Lock()
	s.prune()
	full := len(s.objects) >= maxObjects
	s.mu.Unlock()
	if full {
		return Archive{}, errCapacity
	}
	data, err := io.ReadAll(io.LimitReader(body, MaxInput+1))
	if err != nil {
		return Archive{}, errArgument
	}
	if len(data) > MaxInput {
		return Archive{}, errTooLarge
	}
	dir, err := os.MkdirTemp(s.root, "object-")
	if err != nil {
		return Archive{}, err
	}
	path := filepath.Join(dir, "model.3mf")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		os.RemoveAll(dir)
		return Archive{}, err
	}
	slots, err := normalizeModel(data, file)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		os.RemoveAll(dir)
		return Archive{}, errors.Join(err, closeErr)
	}
	archive := Archive{ObjectRef: identifier("fdmobj_"), SHA256: sum(data), SizeBytes: int64(len(data)), MIMEType: ModelMIME}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[archive.ObjectRef] = object{archive: archive, owner: owner, path: path, slots: slots, expires: time.Now().Add(retention)}
	return archive, nil
}

func (s *Service) Create(owner string, input CreateInput) (Job, bool, error) {
	if input.Source.Revision < 1 || !shaPattern.MatchString(input.Source.ModelDigest) ||
		len(input.Slots) != 2 || len(input.IdempotencyKey) == 0 || len(input.IdempotencyKey) > 128 {
		return Job{}, false, errArgument
	}
	for _, slot := range input.Slots {
		if materials[slot.Material] == "" || !colorPattern.MatchString(slot.Color) {
			return Job{}, false, errArgument
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	archive, exists := s.objects[input.Archive.ObjectRef]
	if !exists || archive.owner != owner {
		return Job{}, false, errMissing
	}
	if archive.archive != input.Archive {
		return Job{}, false, errArgument
	}
	frozen, _ := json.Marshal(struct {
		ArchiveSHA string
		Source     Source
		Slots      []Slot
		Engine     Identity
	}{archive.archive.SHA256, input.Source, input.Slots, s.engine.Identity()})
	digest := sum(frozen)
	for _, existing := range s.jobs {
		if existing.owner == owner && existing.key == input.IdempotencyKey {
			if existing.value.InputDigest != digest {
				return Job{}, false, errConflict
			}
			return existing.value, true, nil
		}
	}
	if len(s.jobs) >= maxJobs || len(s.queue) >= cap(s.queue) {
		return Job{}, false, errCapacity
	}
	dir, err := os.MkdirTemp(s.root, "job-")
	if err != nil {
		return Job{}, false, err
	}
	// Both paths are instance-owned. Retention of an upload cannot delete
	// the model frozen into an existing task.
	if err := os.Link(archive.path, filepath.Join(dir, "model.3mf")); err != nil {
		os.RemoveAll(dir)
		return Job{}, false, err
	}
	job := Job{ID: identifier("fdm_"), Status: "queued", InputDigest: digest,
		Source: input.Source, Engine: s.engine.Identity(), Slots: append([]Slot(nil), input.Slots...)}
	record := &task{value: job, dir: dir, owner: owner, key: input.IdempotencyKey, required: archive.slots}
	s.jobs[job.ID] = record
	s.queue <- record
	return job, false, nil
}

func (s *Service) Get(owner, id string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	record, found := s.jobs[id]
	if !found || record.owner != owner {
		return Job{}, errMissing
	}
	return record.value, nil
}

func (s *Service) Cancel(owner, id string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	record, found := s.jobs[id]
	if !found || record.owner != owner {
		return Job{}, errMissing
	}
	switch record.value.Status {
	case "queued":
		record.value.Status = "cancelled"
		record.expires = time.Now().Add(retention)
		os.RemoveAll(record.dir)
	case "running":
		record.value.CancelRequested = true
		record.cancel()
	default:
		return Job{}, errConflict
	}
	return record.value, nil
}

func (s *Service) Artifact(owner, id, kind string) (*os.File, Artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	record, found := s.jobs[id]
	if !found || record.owner != owner || record.value.Status != "succeeded" {
		return nil, Artifact{}, errMissing
	}
	for _, item := range record.value.Artifacts {
		if item.Kind == kind {
			name := map[string]string{"gcode": "job.gcode", "preview": "preview.json"}[kind]
			file, err := os.Open(filepath.Join(record.dir, name))
			return file, item, err
		}
	}
	return nil, Artifact{}, errMissing
}

func (s *Service) work(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	defer close(s.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			s.prune()
			s.mu.Unlock()
		case record := <-s.queue:
			s.execute(ctx, record)
		}
	}
}

func (s *Service) execute(parent context.Context, record *task) {
	s.mu.Lock()
	if record.value.Status != "queued" {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	record.cancel = cancel
	record.value.Status = "running"
	s.mu.Unlock()
	defer cancel()
	stats, err := s.engine.Run(ctx, record.dir, record.value.Slots, record.required)
	artifacts := []Artifact{}
	if err == nil {
		for _, spec := range []struct {
			kind, name, mime string
			limit            int64
		}{
			{"gcode", "job.gcode", "text/x.gcode", maxGcode},
			{"preview", "preview.json", "application/json", maxPreview},
		} {
			digest, size, readErr := inspectFile(filepath.Join(record.dir, spec.name), spec.limit)
			if readErr != nil || size == 0 {
				err = errors.New("artifact_unavailable")
				break
			}
			artifacts = append(artifacts, Artifact{Kind: spec.kind, SHA256: digest, SizeBytes: size,
				MIMEType: spec.mime, URL: "/v1/fdm/jobs/" + record.value.ID + "/artifacts/" + spec.kind})
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record.expires = time.Now().Add(retention)
	switch {
	case record.value.CancelRequested || parent.Err() != nil:
		record.value.Status = "cancelled"
	case ctx.Err() == context.DeadlineExceeded:
		record.value.Status, record.value.Failure = "failed", "slicer_timeout"
	case err != nil:
		record.value.Status = "failed"
		record.value.Failure = "slice_failed"
		switch err.Error() {
		case "slicer_failed", "gcode_unavailable", "preview_failed", "preflight_rejected", "artifact_unavailable":
			record.value.Failure = err.Error()
		}
	default:
		record.value.Status, record.value.Stats, record.value.Artifacts = "succeeded", stats, artifacts
		os.Remove(filepath.Join(record.dir, "model.3mf"))
		os.RemoveAll(filepath.Join(record.dir, "profiles"))
	}
	if record.value.Status != "succeeded" {
		os.RemoveAll(record.dir)
	}
}

func (s *Service) prune() {
	now := time.Now()
	for id, entry := range s.objects {
		if now.After(entry.expires) {
			os.RemoveAll(filepath.Dir(entry.path))
			delete(s.objects, id)
		}
	}
	for id, record := range s.jobs {
		if !record.expires.IsZero() && now.After(record.expires) {
			os.RemoveAll(record.dir)
			delete(s.jobs, id)
		}
	}
}

func identifier(prefix string) string {
	var random [16]byte
	_, _ = rand.Read(random[:])
	return prefix + hex.EncodeToString(random[:])
}
