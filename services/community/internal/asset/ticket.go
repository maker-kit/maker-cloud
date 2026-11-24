package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

const communityDownloadPath = "/internal/v1/community-artifact-downloads"

// TicketIssuer uses the private Community -> IoT route. The service token is
// never accepted from or returned to a public Community caller.
type TicketIssuer struct {
	apiURL string
	token  string
	client *http.Client
}

func NewTicketIssuer(apiURL, token string, timeout time.Duration) (*TicketIssuer, error) {
	return newTicketIssuer(apiURL, token, timeout, &http.Client{Timeout: timeout})
}

func newTicketIssuer(apiURL, token string, timeout time.Duration, client *http.Client) (*TicketIssuer, error) {
	parsed, err := url.Parse(strings.TrimRight(apiURL, "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("asset ticket issuer: invalid API URL")
	}
	if strings.TrimSpace(token) == "" || timeout <= 0 || client == nil {
		return nil, errors.New("asset ticket issuer: token, timeout, and client are required")
	}
	return &TicketIssuer{apiURL: strings.TrimRight(apiURL, "/"), token: token, client: client}, nil
}

func (i *TicketIssuer) IssueDownload(ctx context.Context, objectKey string) (work.DownloadTicket, error) {
	body, err := json.Marshal(struct {
		ObjectKey string `json:"object_key"`
	}{ObjectKey: objectKey})
	if err != nil {
		return work.DownloadTicket{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.apiURL+communityDownloadPath, bytes.NewReader(body))
	if err != nil {
		return work.DownloadTicket{}, err
	}
	req.Header.Set("Authorization", "Bearer "+i.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := i.client.Do(req)
	if err != nil {
		return work.DownloadTicket{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return work.DownloadTicket{}, work.ErrAssetUnavailable
	}
	var ticket work.DownloadTicket
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := decoder.Decode(&ticket); err != nil || ticket.URL == "" {
		return work.DownloadTicket{}, work.ErrAssetUnavailable
	}
	return ticket, nil
}
