package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareCurated3DManifestVerifiesGLBAndCover(t *testing.T) {
	root := t.TempDir()
	glb := make([]byte, 12)
	copy(glb, "glTF")
	binary.LittleEndian.PutUint32(glb[4:8], 2)
	binary.LittleEndian.PutUint32(glb[8:12], uint32(len(glb)))
	cover := []byte("verified-png-cover")
	if err := os.WriteFile(filepath.Join(root, "model.glb"), glb, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cover.png"), cover, 0o600); err != nil {
		t.Fatal(err)
	}
	item := curated3DItem{
		Slug: "model", Title: "Model", Description: "Reusable model asset", Category: "figurine",
		Support: "asset", MediaKind: "model", ModelAsset: "model.glb",
		ModelSourceURL: "https://example.test/model.glb", ModelSHA256: digest(glb), ModelSizeBytes: int64(len(glb)),
		ThumbnailAsset: "cover.png", ThumbnailSourceURL: "https://example.test/cover.png", ThumbnailMimeType: "image/png",
		ThumbnailSHA256: digest(cover), ThumbnailSizeBytes: int64(len(cover)), ThumbnailWidth: 320, ThumbnailHeight: 240,
		OriginalTitle: "Original", Creator: "Creator", SourceURL: "https://example.test/model",
		LicenseID: "CC0-1.0", LicenseName: "CC0 1.0 Universal",
		LicenseURL:   "https://creativecommons.org/publicdomain/zero/1.0/legalcode",
		DownloadedAt: "2026-11-13", Modifications: "None",
	}
	manifest := curated3DManifest{Version: 1, Name: "Models", DownloadedAt: "2026-11-13", SourceCollection: "https://example.test", Items: []curated3DItem{item}}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "manifest.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	oldInspect := inspectImageFile
	inspectImageFile = func(string) (int, int, string, error) { return 320, 240, "png", nil }
	t.Cleanup(func() { inspectImageFile = oldInspect })
	prepared, err := prepareCurated3DManifest(path, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared) != 1 || string(prepared[0].model[:4]) != "glTF" || string(prepared[0].thumbnail) != string(cover) {
		t.Fatalf("prepared = %+v", prepared)
	}
}

func TestValidGLBRejectsWrongDeclaredLength(t *testing.T) {
	body := make([]byte, 12)
	copy(body, "glTF")
	binary.LittleEndian.PutUint32(body[4:8], 2)
	binary.LittleEndian.PutUint32(body[8:12], 99)
	if validGLB(body) {
		t.Fatal("invalid GLB length accepted")
	}
}
