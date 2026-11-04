package facade

import (
	"context"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

// spyCore 是 account.Account 的间谍实现：记录每次调用与原始入参，自身不做任何业务判定。
// 用它验证门面「恰调一次 + 入参原样透传」。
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

func (s *spyCore) Register(_ context.Context, name, password string) (account.RegisterResult, error) {
	s.record("Register", name, password)
	return account.RegisterResult{UserID: "u-" + name}, nil
}
func (s *spyCore) Login(_ context.Context, name, password string) (account.LoginResult, error) {
	s.record("Login", name, password)
	return account.LoginResult{UserID: "u-" + name, Token: "tok"}, nil
}
func (s *spyCore) GetProfile(_ context.Context, token string) (account.Profile, error) {
	s.record("GetProfile", token)
	return account.Profile{UserID: "u", Name: "n"}, nil
}
func (s *spyCore) UpdateProfile(_ context.Context, token string, patch account.ProfilePatch) (account.Profile, error) {
	dn := ""
	if patch.DisplayName != nil {
		dn = *patch.DisplayName
	}
	s.record("UpdateProfile", token, dn)
	return account.Profile{UserID: "u", Name: "n", DisplayName: dn}, nil
}
func (s *spyCore) ListPublicUsers(_ context.Context, offset, limit int) (account.PublicUserPage, error) {
	s.record("ListPublicUsers")
	return account.PublicUserPage{Users: []account.Profile{}, Offset: offset, Limit: limit}, nil
}
func (s *spyCore) VerificationContract(_ context.Context) (account.Contract, error) {
	s.record("VerificationContract")
	return account.Contract{Algorithm: "EdDSA", PublicKey: "pk", UserIDClaim: "sub"}, nil
}

// connectInMemory 起门面 server，用 in-memory transport 接一个 client，返回 client session。
func connectInMemory(t *rapid.T, core account.Account) (*mcp.ClientSession, func()) {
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

// Feature: mvp-account, Property 1: 门面委派保真
func TestProperty1_FacadeDelegationFidelity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		spy := &spyCore{}
		cs, closer := connectInMemory(t, spy)
		defer closer()

		name := rapid.StringMatching(`[a-z]{1,10}`).Draw(t, "name")
		pw := rapid.StringMatching(`[a-z]{1,10}`).Draw(t, "pw")

		_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "account.register",
			Arguments: map[string]any{"name": name, "password": pw},
		})
		if err != nil {
			t.Fatalf("调用 tool 失败: %v", err)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()
		// 恰调一次 Register，入参原样透传。
		if len(spy.calls) != 1 {
			t.Fatalf("应恰调核一次，得 %d 次", len(spy.calls))
		}
		c := spy.calls[0]
		if c.method != "Register" || c.args[0] != name || c.args[1] != pw {
			t.Fatalf("委派不保真: %+v（期望 Register %q %q）", c, name, pw)
		}
	})
}
