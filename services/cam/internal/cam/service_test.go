package cam_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/fixtureworker"
)

type fixtureRunner struct{}

func (fixtureRunner) Run(_ context.Context, request cam.WorkerRequest, requestPath string) (cam.WorkerManifest, []cam.Diagnostic, error) {
	data, _ := json.Marshal(request)
	if err := os.MkdirAll(filepath.Dir(requestPath), 0o700); err != nil {
		return cam.WorkerManifest{}, nil, err
	}
	if err := os.WriteFile(requestPath, data, 0o600); err != nil {
		return cam.WorkerManifest{}, nil, err
	}
	if code := fixtureworker.Run([]string{requestPath}, io.Discard); code != fixtureworker.ExitSuccess {
		return cam.WorkerManifest{}, nil, cam.ErrWorkerFailed
	}
	data, err := os.ReadFile(filepath.Join(request.TaskRoot, request.OutputDirectory, "manifest.json"))
	if err != nil {
		return cam.WorkerManifest{}, nil, err
	}
	var manifest cam.WorkerManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return cam.WorkerManifest{}, nil, err
	}
	return manifest, nil, nil
}

type blockingRunner struct {
	started chan struct{}
}

func (r blockingRunner) Run(ctx context.Context, _ cam.WorkerRequest, _ string) (cam.WorkerManifest, []cam.Diagnostic, error) {
	close(r.started)
	<-ctx.Done()
	return cam.WorkerManifest{}, nil, ctx.Err()
}

type mutatingRunner struct {
	mutate func(*cam.WorkerManifest)
}

func (r mutatingRunner) Run(ctx context.Context, request cam.WorkerRequest, requestPath string) (cam.WorkerManifest, []cam.Diagnostic, error) {
	manifest, diagnostics, err := (fixtureRunner{}).Run(ctx, request, requestPath)
	if err == nil {
		r.mutate(&manifest)
	}
	return manifest, diagnostics, err
}

