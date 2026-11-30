package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

func jwtFixture(t *testing.T) (*UserVerifier, func(string, int64, string) string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewUserVerifier(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), func() time.Time { return time.Unix(1000, 0) })
	if err != nil {
		t.Fatal(err)
	}
	return verifier, func(sub string, exp int64, alg string) string {
		header, _ := json.Marshal(map[string]any{"alg": alg, "typ": "JWT"})
		body, _ := json.Marshal(map[string]any{"sub": sub, "exp": exp, "iat": 900})
		unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(body)
		return unsigned + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, []byte(unsigned)))
	}
}

func TestUserJWTFailClosedAcrossHTTPAndMCP(t *testing.T) {
	verifier, sign := jwtFixture(t)
	_, wrongSign := jwtFixture(t)
	valid := sign("test-owner", 1100, "EdDSA")
	if owner, err := verifier.Verify(valid); err != nil || owner != "test-owner" {
		t.Fatalf("valid User JWT rejected: %v", err)
	}
	if _, err := NewUserVerifier("", nil); err == nil {
		t.Fatal("missing public key accepted")
	}
	service, _ := newHTTPService(t)
	handler := HTTPHandler(service, HTTPOptions{ArchiveUploadEnabled: true, Verifier: verifier})
	mcpHandler := MCPHandler(service, verifier)
	for _, raw := range []string{"", "Bearer bad", "Basic " + valid,
		"Bearer " + sign("test-owner", 1000, "EdDSA"),
		"Bearer " + sign("test-owner", 999, "EdDSA"),
		"Bearer " + sign("", 1100, "EdDSA"),
		"Bearer " + sign("test-owner", 1100, "none"),
		"Bearer " + wrongSign("test-owner", 1100, "EdDSA")} {
		for _, target := range []struct{ method, path string }{
			{"POST", "/v1/cam/archives"}, {"POST", "/v1/cam/jobs"},
			{"GET", "/v1/cam/jobs/unknown"}, {"POST", "/v1/cam/jobs/unknown/cancel"},
			{"GET", "/v1/cam/jobs/unknown/artifacts/plan"}, {"POST", "/mcp"},
		} {
			r := httptest.NewRequest(target.method, target.path, nil)
			if raw != "" {
				r.Header.Set("Authorization", raw)
			}
			r.Header.Set("X-Iot-Owner-Id", "test-owner")
			w := httptest.NewRecorder()
			if target.path == "/mcp" {
				mcpHandler.ServeHTTP(w, r)
			} else {
				handler.ServeHTTP(w, r)
			}
			if w.Code != 401 || !strings.Contains(w.Body.String(), `"code":"unauthenticated"`) || w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%s authentication status=%d", target.path, w.Code)
			}
		}
	}
	r := httptest.NewRequest("GET", "/v1/cam/jobs/unknown?token="+valid, nil)
	r.Header.Add("Authorization", "Bearer "+valid)
	r.Header.Add("Authorization", "Bearer "+valid)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("duplicate authorization: %d", w.Code)
	}
	w = httptest.NewRecorder()
	HTTPHandler(service).ServeHTTP(w, httptest.NewRequest("POST", "/v1/cam/jobs", nil))
	if w.Code != 401 {
		t.Fatal("missing verifier did not fail closed")
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 {
		t.Fatalf("public health: %d", w.Code)
	}
}

func TestVerifiedOwnerFlowsThroughHTTPAndMCP(t *testing.T) {
	service, _ := newHTTPService(t)
	verifier, sign := jwtFixture(t)
	ownerJWT, otherJWT := sign("test-owner", 1100, "EdDSA"), sign("other-owner", 1100, "EdDSA")
	handler := HTTPHandler(service, HTTPOptions{ArchiveUploadEnabled: true, Verifier: verifier})
	request := func(method, path, body, token string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Iot-Owner-Id", "test-owner") // Never grants this owner.
		r.Header.Set("Content-Type", "application/json")
		if path == "/v1/cam/archives" {
			r.Header.Set("Content-Type", cam.ArchiveMIME)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	upload := request("POST", "/v1/cam/archives", "frozen archive", ownerJWT)
	if upload.Code != 201 {
		t.Fatalf("upload: %d", upload.Code)
	}
	var uploaded cam.UploadResult
	if err := json.Unmarshal(upload.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	input := cam.CreateInput{SchemaVersion: 1, IdempotencyKey: "owner-test", Archive: uploaded.Archive,
		Source:     cam.SourceIdentity{HeadToken: "sha256:" + strings.Repeat("a", 64), Revision: 3},
		CAMRequest: cam.CamRequest{SchemaVersion: 1, SourceRevision: 3, PanelLayoutID: "layout", ToleranceMM: 0.05, MachineProfile: cam.MachineProfile{ID: "cavo-virtual-c-v1", Version: "1"}}, SDKVersion: "0.1.0"}
	data, _ := json.Marshal(input)
	foreign := request("POST", "/v1/cam/jobs", string(data), otherJWT)
	if foreign.Code != 404 || !strings.Contains(foreign.Body.String(), "archive_not_found") {
		t.Fatalf("foreign archive: %d %s", foreign.Code, foreign.Body.String())
	}
	created := request("POST", "/v1/cam/jobs", string(data), ownerJWT)
	var result cam.CreateResult
	if created.Code != 202 || json.Unmarshal(created.Body.Bytes(), &result) != nil {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	path := "/v1/cam/jobs/" + result.Job.JobID
	for _, target := range []struct{ method, path string }{{"GET", path}, {"POST", path + "/cancel"}, {"GET", path + "/artifacts/plan"}} {
		w := request(target.method, target.path, "", otherJWT)
		if w.Code != 404 || !strings.Contains(w.Body.String(), "job_not_found") {
			t.Fatalf("foreign job %s: %d %s", target.path, w.Code, w.Body.String())
		}
	}
	if w := request("GET", path, "", ownerJWT); w.Code != 200 {
		t.Fatalf("own read: %d", w.Code)
	}

	mcpHandler := MCPHandler(service, verifier)
	call := func(token, method string, params any) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-03-26")
		w := httptest.NewRecorder()
		mcpHandler.ServeHTTP(w, r)
		return w
	}
	for _, token := range []string{ownerJWT, otherJWT} {
		w := call(token, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "owner-test", "version": "1"}})
		if w.Code != 200 {
			t.Fatalf("MCP initialize: %d %s", w.Code, w.Body.String())
		}
	}
	for _, tool := range []string{"cam.job.get", "cam.job.cancel"} {
		w := call(otherJWT, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{"job_id": result.Job.JobID}})
		if w.Code != 200 || !strings.Contains(w.Body.String(), "job_not_found") {
			t.Fatalf("MCP foreign %s: %d %s", tool, w.Code, w.Body.String())
		}
	}
	w := call(ownerJWT, "tools/call", map[string]any{"name": "cam.job.get", "arguments": map[string]any{"job_id": result.Job.JobID}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), result.Job.JobID) || strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatalf("MCP own: %d %s", w.Code, w.Body.String())
	}
	w = call(otherJWT, "tools/call", map[string]any{"name": "cam.job.create", "arguments": input})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "archive_not_found") {
		t.Fatalf("MCP foreign create: %d %s", w.Code, w.Body.String())
	}
	if w := request("POST", path+"/cancel", "", ownerJWT); w.Code != 202 {
		t.Fatalf("own cancel: %d", w.Code)
	}
}
