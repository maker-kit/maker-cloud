package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

type idleRunner struct{}

func (idleRunner) Run(context.Context, cam.WorkerRequest, string) (cam.WorkerManifest, []cam.Diagnostic, error) {
	return cam.WorkerManifest{}, nil, nil
}

func newHTTPService(t *testing.T) (*cam.Service, string) {
	t.Helper()
	root := t.TempDir()
	objectRoot := filepath.Join(root, "objects")
	service, err := cam.NewService(cam.Config{
		ObjectRoot: objectRoot, StateRoot: filepath.Join(root, "state"),
		WorkerArtifactSHA256: "sha256:" + strings.Repeat("a", 64), Runner: idleRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ownerHash := sha256.Sum256([]byte("test-owner"))
	return service, filepath.Join(objectRoot, hex.EncodeToString(ownerHash[:]))
}

func TestControlledArchiveUploadAndCreate(t *testing.T) {
	service, objectRoot := newHTTPService(t)
	handler := testHTTPHandler(service, HTTPOptions{ArchiveUploadEnabled: true})
	archiveBytes := []byte("controlled cavo archive bytes")
	upload := httptest.NewRequest(http.MethodPost, "/v1/cam/archives", strings.NewReader(string(archiveBytes)))
	upload.Header.Set("Content-Type", cam.ArchiveMIME)
	uploadRecorder := httptest.NewRecorder()
	handler.ServeHTTP(uploadRecorder, upload)
	if uploadRecorder.Code != http.StatusCreated {
		t.Fatalf("upload response = %d %s", uploadRecorder.Code, uploadRecorder.Body.String())
	}
	var uploaded cam.UploadResult
	if err := json.Unmarshal(uploadRecorder.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archiveBytes)
	if !strings.HasPrefix(uploaded.Archive.ObjectRef, "camobj_") || strings.ContainsAny(uploaded.Archive.ObjectRef, `/\\`) ||
		uploaded.Archive.SHA256 != "sha256:"+hex.EncodeToString(sum[:]) || uploaded.Archive.SizeBytes != int64(len(archiveBytes)) ||
		uploaded.Archive.MIMEType != cam.ArchiveMIME {
		t.Fatalf("archive = %#v", uploaded.Archive)
	}
	stored, err := os.ReadFile(filepath.Join(objectRoot, uploaded.Archive.ObjectRef+".cavo"))
	if err != nil || string(stored) != string(archiveBytes) {
		t.Fatalf("stored archive = %q, err = %v", stored, err)
	}
	info, err := os.Stat(filepath.Join(objectRoot, uploaded.Archive.ObjectRef+".cavo"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("stored archive mode = %v, err = %v", info, err)
	}
	entries, err := os.ReadDir(objectRoot)
	if err != nil || len(entries) != 1 || strings.HasPrefix(entries[0].Name(), ".upload-") {
		t.Fatalf("object root entries = %#v, err = %v", entries, err)
	}

	createBody, err := json.Marshal(cam.CreateInput{
		SchemaVersion: 1, IdempotencyKey: "browser-explicit-cam",
		Archive: uploaded.Archive,
		Source:  cam.SourceIdentity{HeadToken: "sha256:" + strings.Repeat("b", 64), Revision: 3},
		CAMRequest: cam.CamRequest{
			SchemaVersion: 1, SourceRevision: 3,
			MachineProfile: cam.MachineProfile{ID: "cavo-virtual-c-v1", Version: "1"},
			ToleranceMM:    0.05, SurfaceBindingID: "front-decoration",
		},
		SDKVersion: "0.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	create := httptest.NewRequest(http.MethodPost, "/v1/cam/jobs", strings.NewReader(string(createBody)))
	create.Header.Set("Content-Type", "application/json")
	createRecorder := httptest.NewRecorder()
	handler.ServeHTTP(createRecorder, create)
	if createRecorder.Code != http.StatusAccepted {
		t.Fatalf("create response = %d %s", createRecorder.Code, createRecorder.Body.String())
	}
}

func TestArchiveUploadIsDisabledByDefaultAndBounded(t *testing.T) {
	service, _ := newHTTPService(t)
	disabled := httptest.NewRequest(http.MethodPost, "/v1/cam/archives", strings.NewReader("archive"))
	disabled.Header.Set("Content-Type", cam.ArchiveMIME)
	disabledRecorder := httptest.NewRecorder()
	testHTTPHandler(service).ServeHTTP(disabledRecorder, disabled)
	if disabledRecorder.Code != http.StatusNotFound {
		t.Fatalf("disabled response = %d", disabledRecorder.Code)
	}

	handler := testHTTPHandler(service, HTTPOptions{ArchiveUploadEnabled: true})
	oversized := httptest.NewRequest(http.MethodPost, "/v1/cam/archives", strings.NewReader("archive"))
	oversized.Header.Set("Content-Type", cam.ArchiveMIME)
	oversized.ContentLength = cam.MaxArchiveBytes + 1
	oversizedRecorder := httptest.NewRecorder()
	handler.ServeHTTP(oversizedRecorder, oversized)
	if oversizedRecorder.Code != http.StatusRequestEntityTooLarge || !strings.Contains(oversizedRecorder.Body.String(), `"code":"archive_too_large"`) {
		t.Fatalf("oversized response = %d %s", oversizedRecorder.Code, oversizedRecorder.Body.String())
	}

	encoded := httptest.NewRequest(http.MethodPost, "/v1/cam/archives", strings.NewReader("archive"))
	encoded.Header.Set("Content-Type", cam.ArchiveMIME)
	encoded.Header.Set("Content-Encoding", "gzip")
	encodedRecorder := httptest.NewRecorder()
	handler.ServeHTTP(encodedRecorder, encoded)
	if encodedRecorder.Code != http.StatusBadRequest {
		t.Fatalf("encoded response = %d %s", encodedRecorder.Code, encodedRecorder.Body.String())
	}

	empty := httptest.NewRequest(http.MethodPost, "/v1/cam/archives", http.NoBody)
	empty.Header.Set("Content-Type", cam.ArchiveMIME)
	emptyRecorder := httptest.NewRecorder()
	handler.ServeHTTP(emptyRecorder, empty)
	if emptyRecorder.Code != http.StatusBadRequest {
		t.Fatalf("empty response = %d %s", emptyRecorder.Code, emptyRecorder.Body.String())
	}
}

func TestCreateRejectsCallerControlledSurfaceObjects(t *testing.T) {
	body := `{
  "schema_version": 1,
  "idempotency_key": "surface-with-object-override",
  "archive": {
    "object_ref": "rule-box",
    "sha256": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "size_bytes": 1,
    "mime_type": "application/vnd.cavo.project+zip"
  },
  "source": {
    "head_token": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "revision": 2
  },
  "cam_request": {
    "schemaVersion": 1,
    "sourceRevision": 2,
    "machineProfile": {"id": "cavo-virtual-c-v1", "version": "1"},
    "toleranceMm": 0.05,
    "surfaceBindingId": "front-decoration",
    "objectIds": ["caller-selected-object"]
  },
  "sdk_version": "0.1.0"
}`
	request := httptest.NewRequest(http.MethodPost, "/v1/cam/jobs", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	testHTTPHandler(nil).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"invalid_argument"`) {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
}

type testTokenVerifier struct{}

func (testTokenVerifier) Verify(raw string) (string, error) {
	if raw != "test-token" {
		return "", cam.ErrUnauthenticated
	}
	return "test-owner", nil
}
func testHTTPHandler(service *cam.Service, configured ...HTTPOptions) http.Handler {
	var options HTTPOptions
	if len(configured) > 0 {
		options = configured[0]
	}
	options.Verifier = testTokenVerifier{}
	handler := HTTPHandler(service, options)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer test-token")
		handler.ServeHTTP(w, r)
	})
}
