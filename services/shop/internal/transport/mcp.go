package transport

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/shop/internal/catalog"
)

type listInput struct {
	Category string `json:"category,omitempty" jsonschema:"module/engraver/cutter/accessory，省略表示全部"`
	Limit    int    `json:"limit" jsonschema:"1 到 100"`
	Offset   int    `json:"offset" jsonschema:"从 0 开始"`
}

type getInput struct {
	ID string `json:"id" jsonschema:"商品 ID"`
}

func MCPHandler(store *catalog.Store) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "maker-cloud/shop", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "product.list", Description: "列出演示激光器商品目录，可按类别过滤。"},
		func(_ context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, catalog.ListResult, error) {
			result, err := store.List(catalog.ListQuery{Category: input.Category, Limit: input.Limit, Offset: input.Offset})
			return toolResult(result, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "product.get", Description: "按 ID 查看一个演示商品详情。"},
		func(_ context.Context, _ *mcp.CallToolRequest, input getInput) (*mcp.CallToolResult, catalog.Product, error) {
			result, err := store.Get(input.ID)
			return toolResult(result, err)
		})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func toolResult[T any](value T, err error) (*mcp.CallToolResult, T, error) {
	if err == nil {
		return nil, value, nil
	}
	code := "invalid_argument"
	if errors.Is(err, catalog.ErrNotFound) {
		code = "not_found"
	}
	var zero T
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code}}}, zero, nil
}