func TestRuleBoxLifecycleArtifactsAndCache(t *testing.T) {
	service, input, cancel := newFixtureService(t, validArchive(t))
	defer cancel()
	created, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	if created.Job.Status != cam.StatusQueued {
		t.Fatalf("initial status = %s", created.Job.Status)
	}
	job := waitForTerminal(t, service, created.Job.JobID)
	if job.Status != cam.StatusSucceeded {
		t.Fatalf("status = %s, diagnostics = %#v", job.Status, job.Diagnostics)
	}
	if job.ImportedSource == nil || job.ImportedSource.HeadToken != input.Source.HeadToken || job.ImportedSource.Revision != 1 {
		t.Fatalf("imported source = %#v", job.ImportedSource)
	}
	if job.Execution == nil || job.Execution.Requested.SourceRevision != 2 || job.Execution.Executed.SourceRevision != 1 {
		t.Fatalf("execution = %#v", job.Execution)
	}
	if job.Worker == nil || job.Worker.WorkerArtifactSHA256 != fixtureWorkerDigest {
		t.Fatalf("worker = %#v", job.Worker)
	}
	if len(job.Artifacts) != 3 {
		t.Fatalf("artifacts = %#v", job.Artifacts)
	}
	for _, kind := range []string{"plan", "preview", "job"} {
		artifact, path, err := service.ArtifactPath(testContext(), job.JobID, kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if artifact.SHA256 != digest(data) || artifact.SizeBytes != int64(len(data)) {
			t.Fatalf("%s metadata mismatch", kind)
		}
	}
	sameKey, err := service.Create(testContext(), input)
	if err != nil || !sameKey.Reused || !sameKey.CacheHit || sameKey.Job.JobID != job.JobID {
		t.Fatalf("same key result = %#v, err = %v", sameKey, err)
	}
	input.IdempotencyKey = "rule-box-second-client"
	cached, err := service.Create(testContext(), input)
	if err != nil || !cached.Reused || !cached.CacheHit || cached.Job.JobID != job.JobID {
		t.Fatalf("cache result = %#v, err = %v", cached, err)
	}
	current := input.Source
	current.Revision++
	view, err := service.Get(testContext(), job.JobID, &current)
	if err != nil || view.Stale == nil || !*view.Stale {
		t.Fatalf("stale view = %#v, err = %v", view.Stale, err)
	}
}

func TestSurfaceBindingLifecycleAndCacheSeparation(t *testing.T) {
	service, input, cancel := newFixtureService(t, validArchive(t))
	defer cancel()
	input.IdempotencyKey = "surface-request"
	input.CAMRequest.PanelLayoutID = ""
	input.CAMRequest.SurfaceBindingID = "tabletop-decoration"
	created, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	job := waitForTerminal(t, service, created.Job.JobID)
	if job.Status != cam.StatusSucceeded || job.Execution == nil {
		t.Fatalf("surface job = %#v", job)
	}
	if job.Execution.Requested.SurfaceBindingID != "tabletop-decoration" ||
		job.Execution.Executed.SurfaceBindingID != "tabletop-decoration" ||
		job.Execution.JobProfile == nil || job.Execution.JobProfile.ID != "cavo-virtual-c-v1" ||
		job.Execution.JobCoordinateSpace != "surface-local" || job.Execution.JobUnit != "mm" ||
		len(job.Execution.SurfacePlacement) == 0 || !strings.HasPrefix(job.Execution.JobSHA256, "sha256:") {
		t.Fatalf("surface execution = %#v", job.Execution)
	}
	artifact, path, err := service.ArtifactPath(testContext(), job.JobID, "job")
	if err != nil {
		t.Fatal(err)
	}
	jobBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.SHA256 != job.Execution.JobSHA256 || artifact.SHA256 != digest(jobBytes) {
		t.Fatalf("surface job identity = artifact %s execution %s", artifact.SHA256, job.Execution.JobSHA256)
	}
	plan := artifactByKind(t, job, "plan")
	if plan.FormatVersion == nil || *plan.FormatVersion != 2 {
		t.Fatalf("surface plan = %#v", plan)
	}

	panel := input
	panel.IdempotencyKey = "panel-after-surface"
	panel.CAMRequest.SurfaceBindingID = ""
	panel.CAMRequest.PanelLayoutID = "furniture-demo-box-layout"
	panelResult, err := service.Create(testContext(), panel)
	if err != nil {
		t.Fatal(err)
	}
	if panelResult.Job.JobID == job.JobID || panelResult.CacheHit {
		t.Fatalf("panel request incorrectly reused surface result: %#v", panelResult)
	}
	if terminal := waitForTerminal(t, service, panelResult.Job.JobID); terminal.Status != cam.StatusSucceeded {
		t.Fatalf("panel terminal = %#v", terminal)
	}
}

func TestSurfaceRequestUnionAndManifestValidation(t *testing.T) {
	service, input, cancel := newFixtureService(t, validArchive(t))
	defer cancel()
	both := input
	both.IdempotencyKey = "both-scopes"
	both.CAMRequest.SurfaceBindingID = "tabletop-decoration"
	if _, err := service.Create(testContext(), both); !errors.Is(err, cam.ErrInvalidArgument) {
		t.Fatalf("both scopes error = %v", err)
	}
	neither := input
	neither.IdempotencyKey = "no-scope"
	neither.CAMRequest.PanelLayoutID = ""
	if _, err := service.Create(testContext(), neither); !errors.Is(err, cam.ErrInvalidArgument) {
		t.Fatalf("missing scope error = %v", err)
	}

	for name, mutate := range map[string]func(*cam.WorkerManifest){
		"placement changed": func(manifest *cam.WorkerManifest) {
			manifest.CAM.SurfacePlacement = json.RawMessage(`{"schemaVersion":1}`)
		},
		"job hash changed": func(manifest *cam.WorkerManifest) {
			manifest.CAM.Terminal.JobSHA256 = strings.Repeat("0", 64)
		},
		"coordinate changed": func(manifest *cam.WorkerManifest) {
			manifest.CAM.Terminal.JobCoordinateSpace = "sheet-layout"
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			surface := writeObject(t, root, validArchive(t))
			surface.IdempotencyKey = strings.ReplaceAll(name, " ", "-")
			surface.CAMRequest.PanelLayoutID = ""
			surface.CAMRequest.SurfaceBindingID = "tabletop-decoration"
			ctx, stop := context.WithCancel(testContext())
			defer stop()
			service, err := cam.NewService(cam.Config{
				ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"),
				WorkerArtifactSHA256: fixtureWorkerDigest, Runner: mutatingRunner{mutate: mutate},
			})
			if err != nil {
				t.Fatal(err)
			}
			service.Start(ctx)
			created, err := service.Create(testContext(), surface)
			if err != nil {
				t.Fatal(err)
			}
			job := waitForTerminal(t, service, created.Job.JobID)
			if job.Status != cam.StatusFailed || len(job.Artifacts) != 0 {
				t.Fatalf("invalid manifest job = %#v", job)
			}
		})
	}
}

