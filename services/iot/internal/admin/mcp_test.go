package admin

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAdminMCPExposesApplicationCapabilities(t *testing.T) {
	server := newMCPServer(NewService(&cloudFake{}, nil))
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
	want := map[string]bool{
		"admin.snapshot": true, "admin.bind_device": true,
		"admin.put_grant": true, "admin.revoke_grant": true,
		"admin.list_users": true, "admin.get_user": true,
		"admin.list_onboarding_devices": true, "admin.get_onboarding_device": true,
		"admin.list_device_bindings": true, "admin.get_device_binding": true,
	}
	for _, tool := range tools.Tools {
		delete(want, tool.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing tools: %v", want)
	}
}
