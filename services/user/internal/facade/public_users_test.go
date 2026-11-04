package facade

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPublicUserListToolIsExplicitlyDevEnabled(t *testing.T) {
	spy := &spyCore{}
	server := NewMCPServer(spy, WithPublicUserList()).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "account.list_public_users",
		Arguments: map[string]any{
			"offset": 0,
			"limit":  25,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("tool failed: %+v", result.Content)
	}
	if len(spy.calls) != 1 || spy.calls[0].method != "ListPublicUsers" {
		t.Fatalf("calls = %+v", spy.calls)
	}
}

func TestPublicUserListToolDisabledByDefault(t *testing.T) {
	server := NewMCPServer(&spyCore{}).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "account.list_public_users" {
			t.Fatal("public user list unexpectedly enabled")
		}
	}
}
