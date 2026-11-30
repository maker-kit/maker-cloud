package cam_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

func TestOwnerIsolationPersistsAndLegacyRecordsStayPrivate(t *testing.T) {
	root := t.TempDir()
	archive := validArchive(t)
	input := writeObject(t, root, archive)
	cfg := cam.Config{ObjectRoot: filepath.Join(root, "objects"), StateRoot: filepath.Join(root, "state"), WorkerArtifactSHA256: fixtureWorkerDigest, Runner: fixtureRunner{}}
	service, err := cam.NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	alice, bob, anonymous := testContext(), cam.WithOwner(context.Background(), "other-owner"), context.Background()
	if _, err := service.Create(anonymous, input); !errors.Is(err, cam.ErrUnauthenticated) {
		t.Fatalf("anonymous create: %v", err)
	}
	if _, err := service.UploadArchive(anonymous, bytes.NewReader(archive)); !errors.Is(err, cam.ErrUnauthenticated) {
		t.Fatalf("anonymous upload: %v", err)
	}
	first, err := service.Create(alice, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(bob, input); !errors.Is(err, cam.ErrObjectNotFound) {
		t.Fatalf("foreign archive: %v", err)
	}
	assertHidden := func(s *cam.Service, ctx context.Context, id string, want error) {
		t.Helper()
		if _, err := s.Get(ctx, id, nil); !errors.Is(err, want) {
			t.Fatalf("get: %v, want %v", err, want)
		}
		if _, err := s.Cancel(ctx, id); !errors.Is(err, want) {
			t.Fatalf("cancel: %v, want %v", err, want)
		}
		if _, _, err := s.ArtifactPath(ctx, id, "plan"); !errors.Is(err, want) {
			t.Fatalf("artifact: %v, want %v", err, want)
		}
	}
	assertHidden(service, bob, first.Job.JobID, cam.ErrJobNotFound)
	assertHidden(service, anonymous, first.Job.JobID, cam.ErrUnauthenticated)
	upload, err := service.UploadArchive(bob, bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	foreign := input
	foreign.Archive = upload.Archive
	if _, err := service.Create(alice, foreign); !errors.Is(err, cam.ErrObjectNotFound) {
		t.Fatalf("reverse foreign archive: %v", err)
	}

	// Trusted object ingest can use the same ref and identical bytes for two
	// owners. Even an exactly identical input digest must not share their job.
	bobHash := sha256.Sum256([]byte("other-owner"))
	bobRoot := filepath.Join(cfg.ObjectRoot, hex.EncodeToString(bobHash[:]))
	if err := os.WriteFile(filepath.Join(bobRoot, input.Archive.ObjectRef+".cavo"), archive, 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(bob, input)
	if err != nil || second.Reused || second.Job.JobID == first.Job.JobID || second.Job.InputDigest != first.Job.InputDigest {
		t.Fatalf("owner scoped active/idempotency: %#v %v", second, err)
	}
	if _, err := service.Cancel(bob, second.Job.JobID); err != nil {
		t.Fatal(err)
	}
	if job, err := service.Get(alice, first.Job.JobID, nil); err != nil || job.Status != cam.StatusQueued {
		t.Fatalf("foreign cancellation affected own task: %#v %v", job, err)
	}
	ctx, stop := context.WithCancel(context.Background())
	service.Start(ctx)
	job := waitForTerminal(t, service, first.Job.JobID)
	stop()
	if job.Status != cam.StatusSucceeded {
		t.Fatalf("fixture: %#v", job)
	}
	if _, _, err := service.ArtifactPath(alice, job.JobID, "plan"); err != nil {
		t.Fatal(err)
	}
	assertHidden(service, bob, job.JobID, cam.ErrJobNotFound)

	// Preserve a real ownerless legacy record on disk, including a root-level
	// archive. Neither may be adopted through a fallback or resumed at startup.
	legacyID := "cam_legacy"
	legacyDir := filepath.Join(cfg.StateRoot, "jobs", legacyID)
	data, err := os.ReadFile(filepath.Join(cfg.StateRoot, "jobs", job.JobID, "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(data, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "owner_id")
	legacy["job_id"], legacy["status"] = legacyID, "queued"
	data, _ = json.Marshal(legacy)
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "job.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.ObjectRoot, "legacy.cavo"), archive, 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := cam.NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	assertHidden(reloaded, alice, legacyID, cam.ErrJobNotFound)
	assertHidden(reloaded, bob, job.JobID, cam.ErrJobNotFound)
	if own, err := reloaded.Get(alice, job.JobID, nil); err != nil || own.Status != cam.StatusSucceeded {
		t.Fatalf("reload owner: %#v %v", own, err)
	}
	input.IdempotencyKey = "new-cache-key"
	cached, err := reloaded.Create(alice, input)
	if err != nil || !cached.CacheHit || cached.Job.JobID != job.JobID {
		t.Fatalf("own persisted cache: %#v %v", cached, err)
	}
	other, err := reloaded.Create(bob, input)
	if err != nil || other.Reused || other.CacheHit || other.Job.JobID == job.JobID {
		t.Fatalf("foreign persisted cache: %#v %v", other, err)
	}
	input.Archive.ObjectRef = "legacy"
	if _, err := reloaded.Create(alice, input); !errors.Is(err, cam.ErrObjectNotFound) {
		t.Fatalf("legacy archive fallback: %v", err)
	}
	if _, err := reloaded.Cancel(bob, other.Job.JobID); err != nil {
		t.Fatal(err)
	}
	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	reloaded.Start(ctx)
	// Starting the service must leave the ownerless record byte-for-byte intact.
	unchanged, err := os.ReadFile(filepath.Join(legacyDir, "job.json"))
	if err != nil || !bytes.Equal(data, unchanged) {
		t.Fatalf("legacy was resumed or modified: %v", err)
	}
}