func TestIdempotencyConflictAndDigestSeparation(t *testing.T) {
	service, input, cancel := newFixtureService(t, validArchive(t))
	defer cancel()
	first, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	waitForTerminal(t, service, first.Job.JobID)
	changed := input
	changed.SDKVersion = "maker-sdk-test-2"
	if _, err := service.Create(testContext(), changed); !errors.Is(err, cam.ErrIdempotencyConflict) {
		t.Fatalf("same-key changed input error = %v", err)
	}
	changed.IdempotencyKey = "changed-sdk"
	second, err := service.Create(testContext(), changed)
	if err != nil {
		t.Fatal(err)
	}
	if second.Job.JobID == first.Job.JobID || second.CacheHit {
		t.Fatalf("sdk version incorrectly hit cache: %#v", second)
	}
	waitForTerminal(t, service, second.Job.JobID)
	sourceChanged := input
	sourceChanged.IdempotencyKey = "changed-source"
	sourceChanged.Source.Revision++
	sourceChanged.Source.HeadToken = "sha256:" + string(bytes.Repeat([]byte{'b'}, 64))
	sourceChanged.CAMRequest.SourceRevision = sourceChanged.Source.Revision
	third, err := service.Create(testContext(), sourceChanged)
	if err != nil {
		t.Fatal(err)
	}
	if third.Job.JobID == first.Job.JobID || third.CacheHit {
		t.Fatalf("source identity incorrectly hit cache: %#v", third)
	}
	waitForTerminal(t, service, third.Job.JobID)
	unsupportedProfile := input
	unsupportedProfile.IdempotencyKey = "profile-v2"
	unsupportedProfile.CAMRequest.MachineProfile.Version = "2"
	if _, err := service.Create(testContext(), unsupportedProfile); !errors.Is(err, cam.ErrInvalidArgument) {
		t.Fatalf("unsupported profile error = %v", err)
	}
}

