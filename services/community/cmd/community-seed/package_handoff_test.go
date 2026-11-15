package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPreparePackageHandoffPreservesExactExport(t *testing.T) {
	directory := t.TempDir()
	thumbnail := testPNG(t)
	project := testProjectZIP(t, thumbnail)
	projectPath := filepath.Join(directory, "project.zip")
	thumbnailPath := filepath.Join(directory, "thumbnail.png")
	if err := os.WriteFile(projectPath, project, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumbnailPath, thumbnail, 0o600); err != nil {
		t.Fatal(err)
	}
	handoff := map[string]any{
		"title": "Table", "description": "Editable furniture", "format_version": 4,
		"verification": map[string]any{"archiveImport": true},
		"artifacts": []map[string]any{
			{"path": "project.zip", "kind": "project", "mime_type": "application/zip", "sha256": digest(project), "size_bytes": len(project), "format_version": 4},
			{"path": "thumbnail.png", "kind": "thumbnail", "mime_type": "image/png", "sha256": digest(thumbnail), "size_bytes": len(thumbnail)},
		},
	}
	raw, _ := json.Marshal(handoff)
	handoffPath := filepath.Join(directory, "handoff.json")
	if err := os.WriteFile(handoffPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	prepared, err := preparePackageHandoff(handoffPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(prepared.project, project) || !bytes.Equal(prepared.thumbnail, thumbnail) ||
		prepared.category != "furniture" || prepared.formatVersion != 4 || !prepared.verifyPublishIdempotency {
		t.Fatalf("unexpected prepared package: %+v", prepared)
	}

	if err := os.WriteFile(thumbnailPath, append(thumbnail, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := preparePackageHandoff(handoffPath); err == nil {
		t.Fatal("corrupt handoff artifact was accepted")
	}
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	canvas := image.NewRGBA(image.Rect(0, 0, 4, 3))
	canvas.Set(1, 1, color.RGBA{R: 180, G: 130, B: 80, A: 255})
	if err := png.Encode(&buffer, canvas); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func testProjectZIP(t *testing.T, thumbnail []byte) []byte {
	t.Helper()
	asset := []byte("editable mesh")
	assetHash := digest(asset)
	manifest, _ := json.Marshal(map[string]any{
		"app": "cavo", "formatVersion": 4, "title": "Table",
		"assets": []map[string]any{{"hash": assetHash}},
	})
	entries := map[string][]byte{
		"manifest.json": manifest, "scene.json": []byte(`{"space3d":{}}`),
		"assets/" + assetHash: asset, "thumbnails/cover.json": []byte(`{"state":"current"}`),
		"thumbnails/cover.png": thumbnail,
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, name := range []string{"manifest.json", "scene.json", "assets/" + assetHash, "thumbnails/cover.json", "thumbnails/cover.png"} {
		part, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(entries[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
