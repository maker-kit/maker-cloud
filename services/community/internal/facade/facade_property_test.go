package facade

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

// spyCore 是 work.Work 的间谍实现：记录调用与原始入参，自身不做业务判定。
type spyCore struct {
	mu             sync.Mutex
	calls          []call
	lastList       work.ListQuery
	lastPublish    work.PublishInput
	lastUpdate     work.UpdateInput
	listResult     work.ListResult
	getResult      work.WorkDetail
	downloadResult work.ArtifactDownloadResult
}

type call struct {
	method string
	args   []string
}

func (s *spyCore) record(method string, args ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call{method: method, args: args})
}

func (s *spyCore) Publish(_ context.Context, token string, in work.PublishInput) (work.PublishResult, error) {
	s.record("Publish", token, in.Title)
	s.mu.Lock()
	s.lastPublish = in
	s.mu.Unlock()
	return work.PublishResult{WorkID: "w1"}, nil
}
func (s *spyCore) List(_ context.Context, query work.ListQuery) (work.ListResult, error) {
	s.record("List")
	s.mu.Lock()
	s.lastList = query
	s.mu.Unlock()
	return s.listResult, nil
}
func (s *spyCore) Get(_ context.Context, workID string) (work.WorkDetail, error) {
	s.record("Get", workID)
	result := s.getResult
	if result.WorkID == "" {
		result.WorkID = workID
	}
	return result, nil
}
func (s *spyCore) DownloadArtifact(_ context.Context, in work.ArtifactDownloadInput) (work.ArtifactDownloadResult, error) {
	s.record("DownloadArtifact", in.WorkID, in.ArtifactKind, in.ArtifactSHA256)
	return s.downloadResult, nil
}
func (s *spyCore) Update(_ context.Context, token, workID string, in work.UpdateInput) (work.UpdateResult, error) {
	s.record("Update", token, workID, in.Title)
	s.mu.Lock()
	s.lastUpdate = in
	s.mu.Unlock()
	return work.UpdateResult{WorkID: workID}, nil
}
func (s *spyCore) Delete(_ context.Context, token string, workID string) error {
	s.record("Delete", token, workID)
	return nil
}

func connectInMemory(t *rapid.T, core work.Work) (*mcp.ClientSession, func()) {
	srv := NewMCPServer(core).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect 失败: %v", err)
	}
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect 失败: %v", err)
	}
	return cs, func() { _ = cs.Close() }
}

// Feature: mvp-gallery, Property 1: 门面委派保真
func TestProperty1_FacadeDelegationFidelity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		spy := &spyCore{}
		cs, closer := connectInMemory(t, spy)
		defer closer()

		workID := rapid.StringMatching(`w-[a-z0-9]{1,8}`).Draw(t, "workID")

		_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "work.get",
			Arguments: map[string]any{"work_id": workID},
		})
		if err != nil {
			t.Fatalf("调用 tool 失败: %v", err)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()
		if len(spy.calls) != 1 {
			t.Fatalf("应恰调核一次，得 %d 次", len(spy.calls))
		}
		c := spy.calls[0]
		if c.method != "Get" || c.args[0] != workID {
			t.Fatalf("委派不保真: %+v（期望 Get %q）", c, workID)
		}
	})
}

