package asset

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

const objectPrefix = "cavo-object:"

// Inspector reuses the existing owner-scoped file ticket API and verifies actual bytes.
type Inspector struct {
	apiURL string
	owner  string
	client *http.Client
}

func NewInspector(apiURL, owner string, timeout time.Duration) (*Inspector, error) {
	return newInspector(apiURL, owner, timeout, &http.Client{Timeout: timeout})
}

func newInspector(apiURL, owner string, timeout time.Duration, client *http.Client) (*Inspector, error) {
	parsed, err := url.Parse(strings.TrimRight(apiURL, "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("asset inspector: invalid API URL")
	}
	if strings.TrimSpace(owner) == "" || timeout <= 0 {
		return nil, errors.New("asset inspector: owner and timeout are required")
	}
	return &Inspector{
		apiURL: strings.TrimRight(apiURL, "/"), owner: owner,
		client: client,
	}, nil
}

func (i *Inspector) Inspect(ctx context.Context, artifact work.ArtifactRef) error {
	objectKey, ok := strings.CutPrefix(artifact.URL, objectPrefix)
	if !ok || objectKey == "" || artifact.SizeBytes == nil || *artifact.SizeBytes <= 0 {
		return work.ErrAssetUnavailable
	}
	ticketURL, err := i.downloadTicket(ctx, objectKey)
	if err != nil {
		return work.ErrAssetUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ticketURL, nil)
	if err != nil {
		return work.ErrAssetUnavailable
	}
	resp, err := i.client.Do(req)
	if err != nil {
		return work.ErrAssetUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !sameMediaType(resp.Header.Get("Content-Type"), artifact.MimeType) {
		return work.ErrAssetUnavailable
	}
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(resp.Body, *artifact.SizeBytes+1))
	if err != nil || written != *artifact.SizeBytes || hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		return work.ErrAssetUnavailable
	}
	return nil
}

func (i *Inspector) downloadTicket(ctx context.Context, objectKey string) (string, error) {
	body, err := json.Marshal(struct {
		ObjectKey string `json:"object_key"`
	}{ObjectKey: objectKey})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.apiURL+"/v1/files/downloads", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Iot-Owner-Id", i.owner)
	resp, err := i.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("asset ticket returned HTTP %d", resp.StatusCode)
	}
	var ticket struct {
		URL string `json:"url"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := decoder.Decode(&ticket); err != nil || ticket.URL == "" {
		return "", errors.New("asset ticket response is invalid")
	}
	return ticket.URL, nil
}

func sameMediaType(actual, expected string) bool {
	actualType, _, actualErr := mime.ParseMediaType(actual)
	expectedType, _, expectedErr := mime.ParseMediaType(expected)
	return actualErr == nil && expectedErr == nil && actualType == expectedType
}