func TestWorkerArtifactDigestSeparatesCache(t *testing.T) {
	root := t.TempDir()
	input := writeObject(t, root, validArchive(t))
	ctx1, cancel1 := context.WithCancel(testContext())
	firstService, err := cam.NewService(cam.Config{
		ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"),
		WorkerArtifactSHA256: fixtureWorkerDigest, Runner: fixtureRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	firstService.Start(ctx1)
	first, err := firstService.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	waitForTerminal(t, firstService, first.Job.JobID)
	cancel1()

	input.IdempotencyKey = "new-worker-build"
	secondDigest := "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	ctx2, cancel2 := context.WithCancel(testContext())
	defer cancel2()
	secondService, err := cam.NewService(cam.Config{
		ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"),
		WorkerArtifactSHA256: secondDigest, Runner: fixtureRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	secondService.Start(ctx2)
	second, err := secondService.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	if second.CacheHit || second.Job.JobID == first.Job.JobID {
		t.Fatalf("new worker executable incorrectly hit old cache: %#v", second)
	}
	waitForTerminal(t, secondService, second.Job.JobID)
}

func TestArchiveAndRequestRejections(t *testing.T) {
	service, input, cancel := newFixtureService(t, validArchive(t))
	defer cancel()
	wrongHash := input
	wrongHash.Archive.SHA256 = "sha256:" + string(bytes.Repeat([]byte{'0'}, 64))
	if _, err := service.Create(testContext(), wrongHash); !errors.Is(err, cam.ErrArchiveMismatch) {
		t.Fatalf("wrong hash error = %v", err)
	}
	wrongSize := input
	wrongSize.IdempotencyKey = "wrong-size"
	wrongSize.Archive.SizeBytes++
	if _, err := service.Create(testContext(), wrongSize); !errors.Is(err, cam.ErrArchiveMismatch) {
		t.Fatalf("wrong size error = %v", err)
	}
	badRequest := input
	badRequest.IdempotencyKey = "bad-params"
	badRequest.CAMRequest.ToleranceMM = 0
	if _, err := service.Create(testContext(), badRequest); !errors.Is(err, cam.ErrInvalidArgument) {
		t.Fatalf("bad request error = %v", err)
	}
}

func TestMalformedArchiveFailsWithoutArtifacts(t *testing.T) {
	service, input, cancel := newFixtureService(t, []byte("not a cavo zip"))
	defer cancel()
	created, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	job := waitForTerminal(t, service, created.Job.JobID)
	if job.Status != cam.StatusFailed || len(job.Artifacts) != 0 {
		t.Fatalf("failed job = %#v", job)
	}
	if _, _, err := service.ArtifactPath(testContext(), job.JobID, "plan"); !errors.Is(err, cam.ErrArtifactNotFound) {
		t.Fatalf("artifact error = %v", err)
	}
}

func TestQueuedCancellationHasNoArtifacts(t *testing.T) {
	root := t.TempDir()
	input := writeObject(t, root, validArchive(t))
	service, err := cam.NewService(cam.Config{ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"), WorkerArtifactSHA256: fixtureWorkerDigest, Runner: fixtureRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Cancel(testContext(), created.Job.JobID)
	if err != nil || job.Status != cam.StatusCancelled {
		t.Fatalf("cancelled job = %#v, err = %v", job, err)
	}
	if _, _, err := service.ArtifactPath(testContext(), job.JobID, "plan"); !errors.Is(err, cam.ErrArtifactNotFound) {
		t.Fatalf("artifact error = %v", err)
	}
}

func TestRunningCancellationHasNoArtifacts(t *testing.T) {
	root := t.TempDir()
	input := writeObject(t, root, validArchive(t))
	started := make(chan struct{})
	service, err := cam.NewService(cam.Config{ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"), WorkerArtifactSHA256: fixtureWorkerDigest, Runner: blockingRunner{started: started}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(testContext())
	defer cancel()
	service.Start(ctx)
	created, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not start")
	}
	if _, err := service.Cancel(testContext(), created.Job.JobID); err != nil {
		t.Fatal(err)
	}
	job := waitForTerminal(t, service, created.Job.JobID)
	if job.Status != cam.StatusCancelled || len(job.Artifacts) != 0 {
		t.Fatalf("cancelled job = %#v", job)
	}
}

func newFixtureService(t *testing.T, archive []byte) (*cam.Service, cam.CreateInput, context.CancelFunc) {
	t.Helper()
	root := t.TempDir()
	input := writeObject(t, root, archive)
	service, err := cam.NewService(cam.Config{ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"), WorkerArtifactSHA256: fixtureWorkerDigest, Runner: fixtureRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(testContext())
	service.Start(ctx)
	return service, input, cancel
}

func writeObject(t *testing.T, root string, archive []byte) cam.CreateInput {
	t.Helper()
	ownerHash := sha256.Sum256([]byte("test-owner"))
	objectRoot := filepath.Join(root, "objects", hex.EncodeToString(ownerHash[:]))
	if err := os.MkdirAll(objectRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objectRoot, "rule-box.cavo"), archive, 0o600); err != nil {
		t.Fatal(err)
	}
	head := "sha256:" + string(bytes.Repeat([]byte{'a'}, 64))
	return cam.CreateInput{
		SchemaVersion: 1, IdempotencyKey: "rule-box-request",
		Archive: cam.ArchiveRef{ObjectRef: "rule-box", SHA256: digest(archive), SizeBytes: int64(len(archive)), MIMEType: cam.ArchiveMIME},
		Source:  cam.SourceIdentity{HeadToken: head, Revision: 2},
		CAMRequest: cam.CamRequest{
			SchemaVersion: 1, SourceRevision: 2,
			MachineProfile: cam.MachineProfile{ID: "cavo-virtual-c-v1", Version: "1"},
			ToleranceMM:    0.05, PanelLayoutID: "furniture-demo-box-layout",
		},
		SDKVersion: "0.1.0",
	}
}

func validArchive(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range []struct{ name, body string }{
		{"manifest.json", "{\"app\":\"cavo\",\"formatVersion\":4}"},
		{"scene.json", "{\"revision\":2,\"layers\":[],\"objects\":[]}"},
	} {
		header := &zip.FileHeader{Name: file.name, Method: zip.Store}
		header.SetModTime(time.Unix(0, 0).UTC())
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(file.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func waitForTerminal(t *testing.T, service *cam.Service, jobID string) cam.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, err := service.Get(testContext(), jobID, nil)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status == cam.StatusSucceeded || job.Status == cam.StatusFailed || job.Status == cam.StatusCancelled {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not reach terminal state")
	return cam.Job{}
}

func artifactByKind(t *testing.T, job cam.Job, kind string) cam.Artifact {
	t.Helper()
	for _, artifact := range job.Artifacts {
		if artifact.Kind == kind {
			return artifact
		}
	}
	t.Fatalf("artifact %s missing from %#v", kind, job.Artifacts)
	return cam.Artifact{}
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

const fixtureWorkerDigest = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

func testContext() context.Context {
	return cam.WithOwner(context.Background(), "test-owner")
}
