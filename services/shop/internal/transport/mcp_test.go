package transport

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/shop/internal/catalog"
)

func TestMCPToolsListAndGet(t *testing.T) {
	store, err := catalog.Load("../../catalog/products.json")
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test-shop", Version: "0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "product.list"},
		func(_ context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, catalog.ListResult, error) {
			return toolResult(store.List(catalog.ListQuery{Category: input.Category, Limit: input.Limit, Offset: input.Offset}))
		})
	mcp.AddTool(server, &mcp.Tool{Name: "product.get"},
		func(_ context.Context, _ *mcp.CallToolRequest, input getInput) (*mcp.CallToolResult, catalog.Product, error) {
			return toolResult(store.Get(input.ID))
		})
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "product.list", Arguments: map[string]any{"limit": 20, "offset": 0}})
	if err != nil || list.IsError {
		t.Fatalf("product.list = %+v err=%v", list, err)
	}
	missing, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "product.get", Arguments: map[string]any{"id": "missing"}})
	if err != nil || !missing.IsError {
		t.Fatalf("product.get missing = %+v err=%v", missing, err)
	}
}
