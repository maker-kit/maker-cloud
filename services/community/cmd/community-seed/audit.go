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
)

const maxAuditObjectBytes = 64 << 20

type communityAudit struct {
	Works             int
	GetOK             int
	Projects          int
	Thumbnails        int
	MissingThumbnails int
	StableReadable    int
	MetadataVerified  int
	DecodedThumbnails int
	ExternalRefs      int
	HasWorkUpdate     bool
}

func (c *seedClient) printAudit(ctx context.Context) error {
	audit, err := c.audit(ctx)
	if err != nil {
		return err
	}
	fmt.Printf(
		"community-seed: audit works=%d get_ok=%d projects=%d thumbnails=%d missing_thumbnails=%d stable_readable=%d metadata_verified=%d decoded_thumbnails=%d external_refs=%d work_update=%t\n",
		audit.Works, audit.GetOK, audit.Projects, audit.Thumbnails, audit.MissingThumbnails,
		audit.StableReadable, audit.MetadataVerified, audit.DecodedThumbnails, audit.ExternalRefs, audit.HasWorkUpdate,
	)
	return nil
}

func (c *seedClient) audit(ctx context.Context) (communityAudit, error) {
	var result communityAudit
	tools, err := c.session.ListTools(ctx, nil)
	if err != nil {
		return result, errors.New("list tools failed")
	}
	for _, tool := range tools.Tools {
		if tool.Name == "work.update" {
			result.HasWorkUpdate = true
		}
	}
	items, err := c.listAll(ctx)
	if err != nil {
		return result, err
	}
	result.Works = len(items)
	for _, item := range items {
		detail, err := c.get(ctx, item.WorkID)
		if err != nil {
			return result, err
		}
		result.GetOK++
		hasThumbnail := false
		for _, artifact := range detail.Artifacts {
			switch artifact.Kind {
			case "project":
				result.Projects++
			case "thumbnail":
				result.Thumbnails++
				hasThumbnail = true
			}
			objectKey, stable := strings.CutPrefix(artifact.URL, "cavo-object:")
			if !stable {
				result.ExternalRefs++
				continue
			}
			body, err := c.download(ctx, objectKey)
			if err != nil {
				return result, fmt.Errorf("download %s artifact: %w", artifact.Kind, err)
			}
			result.StableReadable++
			verified := false
			if artifact.SizeBytes != nil {
				if int64(len(body)) != *artifact.SizeBytes {
					return result, fmt.Errorf("%s artifact size mismatch", artifact.Kind)
				}
				verified = true
			}
			if artifact.SHA256 != "" {
				if digest(body) != artifact.SHA256 {
					return result, fmt.Errorf("%s artifact digest mismatch", artifact.Kind)
				}
				verified = true
			}
			if verified {
				result.MetadataVerified++
			}
			if artifact.Kind == "thumbnail" {
				if err := inspectImageBytes(body); err != nil {
					return result, errors.New("thumbnail decode failed")
				}
				result.DecodedThumbnails++
			}
		}
		if !hasThumbnail {
			result.MissingThumbnails++
		}
	}
	return result, nil
}

func (c *seedClient) download(ctx context.Context, objectKey string) ([]byte, error) {
	if strings.TrimSpace(objectKey) == "" {
		return nil, errors.New("empty object key")
	}
	payload, _ := json.Marshal(map[string]string{"object_key": objectKey})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.assetAPI+"/v1/files/downloads", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Iot-Owner-Id", c.owner)
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download ticket returned HTTP %d", response.StatusCode)
	}
	var ticket struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&ticket); err != nil ||
		ticket.URL == "" || (ticket.Method != "" && ticket.Method != http.MethodGet) {
		return nil, errors.New("invalid download ticket")
	}
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, ticket.URL, nil)
	if err != nil {
		return nil, err
	}
	for name, value := range ticket.Headers {
		get.Header.Set(name, value)
	}
	download, err := c.http.Do(get)
	if err != nil {
		return nil, err
	}
	defer download.Body.Close()
	if download.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("object download returned HTTP %d", download.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(download.Body, maxAuditObjectBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxAuditObjectBytes {
		return nil, errors.New("object exceeds audit size limit")
	}
	return body, nil
}
