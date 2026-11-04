// Package userclient adapts the services/user MCP contract to admin.UserDirectory.
package userclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/admin"
)

const (
	pageSize    = 100
	maxUserRows = 10_000
)

type MCPDirectory struct {
	endpoint string
	client   *http.Client
}

func NewMCPDirectory(endpoint string) *MCPDirectory {
	return &MCPDirectory{
		endpoint: endpoint,
		client:   &http.Client{Timeout: 3 * time.Second},
	}
}

func (d *MCPDirectory) ListPublicUsers(ctx context.Context) ([]admin.PublicUser, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "maker-cloud/iot-admin", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             d.endpoint,
		HTTPClient:           d.client,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: connect user MCP", admin.ErrUnavailable)
	}
	defer session.Close()

	users := []admin.PublicUser{}
	for offset := 0; ; {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "account.list_public_users",
			Arguments: map[string]any{
				"offset": offset,
				"limit":  pageSize,
			},
		})
		if err != nil || result.IsError {
			return nil, fmt.Errorf("%w: call account.list_public_users", admin.ErrUnavailable)
		}
		var page struct {
			Users      []admin.PublicUser `json:"users"`
			Offset     int                `json:"offset"`
			Limit      int                `json:"limit"`
			HasMore    bool               `json:"has_more"`
			NextOffset int                `json:"next_offset"`
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil || json.Unmarshal(raw, &page) != nil {
			return nil, fmt.Errorf("%w: decode user MCP response", admin.ErrUnavailable)
		}
		if page.Offset != offset || page.Limit <= 0 || page.Limit > pageSize {
			return nil, fmt.Errorf("%w: invalid user page", admin.ErrUnavailable)
		}
		users = append(users, page.Users...)
		if len(users) > maxUserRows {
			return nil, fmt.Errorf("%w: user directory exceeds local admin limit", admin.ErrUnavailable)
		}
		if !page.HasMore {
			return users, nil
		}
		if page.NextOffset <= offset {
			return nil, fmt.Errorf("%w: invalid user page cursor", admin.ErrUnavailable)
		}
		offset = page.NextOffset
	}
}

var _ admin.UserDirectory = (*MCPDirectory)(nil)
