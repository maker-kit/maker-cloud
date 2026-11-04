package userclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listInput struct {
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

type publicUser struct {
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type listOutput struct {
	Users      []publicUser `json:"users"`
	Offset     int          `json:"offset"`
	Limit      int          `json:"limit"`
	HasMore    bool         `json:"has_more"`
	NextOffset int          `json:"next_offset"`
}

func TestMCPDirectoryReadsPublicFields(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "user-test", Version: "0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "account.list_public_users"},
		func(_ context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, listOutput, error) {
			return nil, listOutput{
				Users:      []publicUser{{UserID: "user-a", Name: "alice", DisplayName: "Alice"}},
				Offset:     in.Offset,
				Limit:      in.Limit,
				HasMore:    false,
				NextOffset: in.Offset + 1,
			}, nil
		})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	directory := NewMCPDirectory("http://user.test/mcp")
	directory.client = &http.Client{Transport: handlerTransport{handler: handler}}
	users, err := directory.ListPublicUsers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].UserID != "user-a" || users[0].Name != "alice" {
		t.Fatalf("users = %+v", users)
	}
}

type handlerTransport struct {
	handler http.Handler
}

func (t handlerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	t.handler.ServeHTTP(recorder, request)
	return recorder.Result(), nil
}
