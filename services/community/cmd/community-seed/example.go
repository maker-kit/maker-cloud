package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type preparedExample struct {
	slug                     string
	title                    string
	description              string
	formatVersion            int
	project                  []byte
	thumbnail                []byte
	projectSHA               string
	thumbnailSHA             string
	category                 string
	verifyPublishIdempotency bool
}

func prepareExample(ctx context.Context, directory string) (preparedExample, error) {
	metadata, err := readExampleMetadata(filepath.Join(directory, "example.json"))
	if err != nil {
		return preparedExample{}, err
	}
	project, err := archiveProject(directory)
	if err != nil {
		return preparedExample{}, err
	}
	thumbnail, err := renderCover(ctx, filepath.Join(directory, metadata.Cover))
	if err != nil {
		return preparedExample{}, err
	}
	return preparedExample{
		slug: metadata.WorkID, title: metadata.Title, description: metadata.Description,
		formatVersion: metadata.projectFormatVersion(), project: project, thumbnail: thumbnail,
		projectSHA: digest(project), thumbnailSHA: digest(thumbnail),
	}, nil
}

type exampleMetadata struct {
	WorkID      string `json:"work_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Cover       string `json:"cover"`
	Artifacts   []struct {
		Kind          string `json:"kind"`
		FormatVersion int    `json:"formatVersion"`
	} `json:"artifacts"`
}

func readExampleMetadata(path string) (exampleMetadata, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return exampleMetadata{}, err
	}
	var result exampleMetadata
	if err := json.Unmarshal(raw, &result); err != nil {
		return exampleMetadata{}, err
	}
	if result.WorkID == "" || result.Title == "" || result.Cover == "" || result.projectFormatVersion() <= 0 {
		return exampleMetadata{}, errors.New("example metadata is incomplete")
	}
	return result, nil
}

func (m exampleMetadata) projectFormatVersion() int {
	for _, artifact := range m.Artifacts {
		if artifact.Kind == "project" {
			return artifact.FormatVersion
		}
	}
	return 0
}

func archiveProject(root string) ([]byte, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, path := range paths {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		header := &zip.FileHeader{Name: filepath.ToSlash(relative), Method: zip.Deflate}
		header.SetModTime(time.Unix(0, 0).UTC())
		part, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		_, copyErr := io.Copy(part, file)
		closeErr := file.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func renderCover(ctx context.Context, cover string) ([]byte, error) {
	temporary, err := os.MkdirTemp("", "community-cover-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temporary)
	command := exec.CommandContext(ctx, "qlmanage", "-t", "-s", "1024", "-o", temporary, cover)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		return nil, errors.New("render cover with qlmanage")
	}
	return os.ReadFile(filepath.Join(temporary, filepath.Base(cover)+".png"))
}

func digest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func contentID(value preparedExample) string {
	return strings.Join([]string{value.slug, value.projectSHA, value.thumbnailSHA}, ":")
}

func (e preparedExample) validate() error {
	if e.slug == "" || e.title == "" || e.formatVersion <= 0 || len(e.project) == 0 || len(e.thumbnail) == 0 {
		return fmt.Errorf("prepared example is incomplete")
	}
	return nil
}
