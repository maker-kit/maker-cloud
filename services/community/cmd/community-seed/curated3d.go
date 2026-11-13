package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxCuratedModelBytes = 32 << 20
	maxCuratedCoverBytes = 8 << 20
)

type curated3DManifest struct {
	Version          int             `json:"version"`
	Name             string          `json:"name"`
	DownloadedAt     string          `json:"downloaded_at"`
	SourceCollection string          `json:"source_collection"`
	Items            []curated3DItem `json:"items"`
}

type curated3DItem struct {
	Slug               string `json:"slug"`
	Title              string `json:"title"`
	Description        string `json:"description"`
	Category           string `json:"category"`
	Support            string `json:"support"`
	MediaKind          string `json:"media_kind"`
	ModelAsset         string `json:"model_asset"`
	ModelSourceURL     string `json:"model_source_url"`
	ModelSHA256        string `json:"model_sha256"`
	ModelSizeBytes     int64  `json:"model_size_bytes"`
	ThumbnailAsset     string `json:"thumbnail_asset"`
	ThumbnailSourceURL string `json:"thumbnail_source_url"`
	ThumbnailMimeType  string `json:"thumbnail_mime_type"`
	ThumbnailSHA256    string `json:"thumbnail_sha256"`
	ThumbnailSizeBytes int64  `json:"thumbnail_size_bytes"`
	ThumbnailWidth     int    `json:"thumbnail_width"`
	ThumbnailHeight    int    `json:"thumbnail_height"`
	OriginalTitle      string `json:"original_title"`
	Creator            string `json:"creator"`
	SourceURL          string `json:"source_url"`
	LicenseID          string `json:"license_id"`
	LicenseName        string `json:"license_name"`
	LicenseURL         string `json:"license_url"`
	DownloadedAt       string `json:"downloaded_at"`
	Modifications      string `json:"modifications"`
}

type preparedCurated3D struct {
	curated3DItem
	model     []byte
	thumbnail []byte
}

func prepareCurated3DManifest(path, assetRoot string) ([]preparedCurated3D, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var manifest curated3DManifest
	if err := decoder.Decode(&manifest); err != nil {
		return nil, err
	}
	if manifest.Version != 1 || strings.TrimSpace(manifest.Name) == "" || strings.TrimSpace(manifest.DownloadedAt) == "" ||
		strings.TrimSpace(manifest.SourceCollection) == "" || len(manifest.Items) == 0 {
		return nil, errors.New("3D manifest header is incomplete")
	}
	if assetRoot == "" {
		assetRoot = filepath.Join(filepath.Dir(path), "assets")
	}
	seen := map[string]bool{}
	result := make([]preparedCurated3D, 0, len(manifest.Items))
	for index, item := range manifest.Items {
		if err := validateCurated3DItem(item); err != nil {
			return nil, fmt.Errorf("item %d: %w", index, err)
		}
		if seen[item.Slug] {
			return nil, fmt.Errorf("item %d: duplicate slug", index)
		}
		seen[item.Slug] = true
		model, err := readCurated3DAsset(assetRoot, item.ModelAsset, maxCuratedModelBytes)
		if err != nil {
			return nil, fmt.Errorf("item %d model: %w", index, err)
		}
		if int64(len(model)) != item.ModelSizeBytes || digest(model) != item.ModelSHA256 || !validGLB(model) {
			return nil, fmt.Errorf("item %d: invalid GLB metadata or bytes", index)
		}
		thumbnail, err := readCurated3DAsset(assetRoot, item.ThumbnailAsset, maxCuratedCoverBytes)
		if err != nil {
			return nil, fmt.Errorf("item %d thumbnail: %w", index, err)
		}
		if int64(len(thumbnail)) != item.ThumbnailSizeBytes || digest(thumbnail) != item.ThumbnailSHA256 {
			return nil, fmt.Errorf("item %d: invalid thumbnail metadata or bytes", index)
		}
		temporary, err := os.CreateTemp("", "community-3d-cover-*")
		if err != nil {
			return nil, err
		}
		name := temporary.Name()
		if _, err := temporary.Write(thumbnail); err != nil {
			temporary.Close()
			os.Remove(name)
			return nil, err
		}
		temporary.Close()
		width, height, format, inspectErr := inspectImageFile(name)
		os.Remove(name)
		if inspectErr != nil || width != item.ThumbnailWidth || height != item.ThumbnailHeight ||
			(format == "jpeg" && item.ThumbnailMimeType != "image/jpeg") || (format == "png" && item.ThumbnailMimeType != "image/png") {
			return nil, fmt.Errorf("item %d: thumbnail decode mismatch", index)
		}
		result = append(result, preparedCurated3D{curated3DItem: item, model: model, thumbnail: thumbnail})
	}
	return result, nil
}

func validateCurated3DItem(item curated3DItem) error {
	required := []string{item.Slug, item.Title, item.Description, item.Category, item.ModelAsset, item.ModelSourceURL,
		item.ModelSHA256, item.ThumbnailAsset, item.ThumbnailSourceURL, item.ThumbnailMimeType, item.ThumbnailSHA256,
		item.OriginalTitle, item.Creator, item.SourceURL, item.LicenseID, item.LicenseName, item.LicenseURL,
		item.DownloadedAt, item.Modifications}
	for _, value := range required {
		if strings.TrimSpace(value) == "" {
			return errors.New("required metadata is missing")
		}
	}
	if item.Support != "asset" || item.MediaKind != "model" ||
		(item.Category != "toy" && item.Category != "figurine" && item.Category != "decor") {
		return errors.New("3D item classification is invalid")
	}
	if item.ThumbnailMimeType != "image/jpeg" && item.ThumbnailMimeType != "image/png" {
		return errors.New("unsupported thumbnail MIME")
	}
	if len(item.ModelSHA256) != 64 || len(item.ThumbnailSHA256) != 64 || item.ModelSizeBytes <= 0 ||
		item.ThumbnailSizeBytes <= 0 || item.ThumbnailWidth <= 0 || item.ThumbnailHeight <= 0 {
		return errors.New("invalid 3D asset metadata")
	}
	for _, raw := range []string{item.ModelSourceURL, item.ThumbnailSourceURL, item.SourceURL, item.LicenseURL} {
		if !isHTTPSURL(raw) {
			return errors.New("source and license URLs must use HTTPS")
		}
	}
	return nil
}

func readCurated3DAsset(root, relative string, limit int64) ([]byte, error) {
	path, err := resolveCuratedAsset(root, relative)
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || int64(len(body)) > limit {
		return nil, errors.New("asset size is invalid")
	}
	return body, nil
}

func validGLB(body []byte) bool {
	return len(body) >= 12 && string(body[:4]) == "glTF" && binary.LittleEndian.Uint32(body[4:8]) == 2 &&
		binary.LittleEndian.Uint32(body[8:12]) == uint32(len(body))
}
