package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLivePackageHandoffIndex(t *testing.T) {
	root := os.Getenv("COMMUNITY_PACKAGE_LIVE_VERIFY_ROOT")
	if root == "" {
		t.Skip("set COMMUNITY_PACKAGE_LIVE_VERIFY_ROOT to verify published package handoffs")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var packages []preparedExample
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		handoff := filepath.Join(root, entry.Name(), "handoff.json")
		if _, err := os.Stat(handoff); err != nil {
			continue
		}
		prepared, err := preparePackageHandoff(handoff)
		if err != nil {
			t.Fatalf("prepare %s: %v", entry.Name(), err)
		}
		packages = append(packages, prepared)
	}
	if len(packages) == 0 {
		t.Fatal("handoff root contains no packages")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client, err := newSeedClient(ctx,
		envOr("COMMUNITY_SEED_MCP_URL", "http://127.0.0.1:8082"),
		envOr("COMMUNITY_SEED_ASSET_API_URL", "http://127.0.0.1:8080"),
		envOr("COMMUNITY_SEED_ASSET_OWNER_ID", "demo-owner"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.session.CallTool(ctx, &mcp.CallToolParams{
		Name: "work.list", Arguments: map[string]any{
			"category": "furniture", "support": "editable", "limit": 100, "offset": 0,
		},
	})
	if err != nil || result.IsError {
		t.Fatalf("filtered work.list failed: %v", err)
	}
	var list struct {
		Items []workSummary `json:"items"`
	}
	if err := decodeStructured(result, &list); err != nil {
		t.Fatal(err)
	}
	idsByTitle := make(map[string][]string, len(list.Items))
	for _, item := range list.Items {
		idsByTitle[item.Title] = append(idsByTitle[item.Title], item.WorkID)
	}
	for _, prepared := range packages {
		ids := idsByTitle[prepared.title]
		if len(ids) != 1 {
			t.Fatalf("filtered work.list returned %d matches for %q", len(ids), prepared.title)
		}
		detail, err := client.get(ctx, ids[0])
		if err != nil {
			t.Fatal(err)
		}
		if detail.Category != "furniture" || detail.Support != "editable" || detail.Description != prepared.description ||
			!detail.hasDigests(prepared.projectSHA, prepared.thumbnailSHA) {
			t.Fatalf("unexpected detail for %s: %+v", ids[0], detail)
		}
		for _, artifact := range detail.Artifacts {
			objectKey, ok := strings.CutPrefix(artifact.URL, "cavo-object:")
			if !ok {
				t.Fatalf("%s has a non-object artifact", ids[0])
			}
			body, err := client.download(ctx, objectKey)
			if err != nil {
				t.Fatal(err)
			}
			switch artifact.Kind {
			case "project":
				if !bytes.Equal(body, prepared.project) {
					t.Fatalf("%s project readback differs", ids[0])
				}
			case "thumbnail":
				if !bytes.Equal(body, prepared.thumbnail) {
					t.Fatalf("%s thumbnail readback differs", ids[0])
				}
			default:
				t.Fatalf("%s has unexpected artifact kind %q", ids[0], artifact.Kind)
			}
		}
		t.Logf("verified %s as %s", prepared.title, ids[0])
	}
	t.Logf("filtered furniture/editable list returned %d records", len(list.Items))
}