func TestUpdateFacadeDelegatesCompleteReplacement(t *testing.T) {
	spy := &spyCore{}
	server := NewMCPServer(spy).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	_, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "work.update",
		Arguments: map[string]any{
			"token": "token", "work_id": "w-1", "title": "updated", "description": "new",
			"category": "furniture",
			"source_attribution": map[string]any{
				"original_title": "Original", "creator": "Maker", "source_url": "https://museum.example/object",
				"license_id": "CC0-1.0", "license_url": "https://creativecommons.org/publicdomain/zero/1.0/",
			},
			"artifacts": []map[string]any{{"url": "cavo-object:owners/key", "kind": "thumbnail"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.calls) != 1 || spy.calls[0].method != "Update" || spy.calls[0].args[1] != "w-1" ||
		spy.lastUpdate.Category == nil || *spy.lastUpdate.Category != work.CategoryFurniture ||
		spy.lastUpdate.Attribution == nil || spy.lastUpdate.Attribution.Creator != "Maker" {
		t.Fatalf("calls = %+v", spy.calls)
	}
}

func TestPublishFacadeForwardsMetadata(t *testing.T) {
	spy := &spyCore{}
	cs, closer := connectInMemoryForTesting(t, spy)
	defer closer()
	_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "work.publish", Arguments: map[string]any{
			"token": "token", "title": "Glass", "category": "glass",
			"source_attribution": map[string]any{
				"original_title": "Original", "creator": "Maker", "source_url": "https://museum.example/object",
				"license_id": "CC0-1.0", "license_url": "https://creativecommons.org/publicdomain/zero/1.0/",
			},
			"artifacts": []map[string]any{{"url": "cavo-object:owners/key", "kind": "thumbnail"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if spy.lastPublish.Category == nil || *spy.lastPublish.Category != work.CategoryGlass ||
		spy.lastPublish.Attribution == nil || spy.lastPublish.Attribution.Creator != "Maker" {
		t.Fatalf("publish input = %+v", spy.lastPublish)
	}
}

func TestMetadataFacadeForwardsFiltersAndReturnsStructuredFields(t *testing.T) {
	spy := &spyCore{
		listResult: work.ListResult{Items: []work.WorkSummary{{
			WorkID: "w-glass", Title: "Glass study", PublisherUserID: "u-a",
			Category: work.CategoryGlass, Support: work.SupportInspiration,
		}}},
		getResult: work.WorkDetail{
			WorkID: "w-glass", Title: "Glass study", PublisherUserID: "u-a",
			Category: work.CategoryGlass, Support: work.SupportInspiration,
			Attribution: &work.SourceAttribution{
				OriginalTitle: "Original", Creator: "Maker", SourceURL: "https://museum.example/object",
				LicenseID: "CC0-1.0", LicenseURL: "https://creativecommons.org/publicdomain/zero/1.0/",
			},
		},
	}
	cs, closer := connectInMemoryForTesting(t, spy)
	defer closer()
	listResult, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "work.list", Arguments: map[string]any{
			"mine": true, "token": "jwt", "category": "glass", "support": "inspiration", "limit": 20, "offset": 0,
		},
	})
	if err != nil || listResult.IsError {
		t.Fatalf("work.list = %+v err=%v", listResult, err)
	}
	spy.mu.Lock()
	query := spy.lastList
	spy.mu.Unlock()
	if !query.Mine || query.Token != "jwt" || query.Category == nil || *query.Category != work.CategoryGlass ||
		query.Support == nil || *query.Support != work.SupportInspiration {
		t.Fatalf("forwarded query = %+v", query)
	}
	var listOutput struct {
		Items []struct {
			Category string `json:"category"`
			Support  string `json:"support"`
		} `json:"items"`
	}
	decodeFacadeResult(t, listResult, &listOutput)
	if len(listOutput.Items) != 1 || listOutput.Items[0].Category != "glass" || listOutput.Items[0].Support != "inspiration" {
		t.Fatalf("list output = %+v", listOutput)
	}

	getResult, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "work.get", Arguments: map[string]any{"work_id": "w-glass"},
	})
	if err != nil || getResult.IsError {
		t.Fatalf("work.get = %+v err=%v", getResult, err)
	}
	var detail struct {
		Category    string               `json:"category"`
		Support     string               `json:"support"`
		Attribution *sourceAttributionIO `json:"source_attribution"`
	}
	decodeFacadeResult(t, getResult, &detail)
	if detail.Category != "glass" || detail.Support != "inspiration" || detail.Attribution == nil || detail.Attribution.Creator != "Maker" {
		t.Fatalf("detail output = %+v", detail)
	}
}

func TestArtifactDownloadFacadeReturnsNoExplicitObjectFieldsAndPreservesSignedURL(t *testing.T) {
	size, formatVersion := int64(140956), 4
	digest := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	signedURL := "http://10.20.34.202:9000/iot-private/owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/11111111111111111111111111111111?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Signature=opaque"
	spy := &spyCore{downloadResult: work.ArtifactDownloadResult{
		WorkID: "work-a",
		Artifact: work.ArtifactRef{
			URL: "cavo-object:owners/secret/object", Kind: "project", MimeType: "application/zip",
			SHA256: digest, SizeBytes: &size, FormatVersion: &formatVersion,
		},
		Ticket: work.DownloadTicket{Method: "GET", URL: signedURL, ExpiresAt: time.Unix(1800000000, 0).UTC()},
	}}
	cs, closer := connectInMemoryForTesting(t, spy)
	defer closer()
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "work.artifact_download", Arguments: map[string]any{
			"work_id": "work-a", "artifact_kind": "project", "artifact_sha256": digest,
		},
	})
	if err != nil || result.IsError {
		t.Fatalf("work.artifact_download = %+v err=%v", result, err)
	}
	spy.mu.Lock()
	calls := append([]call(nil), spy.calls...)
	spy.mu.Unlock()
	if len(calls) != 1 || calls[0].method != "DownloadArtifact" || calls[0].args[0] != "work-a" || calls[0].args[1] != "project" || calls[0].args[2] != digest {
		t.Fatalf("calls = %+v", calls)
	}
	var output struct {
		Artifact map[string]any `json:"artifact"`
		Download struct {
			URL string `json:"url"`
		} `json:"download"`
	}
	decodeFacadeResult(t, result, &output)
	if _, exists := output.Artifact["url"]; exists {
		t.Fatalf("artifact output contains a stable reference field: %+v", output.Artifact)
	}
	if _, exists := output.Artifact["object_key"]; exists {
		t.Fatalf("artifact output contains object_key: %+v", output.Artifact)
	}
	if output.Download.URL != signedURL {
		t.Fatalf("signed URL changed: got %q want %q", output.Download.URL, signedURL)
	}
}

func connectInMemoryForTesting(t *testing.T, core work.Work) (*mcp.ClientSession, func()) {
	t.Helper()
	server := NewMCPServer(core).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	return session, func() { _ = session.Close() }
}

func decodeFacadeResult(t *testing.T, result *mcp.CallToolResult, output any) {
	t.Helper()
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil || json.Unmarshal(raw, output) != nil {
		t.Fatalf("decode structured result: %v", err)
	}
}
