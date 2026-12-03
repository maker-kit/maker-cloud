package fdm

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/transport"
)

type blockingEngine struct{ started chan struct{} }

func (blockingEngine) Identity() Identity { return Identity{Version: "test"} }

func (e blockingEngine) Run(ctx context.Context, dir string, _ []Slot, _ [2]bool) (*Stats, error) {
	if err := os.WriteFile(filepath.Join(dir, "job.gcode"), []byte("partial"), 0600); err != nil {
		return nil, err
	}
	close(e.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func rocket(t *testing.T) []byte {
	t.Helper()
	model, err := os.ReadFile("../../../../deploy/fixtures/studio-fdm/rocket.3mf")
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func newTestService(t *testing.T, engine EngineRunner) *Service {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	service := NewService(ctx, t.TempDir(), engine)
	t.Cleanup(func() { cancel(); service.Wait() })
	return service
}

func waitJob(t *testing.T, service *Service, owner, id, expected string) Job {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		job, err := service.Get(owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status == expected {
			return job
		}
		if job.Status == "failed" || job.Status == "succeeded" || job.Status == "cancelled" {
			t.Fatalf("wanted %s, got %s (%s)", expected, job.Status, job.Failure)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", expected)
	return Job{}
}

func inputFor(archive Archive, key string) CreateInput {
	return CreateInput{Archive: archive, Source: Source{Revision: 2, ModelDigest: archive.SHA256},
		IdempotencyKey: key, Slots: []Slot{{"pla", "#1F5FFF"}, {"pla", "#FF7A00"}}}
}

func TestCancellationIsolationAndRejectedInput(t *testing.T) {
	engine := blockingEngine{started: make(chan struct{})}
	service := newTestService(t, engine)
	if _, err := service.Upload("alice", bytes.NewBufferString("not a model")); !errors.Is(err, errModel) {
		t.Fatalf("wanted invalid 3MF, got %v", err)
	}
	archive, err := service.Upload("alice", bytes.NewReader(rocket(t)))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Create("bob", inputFor(archive, "other")); err != errMissing {
		t.Fatalf("another owner obtained an archive: %v", err)
	}
	job, _, err := service.Create("alice", inputFor(archive, "first"))
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, service, "alice", job.ID, "running")
	select {
	case <-engine.started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	queued, _, err := service.Create("alice", inputFor(archive, "second"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Cancel("alice", queued.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Cancel("bob", job.ID); err != errMissing {
		t.Fatalf("wrong owner cancel: %v", err)
	}
	if _, err := service.Cancel("alice", job.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{job.ID, queued.ID} {
		waitJob(t, service, "alice", id, "cancelled")
		if _, _, err := service.Artifact("alice", id, "gcode"); err != errMissing {
			t.Fatalf("published unfinished file: %v", err)
		}
	}
}

// Opt-in parity check with the operator's installed 2.9.7 and the G-code
// from the actual Electron slice of the committed 3MF fixture.
func TestDesktopRocketHTTPParity(t *testing.T) {
	reference := os.Getenv("FDM_DESKTOP_GCODE")
	if reference == "" {
		t.Skip("set FDM_DESKTOP_GCODE to compare with the identical Electron input")
	}
	engine, err := NewEngine(os.Getenv("FDM_SLICER_PATH"), os.Getenv("FDM_PROFILE_PATH"),
		os.Getenv("FDM_PREVIEW_PARSER_PATH"), os.Getenv("FDM_NODE_PATH"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, engine)
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := transport.NewUserVerifier(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := Handler(service, verifier)
	token := func(subject string) string {
		encode := base64.RawURLEncoding.EncodeToString
		encoded := encode([]byte(`{"alg":"EdDSA"}`)) + "." +
			encode(fmt.Appendf(nil, `{"sub":%q,"exp":%d}`, subject, time.Now().Add(time.Minute*5).Unix()))
		return encoded + "." + encode(ed25519.Sign(private, []byte(encoded)))
	}
	request := func(method, path, subject, mime string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		if subject != "" {
			req.Header.Set("Authorization", "Bearer "+token(subject))
		}
		req.Header.Set("Content-Type", mime)
		req.Header.Set("Accept", "application/json, text/event-stream")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s got HTTP %d: %s", method, path, response.Code, response.Body)
		}
		return response
	}
	decode := func(response *httptest.ResponseRecorder, target any) {
		t.Helper()
		if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
	create := func(owner, key string, archive Archive, code int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(inputFor(archive, key))
		return request("POST", "/v1/fdm/jobs", owner, "application/json", body, code)
	}
	request("GET", "/v1/fdm/jobs/unknown", "", "", nil, 401)
	request("POST", "/v1/fdm/archives", "alice", "application/octet-stream", rocket(t), 415)
	request("POST", "/v1/fdm/archives", "alice", ModelMIME, []byte("not a model"), 422)
	var uploaded struct{ Archive Archive }
	decode(request("POST", "/v1/fdm/archives", "alice", ModelMIME, rocket(t), 201), &uploaded)
	create("bob", "rocket", uploaded.Archive, 404)
	var first, second createResult
	decode(create("alice", "rocket", uploaded.Archive, 202), &first)
	decode(create("alice", "rocket", uploaded.Archive, 200), &second)
	if first.Job.ID != second.Job.ID || !second.Reused {
		t.Fatal("idempotency returned a different job")
	}
	changed := inputFor(uploaded.Archive, "rocket")
	changed.Slots[0].Color = "#000000"
	conflict, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	request("POST", "/v1/fdm/jobs", "alice", "application/json", conflict, 409)
	job := waitJob(t, service, "alice", first.Job.ID, "succeeded")
	request("GET", "/v1/fdm/jobs/"+job.ID, "bob", "", nil, 404)
	mcp := request(http.MethodPost, "/mcp", "alice", "application/json",
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`), 200)
	for _, name := range []string{"fdm.job.create", "fdm.job.get", "fdm.job.cancel"} {
		if !bytes.Contains(mcp.Body.Bytes(), []byte(name)) {
			t.Fatalf("MCP tool missing: %s", name)
		}
	}
	mcpGet := fmt.Appendf(nil, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"fdm.job.get","arguments":{"job_id":%q}}}`, job.ID)
	if response := request(http.MethodPost, "/mcp", "alice", "application/json", mcpGet, 200); !bytes.Contains(response.Body.Bytes(), []byte(job.InputDigest)) {
		t.Fatalf("MCP get did not return the same job: %s", response.Body)
	}
	if response := request(http.MethodPost, "/mcp", "bob", "application/json", mcpGet, 200); !bytes.Contains(response.Body.Bytes(), []byte("not_found")) {
		t.Fatalf("MCP exposed another owner's job: %s", response.Body)
	}
	files := map[string][]byte{}
	for _, artifact := range job.Artifacts {
		request("GET", artifact.URL, "bob", "", nil, 404)
		response := request("GET", artifact.URL, "alice", "", nil, 200)
		raw, err := io.ReadAll(response.Body)
		if err != nil || int64(len(raw)) != artifact.SizeBytes || sum(raw) != artifact.SHA256 ||
			response.Header().Get("Content-Type") != artifact.MIMEType {
			t.Fatalf("artifact identity mismatch for %s", artifact.Kind)
		}
		files[artifact.Kind] = raw
		t.Logf("%s %d bytes %s", artifact.Kind, artifact.SizeBytes, artifact.SHA256)
	}
	desktop, err := os.ReadFile(reference)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := regexp.MustCompile(`(?m)^(; generated by PrusaSlicer 2\.9\.7) on \d{4}-\d\d-\d\d at \d\d:\d\d:\d\d UTC$`)
	normalize := func(input []byte) []byte { return timestamp.ReplaceAll(input, []byte("$1")) }
	if !bytes.Equal(normalize(files["gcode"]), normalize(desktop)) {
		t.Fatalf("G-code differs beyond generation timestamp (desktop %s, cloud %s)",
			sum(normalize(desktop)), sum(normalize(files["gcode"])))
	}
	replay := exec.Command(engine.node, "--max-old-space-size=256", "--input-type=module", "-e", previewScript,
		filepath.Join(engine.assets, "gcode.mjs"), reference)
	referenceJSON, err := replay.Output()
	if err != nil {
		t.Fatal(err)
	}
	var desktopResult struct {
		Stats   *Stats
		Preview json.RawMessage
	}
	if err := json.Unmarshal(referenceJSON, &desktopResult); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(files["preview"], desktopResult.Preview) || !reflect.DeepEqual(job.Stats, desktopResult.Stats) {
		t.Fatal("preview or preflight differs from parsing the Electron job")
	}
	stats := job.Stats
	if stats == nil || stats.Layers != 400 || stats.ToolChanges != 103 {
		t.Fatalf("unexpected layer and tool change counts: %+v", stats)
	}
	var preview struct {
		Layers int
		LayerZ []float64
		Groups []struct {
			Kind      string
			Tool      *int
			Positions []float64
			LayerEnds []int
		}
	}
	if json.Unmarshal(files["preview"], &preview) != nil || preview.Layers != 400 ||
		len(preview.LayerZ) != 400 {
		t.Fatal("unexpected layer preview structure")
	}
	var groups []string
	for _, group := range preview.Groups {
		name := group.Kind
		if group.Tool != nil {
			name = fmt.Sprintf("%s:%d", group.Kind, *group.Tool)
		}
		groups = append(groups, name)
		if len(group.LayerEnds) != 400 || !slices.IsSorted(group.LayerEnds) ||
			group.LayerEnds[0] < 0 || group.LayerEnds[399]*6 != len(group.Positions) {
			t.Fatalf("invalid layer prefix indices for %s", name)
		}
	}
	slices.Sort(groups)
	if !slices.Equal(groups, []string{"custom", "extrude:0", "extrude:1", "toolchange", "tower:0", "tower:1", "travel"}) {
		t.Fatalf("unexpected preview groups: %v", groups)
	}
	t.Logf("desktop=%s normalized=%s layers=%d tool_changes=%d",
		sum(desktop), sum(normalize(desktop)), stats.Layers, stats.ToolChanges)
}
