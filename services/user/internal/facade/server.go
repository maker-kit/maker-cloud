// Package facade 是 user 服务的壳（薄）。
// 它起 streamable HTTP MCP server、注册账号 tool，把每个调用委派给 Account_Core。
// 壳不做任何账号业务判定——解参 → 调 core → 译结果，三步而已。核里没有一个 MCP 类型，
// 门面里没有一个账号业务分支。
package facade

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

// MCPServer 是壳。它只持有 account.Account 这个核接口，不认核的具体实现。
type MCPServer struct {
	core                  account.Account
	publicUserListEnabled bool
}

// NewMCPServer 持核构造门面。
func NewMCPServer(core account.Account, options ...Option) *MCPServer {
	server := &MCPServer{core: core}
	for _, option := range options {
		option(server)
	}
	return server
}

type Option func(*MCPServer)

// WithPublicUserList enables the dev-only account.list_public_users tool.
func WithPublicUserList() Option {
	return func(server *MCPServer) { server.publicUserListEnabled = true }
}

// TransportConfig 决定门面以明文还是 TLS 对外。差异收敛在配置、不分叉代码。
type TransportConfig struct {
	Addr     string // 监听地址，如 ":8081"
	TLS      bool   // 是否强制 TLS（公网必须 true）
	CertFile string
	KeyFile  string
}

// buildServer 构造基础 5 个 tool；dev 配置可显式增加只读公开用户列表。
// typed AddTool 自动从入/出结构体推 JSON schema、自动校验、自动把 Out 填进 StructuredContent，
// 因此每个 handler 只需「调 core → 返回结构体」，无任何样板判定。
func (s *MCPServer) buildServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "maker-cloud/user",
		Version: "v0.1.0",
	}, nil)

	mcp.AddTool(srv, &mcp.Tool{Name: "account.register", Description: "注册账号"}, s.handleRegister)
	mcp.AddTool(srv, &mcp.Tool{Name: "account.login", Description: "登录并签发 JWT"}, s.handleLogin)
	mcp.AddTool(srv, &mcp.Tool{Name: "account.get_profile", Description: "读取账号信息"}, s.handleGetProfile)
	mcp.AddTool(srv, &mcp.Tool{Name: "account.update_profile", Description: "修改账号信息"}, s.handleUpdateProfile)
	mcp.AddTool(srv, &mcp.Tool{Name: "account.verification_contract", Description: "公布验签公钥与身份契约"}, s.handleVerificationContract)
	if s.publicUserListEnabled {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "account.list_public_users",
			Description: "分页读取公开账号资料，仅用于本机 dev 管理入口",
		}, s.handleListPublicUsers)
	}

	return srv
}

// Serve 起 streamable HTTP MCP server，阻塞直至 ctx 取消或出错。
func (s *MCPServer) Serve(ctx context.Context, cfg TransportConfig) error {
	srv := s.buildServer()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, nil)

	httpSrv := &http.Server{
		Addr:    cfg.Addr,
		Handler: handler,
	}

	// ctx 取消时优雅关闭。
	go func() {
		<-ctx.Done()
		_ = httpSrv.Close()
	}()

	if cfg.TLS {
		return httpSrv.ListenAndServeTLS(cfg.CertFile, cfg.KeyFile)
	}
	return httpSrv.ListenAndServe()
}
