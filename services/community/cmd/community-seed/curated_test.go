package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareCuratedManifest(t *testing.T) {
	root := t.TempDir()
	body := []byte("validated-image-bytes")
	if err := os.WriteFile(filepath.Join(root, "asset.jpg"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := curatedManifest{
		Version: 1, Name: "test", DownloadedAt: "2026-11-12", SourceInstitution: "museum",
		Items: []curatedItem{{
			Slug: "asset", Title: "Inspiration", Description: "No editable project.", Category: "pattern",
			Support: "inspiration", MediaKind: "image", Asset: "asset.jpg", MimeType: "image/jpeg",
			SHA256: digest(body), SizeBytes: int64(len(body)), Width: 640, Height: 480,
			OriginalTitle: "Original", Creator: "Creator", CreationDate: "1900",
			SourceURL: "https://example.test/object", LicenseID: "CC0-1.0", LicenseName: "CC0 1.0 Universal",
			LicenseURL: "https://creativecommons.org/publicdomain/zero/1.0/", LicenseVersion: "1.0",
			DownloadedAt: "2026-11-12", Modifications: "none",
		}},
	}
	manifestPath := filepath.Join(root, "manifest.json")
	writeManifest(t, manifestPath, manifest)

	previous := inspectImageFile
	inspectImageFile = func(string) (int, int, string, error) { return 640, 480, "jpeg", nil }
	t.Cleanup(func() { inspectImageFile = previous })
	items, err := prepareCuratedManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || string(items[0].body) != string(body) {
		t.Fatalf("prepared items = %+v", items)
	}

	manifest.Items[0].Asset = "../escape.jpg"
	writeManifest(t, manifestPath, manifest)
	if _, err := prepareCuratedManifest(manifestPath); err == nil {
		t.Fatal("path traversal was accepted")
	}
}

func writeManifest(t *testing.T, path string, manifest curatedManifest) {
	t.Helper()
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
}
