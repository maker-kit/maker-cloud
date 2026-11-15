package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLiveCommunityCRUDAndAssets(t *testing.T) {
	if os.Getenv("COMMUNITY_LIVE_TEST") != "1" {
		t.Skip("set COMMUNITY_LIVE_TEST=1 to run against local services")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	name := requiredTestEnv(t, "COMMUNITY_LIVE_USER_NAME")
	password := requiredTestEnv(t, "COMMUNITY_LIVE_USER_PASSWORD")
	token, err := loginSeedUser(ctx, envOr("COMMUNITY_SEED_USER_MCP_URL", "http://127.0.0.1:8081"), name, password)
	if err != nil {
		t.Fatal(err)
	}
	client, err := newSeedClient(ctx,
		envOr("COMMUNITY_SEED_MCP_URL", "http://127.0.0.1:8082"),
		envOr("COMMUNITY_SEED_ASSET_API_URL", "http://127.0.0.1:8080"),
		envOr("COMMUNITY_SEED_ASSET_OWNER_ID", "demo-owner"), token)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	projectV1 := []byte("PK\x03\x04community-live-project-v1")
	thumbnailV1 := []byte("\x89PNG\r\n\x1a\ncommunity-live-thumbnail-v1")
	workID := publishLiveWork(t, ctx, client, projectV1, thumbnailV1)

	projectV2 := []byte("PK\x03\x04community-live-project-v2")
	thumbnailV2 := []byte("\x89PNG\r\n\x1a\ncommunity-live-thumbnail-v2")
	projectKey, projectArtifact := uploadLiveArtifact(t, ctx, client, "project", "application/zip", projectV2, 3)
	_, thumbnailArtifact := uploadLiveArtifact(t, ctx, client, "thumbnail", "image/png", thumbnailV2, 0)
	updated := callTool(t, ctx, client.session, "work.update", map[string]any{
		"token": token, "work_id": workID, "title": "Live CRUD updated", "description": "v2",
		"artifacts": []map[string]any{projectArtifact, thumbnailArtifact},
	})
	var updateOutput struct {
		WorkID string `json:"work_id"`
	}
	decodeLive(t, updated, &updateOutput)
	if updateOutput.WorkID != workID {
		t.Fatalf("updated work_id = %q", updateOutput.WorkID)
	}
	detail, err := client.get(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Description != "v2" || !detail.hasDigests(digest(projectV2), digest(thumbnailV2)) {
		t.Fatalf("updated detail = %+v", detail)
	}
	if body := downloadLiveObject(t, ctx, client, projectKey); !bytes.Equal(body, projectV2) {
		t.Fatal("renewed download did not match updated project")
	}

	callTool(t, ctx, client.session, "work.delete", map[string]any{"token": token, "work_id": workID})
	result, err := client.session.CallTool(ctx, &mcp.CallToolParams{Name: "work.get", Arguments: map[string]any{"work_id": workID}})
	if err != nil || !result.IsError {
		t.Fatalf("deleted work remained visible: err=%v result=%+v", err, result)
	}
}

func TestLiveWayfairAttributionCorrection(t *testing.T) {
	if os.Getenv("COMMUNITY_ATTRIBUTION_LIVE_VERIFY") != "1" {
		t.Skip("set COMMUNITY_ATTRIBUTION_LIVE_VERIFY=1 to verify corrected Community records")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := newSeedClient(ctx,
		envOr("COMMUNITY_SEED_MCP_URL", "http://127.0.0.1:8082"),
		envOr("COMMUNITY_SEED_ASSET_API_URL", "http://127.0.0.1:8080"),
		envOr("COMMUNITY_SEED_ASSET_OWNER_ID", "demo-owner"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	expected := map[string]struct {
		creator, modelSHA, thumbnailSHA string
	}{
		"8b85874a-e2ab-498d-b20e-719404be4591": {
			creator:      "© 2021 Wayfair; models and textures by Eric Chadwick",
			modelSHA:     "9862ff753f25ca6738bf5924afbfde01b794fae73db3f94bcd8cdc7cc570d9bb",
			thumbnailSHA: "2e8e3ff1b6f72ffe2d23d3804da2becbbe5de2f8e8c2836d66b0223b414129a9",
		},
		"8c2c3ce0-a3a3-4158-8521-355743fffbaa": {
			creator:      "© 2023 Wayfair; entire asset by Eric Chadwick",
			modelSHA:     "66c4261fc0f5fe77f11a4f457b61774e5c7f43f9a382b49720cef0e128738416",
			thumbnailSHA: "9dc61bf2ac14b711a7731af8e5ddc9e350c05acfcf4b1775eb6c33c4217db843",
		},
	}
	items, err := client.listAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed := make(map[string]bool, len(items))
	for _, item := range items {
		listed[item.WorkID] = true
	}
	for workID, want := range expected {
		if !listed[workID] {
			t.Fatalf("work.list omitted %s", workID)
		}
		detail, err := client.get(ctx, workID)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Category != "decor" || detail.Support != "asset" || detail.Attribution == nil ||
			detail.Attribution.Creator != want.creator || detail.Attribution.LicenseID != "CC-BY-4.0" ||
			!detail.hasDigest("model", want.modelSHA) || !detail.hasDigest("thumbnail", want.thumbnailSHA) {
			t.Fatalf("unexpected corrected detail for %s: %+v", workID, detail)
		}
	}
	t.Logf("work.list returned %d records; both corrected details retained their original artifacts", len(items))
}

func publishLiveWork(t *testing.T, ctx context.Context, client *seedClient, project, thumbnail []byte) string {
	t.Helper()
	_, projectArtifact := uploadLiveArtifact(t, ctx, client, "project", "application/zip", project, 3)
	_, thumbnailArtifact := uploadLiveArtifact(t, ctx, client, "thumbnail", "image/png", thumbnail, 0)
	result := callTool(t, ctx, client.session, "work.publish", map[string]any{
		"token": client.token, "client_publish_id": uuid.NewString(), "title": "Live CRUD", "description": "v1",
		"artifacts": []map[string]any{projectArtifact, thumbnailArtifact},
	})
	var output struct {
		WorkID string `json:"work_id"`
	}
	decodeLive(t, result, &output)
	if output.WorkID == "" {
		t.Fatal("publish returned empty work_id")
	}
	return output.WorkID
}

func uploadLiveArtifact(t *testing.T, ctx context.Context, client *seedClient, kind, mimeType string, body []byte, formatVersion int) (string, map[string]any) {
	t.Helper()
	key, err := client.upload(ctx, mimeType, body)
	if err != nil {
		t.Fatal(err)
	}
	artifact := map[string]any{
		"url": "cavo-object:" + key, "kind": kind, "mime_type": mimeType,
		"sha256": digest(body), "size_bytes": len(body),
	}
	if formatVersion > 0 {
		artifact["format_version"] = formatVersion
	}
	return key, artifact
}

func downloadLiveObject(t *testing.T, ctx context.Context, client *seedClient, objectKey string) []byte {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"object_key": objectKey})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.assetAPI+"/v1/files/downloads", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Iot-Owner-Id", client.owner)
	response, err := client.http.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var ticket struct {
		URL string `json:"url"`
	}
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&ticket) != nil {
		t.Fatal("invalid download ticket")
	}
	get, _ := http.NewRequestWithContext(ctx, http.MethodGet, ticket.URL, nil)
	download, err := client.http.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	body, err := io.ReadAll(download.Body)
	if err != nil || download.StatusCode != 200 {
		t.Fatal("download failed")
	}
	return body
}

func callTool(t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil || result.IsError {
		t.Fatalf("%s failed: err=%v", name, err)
	}
	return result
}

func decodeLive(t *testing.T, result *mcp.CallToolResult, output any) {
	t.Helper()
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil || json.Unmarshal(raw, output) != nil {
		t.Fatal("invalid structured result")
	}
}

func requiredTestEnv(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Fatalf("%s is required", name)
	}
	return value
}
