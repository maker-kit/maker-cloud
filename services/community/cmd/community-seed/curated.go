package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const maxCuratedAssetBytes = 4 << 20

var inspectImageFile = inspectImage

type curatedManifest struct {
	Version           int           `json:"version"`
	Name              string        `json:"name"`
	DownloadedAt      string        `json:"downloaded_at"`
	SourceInstitution string        `json:"source_institution"`
	Items             []curatedItem `json:"items"`
}

type curatedItem struct {
	Slug           string `json:"slug"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Category       string `json:"category"`
	Support        string `json:"support"`
	MediaKind      string `json:"media_kind"`
	Asset          string `json:"asset"`
	MimeType       string `json:"mime_type"`
	SHA256         string `json:"sha256"`
	SizeBytes      int64  `json:"size_bytes"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	OriginalTitle  string `json:"original_title"`
	Creator        string `json:"creator"`
	CreationDate   string `json:"creation_date"`
	SourceURL      string `json:"source_url"`
	LicenseID      string `json:"license_id"`
	LicenseName    string `json:"license_name"`
	LicenseURL     string `json:"license_url"`
	LicenseVersion string `json:"license_version"`
	DownloadedAt   string `json:"downloaded_at"`
	Modifications  string `json:"modifications"`
}

type preparedCurated struct {
	curatedItem
	body []byte
}

func prepareCuratedManifest(path string) ([]preparedCurated, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var manifest curatedManifest
	if err := decoder.Decode(&manifest); err != nil {
		return nil, err
	}
	if manifest.Version != 1 || strings.TrimSpace(manifest.Name) == "" ||
		strings.TrimSpace(manifest.DownloadedAt) == "" || strings.TrimSpace(manifest.SourceInstitution) == "" ||
		len(manifest.Items) == 0 {
		return nil, errors.New("manifest header is incomplete")
	}

	base := filepath.Dir(path)
	seenSlugs := make(map[string]struct{}, len(manifest.Items))
	seenTitles := make(map[string]struct{}, len(manifest.Items))
	seenSources := make(map[string]struct{}, len(manifest.Items))
	result := make([]preparedCurated, 0, len(manifest.Items))
	for index, item := range manifest.Items {
		if err := validateCuratedItem(item); err != nil {
			return nil, fmt.Errorf("item %d: %w", index, err)
		}
		if _, exists := seenSlugs[item.Slug]; exists {
			return nil, fmt.Errorf("item %d: duplicate slug", index)
		}
		if _, exists := seenTitles[item.Title]; exists {
			return nil, fmt.Errorf("item %d: duplicate title", index)
		}
		if _, exists := seenSources[item.SourceURL]; exists {
			return nil, fmt.Errorf("item %d: duplicate source", index)
		}
		seenSlugs[item.Slug], seenTitles[item.Title], seenSources[item.SourceURL] = struct{}{}, struct{}{}, struct{}{}

		assetPath, err := resolveCuratedAsset(base, item.Asset)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", index, err)
		}
		body, err := os.ReadFile(assetPath)
		if err != nil {
			return nil, fmt.Errorf("item %d: read asset: %w", index, err)
		}
		if len(body) == 0 || len(body) > maxCuratedAssetBytes || int64(len(body)) != item.SizeBytes {
			return nil, fmt.Errorf("item %d: invalid asset size", index)
		}
		if digest(body) != item.SHA256 {
			return nil, fmt.Errorf("item %d: asset digest mismatch", index)
		}
		width, height, format, err := inspectImageFile(assetPath)
		if err != nil {
			return nil, fmt.Errorf("item %d: decode asset: %w", index, err)
		}
		if (format == "jpeg" && item.MimeType != "image/jpeg") || (format == "png" && item.MimeType != "image/png") ||
			(format != "jpeg" && format != "png") {
			return nil, fmt.Errorf("item %d: decoded format does not match MIME", index)
		}
		if width != item.Width || height != item.Height {
			return nil, fmt.Errorf("item %d: decoded dimensions do not match manifest", index)
		}
		result = append(result, preparedCurated{curatedItem: item, body: body})
	}
	return result, nil
}

func validateCuratedItem(item curatedItem) error {
	required := []string{
		item.Slug, item.Title, item.Description, item.Category, item.Asset, item.MimeType,
		item.SHA256, item.OriginalTitle, item.Creator, item.CreationDate, item.SourceURL,
		item.LicenseID, item.LicenseName, item.LicenseURL, item.LicenseVersion,
		item.DownloadedAt, item.Modifications,
	}
	for _, value := range required {
		if strings.TrimSpace(value) == "" {
			return errors.New("required metadata is missing")
		}
	}
	if item.Support != "inspiration" || item.MediaKind != "image" {
		return errors.New("curated item must be an inspiration image")
	}
	if _, err := curatedPublicCategory(item.Category); err != nil {
		return err
	}
	if item.MimeType != "image/jpeg" && item.MimeType != "image/png" {
		return errors.New("unsupported asset MIME")
	}
	if len(item.SHA256) != 64 || strings.ToLower(item.SHA256) != item.SHA256 || item.SizeBytes <= 0 || item.Width <= 0 || item.Height <= 0 {
		return errors.New("invalid asset metadata")
	}
	if !isHTTPSURL(item.SourceURL) || !isHTTPSURL(item.LicenseURL) {
		return errors.New("source and license URLs must use HTTPS")
	}
	return nil
}

func curatedPublicCategory(value string) (string, error) {
	switch value {
	case "ornament":
		return "nameplate", nil
	case "pattern", "glass", "furniture":
		return value, nil
	default:
		return "", errors.New("unsupported curated category")
	}
}

func resolveCuratedAsset(base, relative string) (string, error) {
	if filepath.IsAbs(relative) {
		return "", errors.New("asset path must be relative")
	}
	clean := filepath.Clean(relative)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("asset path escapes manifest directory")
	}
	return filepath.Join(base, clean), nil
}

func isHTTPSURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}

func inspectImage(path string) (int, int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "sips", "-g", "format", "-g", "pixelWidth", "-g", "pixelHeight", path)
	output, err := command.Output()
	if err != nil {
		return 0, 0, "", errors.New("inspect image with sips")
	}
	var format string
	var width, height int
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "format: "):
			format = strings.TrimSpace(strings.TrimPrefix(line, "format: "))
		case strings.HasPrefix(line, "pixelWidth: "):
			width, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "pixelWidth: ")))
		case strings.HasPrefix(line, "pixelHeight: "):
			height, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "pixelHeight: ")))
		}
	}
	if format == "" || width <= 0 || height <= 0 {
		return 0, 0, "", errors.New("invalid image metadata")
	}

	temporary, err := os.MkdirTemp("", "community-curated-decode-")
	if err != nil {
		return 0, 0, "", err
	}
	defer os.RemoveAll(temporary)
	decode := exec.CommandContext(ctx, "sips", "-s", "format", "png", path, "--out", filepath.Join(temporary, "decoded.png"))
	decode.Stdout = io.Discard
	decode.Stderr = io.Discard
	if err := decode.Run(); err != nil {
		return 0, 0, "", errors.New("fully decode image with sips")
	}
	return width, height, format, nil
}

func inspectImageBytes(body []byte) error {
	temporary, err := os.CreateTemp("", "community-curated-audit-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if _, err := temporary.Write(body); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	_, _, _, err = inspectImage(name)
	return err
}
