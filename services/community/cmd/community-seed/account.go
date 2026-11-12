package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func loginSeedUser(ctx context.Context, endpoint, name, password string) (string, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "maker-cloud/community-seed", Version: "v0.1.0"}, nil)
	httpClient := &http.Client{Timeout: operationTimeout}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return "", errors.New("connect user MCP")
	}
	defer session.Close()
	arguments := map[string]any{"name": name, "password": password}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "account.login", Arguments: arguments})
	if err != nil || result.IsError {
		registered, registerErr := session.CallTool(ctx, &mcp.CallToolParams{Name: "account.register", Arguments: arguments})
		if registerErr != nil || registered.IsError {
			return "", errors.New("seed user login/register failed")
		}
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "account.login", Arguments: arguments})
	}
	if err != nil || result.IsError {
		return "", errors.New("seed user login failed")
	}
	var output struct {
		Token string `json:"token"`
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil || json.Unmarshal(raw, &output) != nil || output.Token == "" {
		return "", errors.New("seed user login returned invalid output")
	}
	return output.Token, nil
}
