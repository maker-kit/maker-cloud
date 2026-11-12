package facade

import (
	"context"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

// spyCore 是 work.Work 的间谍实现：记录调用与原始入参，自身不做业务判定。
type spyCore struct {
	mu    sync.Mutex
	calls []call
}

type call struct {
	method string
	args   []string
}

func (s *spyCore) record(method string, args ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call{method: method, args: args})
}

func (s *spyCore) Publish(_ context.Context, token string, in work.PublishInput) (work.PublishResult, error) {
	s.record("Publish", token, in.Title)
	return work.PublishResult{WorkID: "w1"}, nil
}
func (s *spyCore) List(_ context.Context, _ work.ListQuery) (work.ListResult, error) {
	s.record("List")
	return work.ListResult{}, nil
}
func (s *spyCore) Get(_ context.Context, workID string) (work.WorkDetail, error) {
	s.record("Get", workID)
	return work.WorkDetail{WorkID: workID}, nil
}
func (s *spyCore) Update(_ context.Context, token, workID string, in work.UpdateInput) (work.UpdateResult, error) {
	s.record("Update", token, workID, in.Title)
	return work.UpdateResult{WorkID: workID}, nil
}
func (s *spyCore) Delete(_ context.Context, token string, workID string) error {
	s.record("Delete", token, workID)
	return nil
}

func connectInMemory(t *rapid.T, core work.Work) (*mcp.ClientSession, func()) {
	srv := NewMCPServer(core).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect 失败: %v", err)
	}
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect 失败: %v", err)
	}
	return cs, func() { _ = cs.Close() }
}

// Feature: mvp-gallery, Property 1: 门面委派保真
func TestProperty1_FacadeDelegationFidelity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		spy := &spyCore{}
		cs, closer := connectInMemory(t, spy)
		defer closer()

		workID := rapid.StringMatching(`w-[a-z0-9]{1,8}`).Draw(t, "workID")

		_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "work.get",
			Arguments: map[string]any{"work_id": workID},
		})
		if err != nil {
			t.Fatalf("调用 tool 失败: %v", err)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()
		if len(spy.calls) != 1 {
			t.Fatalf("应恰调核一次，得 %d 次", len(spy.calls))
		}
		c := spy.calls[0]
		if c.method != "Get" || c.args[0] != workID {
			t.Fatalf("委派不保真: %+v（期望 Get %q）", c, workID)
		}
	})
}

func TestUpdateFacadeDelegatesCompleteReplacement(t *testing.T) {
	spy := &spyCore{}
	server := NewMCPServer(spy).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	_, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "work.update",
		Arguments: map[string]any{
			"token": "token", "work_id": "w-1", "title": "updated", "description": "new",
			"artifacts": []map[string]any{{"url": "cavo-object:owners/key", "kind": "thumbnail"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.calls) != 1 || spy.calls[0].method != "Update" || spy.calls[0].args[1] != "w-1" {
		t.Fatalf("calls = %+v", spy.calls)
	}
}
