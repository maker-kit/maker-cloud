package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type packageHandoff struct {
	Title         string `json:"title"`
	Description   string `json:"description"`
	FormatVersion int    `json:"format_version"`
	Artifacts     []struct {
		Path          string `json:"path"`
		Kind          string `json:"kind"`
		MimeType      string `json:"mime_type"`
		SHA256        string `json:"sha256"`
		SizeBytes     int    `json:"size_bytes"`
		FormatVersion int    `json:"format_version"`
	} `json:"artifacts"`
}

func preparePackageHandoff(path string) (preparedExample, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return preparedExample{}, err
	}
	var handoff packageHandoff
	if err := json.Unmarshal(raw, &handoff); err != nil {
		return preparedExample{}, err
	}
	if strings.TrimSpace(handoff.Title) == "" || strings.TrimSpace(handoff.Description) == "" || handoff.FormatVersion <= 0 || len(handoff.Artifacts) != 2 {
		return preparedExample{}, errors.New("package handoff is incomplete")
	}
	var project, thumbnail []byte
	for _, artifact := range handoff.Artifacts {
		artifactPath := artifact.Path
		if !filepath.IsAbs(artifactPath) {
			artifactPath = filepath.Join(filepath.Dir(path), artifactPath)
		}
		body, err := os.ReadFile(artifactPath)
		if err != nil {
			return preparedExample{}, err
		}
		if len(body) != artifact.SizeBytes || digest(body) != artifact.SHA256 {
			return preparedExample{}, fmt.Errorf("%s artifact does not match its handoff", artifact.Kind)
		}
		switch artifact.Kind {
		case "project":
			if project != nil || artifact.MimeType != "application/zip" || artifact.FormatVersion != handoff.FormatVersion {
				return preparedExample{}, errors.New("package project contract is invalid")
			}
			project = body
		case "thumbnail":
			if thumbnail != nil || artifact.MimeType != "image/png" || artifact.FormatVersion != 0 {
				return preparedExample{}, errors.New("package thumbnail contract is invalid")
			}
			thumbnail = body
		default:
			return preparedExample{}, errors.New("package handoff contains an unexpected artifact")
		}
	}
	if err := verifyExportedProject(project, thumbnail, handoff.Title, handoff.FormatVersion); err != nil {
		return preparedExample{}, err
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil || format != "png" || config.Width <= 0 || config.Height <= 0 {
		return preparedExample{}, errors.New("package thumbnail is not a decodable PNG")
	}
	projectSHA := digest(project)
	return preparedExample{
		slug: "exported-package-" + projectSHA[:12], title: handoff.Title, description: handoff.Description,
		formatVersion: handoff.FormatVersion, project: project, thumbnail: thumbnail,
		projectSHA: projectSHA, thumbnailSHA: digest(thumbnail), category: "furniture", verifyPublishIdempotency: true,
	}, nil
}

func verifyExportedProject(project, thumbnail []byte, title string, formatVersion int) error {
	reader, err := zip.NewReader(bytes.NewReader(project), int64(len(project)))
	if err != nil {
		return errors.New("package project is not a valid ZIP")
	}
	entries := make(map[string][]byte, len(reader.File))
	for _, file := range reader.File {
		clean := filepath.ToSlash(filepath.Clean(file.Name))
		if clean != file.Name || strings.Contains(file.Name, "\\") || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || file.FileInfo().IsDir() {
			return errors.New("package project contains an unsafe ZIP entry")
		}
		if _, exists := entries[clean]; exists {
			return errors.New("package project repeats a ZIP entry")
		}
		opened, err := file.Open()
		if err != nil {
			return err
		}
		body, readErr := io.ReadAll(io.LimitReader(opened, (64<<20)+1))
		closeErr := opened.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if len(body) > 64<<20 {
			return errors.New("package project contains an oversized ZIP entry")
		}
		entries[clean] = body
	}
	var manifest struct {
		FormatVersion int    `json:"formatVersion"`
		Title         string `json:"title"`
		Assets        []struct {
			Hash string `json:"hash"`
		} `json:"assets"`
	}
	if json.Unmarshal(entries["manifest.json"], &manifest) != nil || manifest.FormatVersion != formatVersion || manifest.Title != title || len(manifest.Assets) == 0 {
		return errors.New("package manifest does not match the handoff")
	}
	if len(entries["scene.json"]) == 0 || !bytes.Equal(entries["thumbnails/cover.png"], thumbnail) || len(entries["thumbnails/cover.json"]) == 0 {
		return errors.New("package project lacks its scene or canonical cover")
	}
	for _, asset := range manifest.Assets {
		body, ok := entries["assets/"+asset.Hash]
		if !ok || digest(body) != asset.Hash {
			return fmt.Errorf("package project asset %s is missing or corrupt", asset.Hash)
		}
	}
	return nil
}
