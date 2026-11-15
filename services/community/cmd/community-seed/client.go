package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type seedClient struct {
	session  *mcp.ClientSession
	http     *http.Client
	assetAPI string
	owner    string
	token    string
	works    []workSummary
	loaded   bool
}

type workSummary struct {
	WorkID string `json:"work_id"`
	Title  string `json:"title"`
}

func newSeedClient(ctx context.Context, communityURL, assetAPI, owner, token string) (*seedClient, error) {
	httpClient := &http.Client{Timeout: operationTimeout}
	client := mcp.NewClient(&mcp.Implementation{Name: "maker-cloud/community-seed", Version: "v0.1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: communityURL, HTTPClient: httpClient, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("connect community MCP: %w", err)
	}
	return &seedClient{
		session: session, http: httpClient, assetAPI: strings.TrimRight(assetAPI, "/"),
		owner: owner, token: token,
	}, nil
}

func (c *seedClient) Close() { _ = c.session.Close() }

func (c *seedClient) hasWork(ctx context.Context, example preparedExample) (bool, error) {
	items, err := c.listAll(ctx)
	if err != nil {
		return false, err
	}
	matches := 0
	for _, item := range items {
		if item.Title != example.title {
			continue
		}
		detail, err := c.get(ctx, item.WorkID)
		metadataMatches := example.category == "" || (detail.Category == example.category && detail.Support == "editable")
		if err == nil && metadataMatches && detail.Description == example.description && detail.hasDigests(example.projectSHA, example.thumbnailSHA) {
			matches++
		}
	}
	if matches > 1 {
		return false, errors.New("multiple exact project works found")
	}
	return matches == 1, nil
}

func (c *seedClient) hasCuratedWork(ctx context.Context, item preparedCurated) (bool, error) {
	items, err := c.listAll(ctx)
	if err != nil {
		return false, err
	}
	for _, summary := range items {
		if summary.Title != item.Title {
			continue
		}
		detail, err := c.get(ctx, summary.WorkID)
		if err == nil && detail.Description == item.Description && detail.hasDigest("thumbnail", item.SHA256) {
			return true, nil
		}
	}
	return false, nil
}

func (c *seedClient) hasCurated3DWork(ctx context.Context, item preparedCurated3D) (bool, error) {
	items, err := c.listAll(ctx)
	if err != nil {
		return false, err
	}
	for _, summary := range items {
		if summary.Title != item.Title {
			continue
		}
		detail, err := c.get(ctx, summary.WorkID)
		if err == nil && detail.Description == item.Description &&
			detail.hasDigest("model", item.ModelSHA256) && detail.hasDigest("thumbnail", item.ThumbnailSHA256) {
			return true, nil
		}
	}
	return false, nil
}

func (c *seedClient) listAll(ctx context.Context) ([]workSummary, error) {
	if c.loaded {
		return c.works, nil
	}
	for offset := 0; ; offset += 100 {
		result, err := c.session.CallTool(ctx, &mcp.CallToolParams{
			Name: "work.list", Arguments: map[string]any{"limit": 100, "offset": offset},
		})
		if err != nil || result.IsError {
			return nil, errors.New("work.list failed")
		}
		var list struct {
			Items []workSummary `json:"items"`
		}
		if err := decodeStructured(result, &list); err != nil {
			return nil, err
		}
		c.works = append(c.works, list.Items...)
		if len(list.Items) < 100 {
			c.loaded = true
			return c.works, nil
		}
	}
}

type workDetail struct {
	WorkID      string             `json:"work_id"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Category    string             `json:"category"`
	Support     string             `json:"support"`
	Attribution *sourceAttribution `json:"source_attribution"`
	Artifacts   []workArtifact     `json:"artifacts"`
}

type sourceAttribution struct {
	OriginalTitle string `json:"original_title"`
	Creator       string `json:"creator"`
	SourceURL     string `json:"source_url"`
	LicenseID     string `json:"license_id"`
	LicenseURL    string `json:"license_url"`
}

type workArtifact struct {
	URL       string `json:"url"`
	Kind      string `json:"kind"`
	MimeType  string `json:"mime_type"`
	SHA256    string `json:"sha256"`
	SizeBytes *int64 `json:"size_bytes"`
}

func (d workDetail) hasDigests(project, thumbnail string) bool {
	seen := map[string]string{}
	for _, artifact := range d.Artifacts {
		seen[artifact.Kind] = artifact.SHA256
	}
	return seen["project"] == project && seen["thumbnail"] == thumbnail
}

func (d workDetail) hasDigest(kind, sha256 string) bool {
	for _, artifact := range d.Artifacts {
		if artifact.Kind == kind && artifact.SHA256 == sha256 {
			return true
		}
	}
	return false
}

func (c *seedClient) get(ctx context.Context, workID string) (workDetail, error) {
	result, err := c.session.CallTool(ctx, &mcp.CallToolParams{
		Name: "work.get", Arguments: map[string]any{"work_id": workID},
	})
	if err != nil || result.IsError {
		return workDetail{}, errors.New("get work")
	}
	var detail workDetail
	return detail, decodeStructured(result, &detail)
}

func (c *seedClient) publish(ctx context.Context, example preparedExample) (string, error) {
	if err := example.validate(); err != nil {
		return "", err
	}
	project, err := c.upload(ctx, "application/zip", example.project)
	if err != nil {
		return "", err
	}
	thumbnail, err := c.upload(ctx, "image/png", example.thumbnail)
	if err != nil {
		return "", err
	}
	clientID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("cavo-community-seed:"+contentID(example))).String()
	arguments := map[string]any{
		"token": c.token, "client_publish_id": clientID,
		"title": example.title, "description": example.description,
		"artifacts": []map[string]any{
			{"url": "cavo-object:" + project, "kind": "project", "mime_type": "application/zip", "sha256": example.projectSHA, "size_bytes": len(example.project), "format_version": example.formatVersion},
			{"url": "cavo-object:" + thumbnail, "kind": "thumbnail", "mime_type": "image/png", "sha256": example.thumbnailSHA, "size_bytes": len(example.thumbnail)},
		},
	}
	if example.category != "" {
		arguments["category"] = example.category
	}
	workID, err := c.callPublish(ctx, arguments)
	if err != nil {
		return "", err
	}
	if example.verifyPublishIdempotency {
		repeatedID, err := c.callPublish(ctx, arguments)
		if err != nil || repeatedID != workID {
			return "", errors.New("work.publish idempotency verification failed")
		}
	}
	c.works = append(c.works, workSummary{WorkID: workID, Title: example.title})
	return workID, nil
}

func (c *seedClient) callPublish(ctx context.Context, arguments map[string]any) (string, error) {
	result, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: "work.publish", Arguments: arguments})
	if err != nil || result.IsError {
		return "", errors.New("work.publish failed")
	}
	var output struct {
		WorkID string `json:"work_id"`
	}
	if err := decodeStructured(result, &output); err != nil || output.WorkID == "" {
		return "", errors.New("work.publish returned invalid output")
	}
	return output.WorkID, nil
}

func (c *seedClient) publishCurated(ctx context.Context, item preparedCurated) (string, error) {
	category, err := curatedPublicCategory(item.Category)
	if err != nil {
		return "", err
	}
	thumbnail, err := c.upload(ctx, item.MimeType, item.body)
	if err != nil {
		return "", err
	}
	clientID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("cavo-community-curated:"+item.Slug+":"+item.SHA256)).String()
	result, err := c.session.CallTool(ctx, &mcp.CallToolParams{
		Name: "work.publish",
		Arguments: map[string]any{
			"token": c.token, "client_publish_id": clientID,
			"title": item.Title, "description": item.Description, "category": category,
			"source_attribution": map[string]any{
				"original_title": item.OriginalTitle, "creator": item.Creator, "source_url": item.SourceURL,
				"license_id": item.LicenseID, "license_url": item.LicenseURL,
			},
			"artifacts": []map[string]any{{
				"url": "cavo-object:" + thumbnail, "kind": "thumbnail", "mime_type": item.MimeType,
				"sha256": item.SHA256, "size_bytes": len(item.body),
			}},
		},
	})
	if err != nil || result.IsError {
		return "", errors.New("work.publish failed")
	}
	var output struct {
		WorkID string `json:"work_id"`
	}
	if err := decodeStructured(result, &output); err != nil || output.WorkID == "" {
		return "", errors.New("work.publish returned invalid output")
	}
	c.works = append(c.works, workSummary{WorkID: output.WorkID, Title: item.Title})
	return output.WorkID, nil
}

func (c *seedClient) publishCurated3D(ctx context.Context, item preparedCurated3D) (string, error) {
	model, err := c.upload(ctx, "model/gltf-binary", item.model)
	if err != nil {
		return "", err
	}
	thumbnail, err := c.upload(ctx, item.ThumbnailMimeType, item.thumbnail)
	if err != nil {
		return "", err
	}
	clientID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("cavo-community-curated-3d:"+item.Slug+":"+item.ModelSHA256+":"+item.ThumbnailSHA256)).String()
	result, err := c.session.CallTool(ctx, &mcp.CallToolParams{
		Name: "work.publish",
		Arguments: map[string]any{
			"token": c.token, "client_publish_id": clientID,
			"title": item.Title, "description": item.Description, "category": item.Category,
			"source_attribution": map[string]any{
				"original_title": item.OriginalTitle, "creator": item.Creator, "source_url": item.SourceURL,
				"license_id": item.LicenseID, "license_url": item.LicenseURL,
			},
			"artifacts": []map[string]any{
				{"url": "cavo-object:" + model, "kind": "model", "mime_type": "model/gltf-binary", "sha256": item.ModelSHA256, "size_bytes": len(item.model)},
				{"url": "cavo-object:" + thumbnail, "kind": "thumbnail", "mime_type": item.ThumbnailMimeType, "sha256": item.ThumbnailSHA256, "size_bytes": len(item.thumbnail)},
			},
		},
	})
	if err != nil || result.IsError {
		return "", errors.New("work.publish failed")
	}
	var output struct {
		WorkID string `json:"work_id"`
	}
	if err := decodeStructured(result, &output); err != nil || output.WorkID == "" {
		return "", errors.New("work.publish returned invalid output")
	}
	c.works = append(c.works, workSummary{WorkID: output.WorkID, Title: item.Title})
	return output.WorkID, nil
}

func (c *seedClient) upload(ctx context.Context, contentType string, body []byte) (string, error) {
	payload, _ := json.Marshal(map[string]string{"content_type": contentType})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.assetAPI+"/v1/files/uploads", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Iot-Owner-Id", c.owner)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upload ticket returned HTTP %d", resp.StatusCode)
	}
	var ticket struct {
		ObjectKey string            `json:"object_key"`
		Method    string            `json:"method"`
		URL       string            `json:"url"`
		Headers   map[string]string `json:"headers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&ticket); err != nil ||
		ticket.ObjectKey == "" || ticket.Method != http.MethodPut || ticket.URL == "" {
		return "", errors.New("invalid upload ticket")
	}
	put, err := http.NewRequestWithContext(ctx, http.MethodPut, ticket.URL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	for name, value := range ticket.Headers {
		put.Header.Set(name, value)
	}
	result, err := c.http.Do(put)
	if err != nil {
		return "", err
	}
	defer result.Body.Close()
	if result.StatusCode < 200 || result.StatusCode >= 300 {
		return "", fmt.Errorf("object upload returned HTTP %d", result.StatusCode)
	}
	return ticket.ObjectKey, nil
}

func decodeStructured(result *mcp.CallToolResult, output any) error {
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, output)
}
