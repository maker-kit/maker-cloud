// Package facade 是 community 服务的壳（薄）。
// 起 streamable HTTP MCP server、注册 work.* tool，把调用委派给 Work_Core。
// 壳不做任何作品业务判定（不验签、不比对发布者、不判定作品存在）——解参 → 调 core → 译结果。
package facade

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

type MCPServer struct {
	core work.Work
}

func NewMCPServer(core work.Work) *MCPServer {
	return &MCPServer{core: core}
}

type TransportConfig struct {
	Addr     string
	TLS      bool
	CertFile string
	KeyFile  string
}

func (s *MCPServer) buildServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "maker-cloud/community",
		Version: "v0.1.0",
	}, nil)

	mcp.AddTool(srv, &mcp.Tool{Name: "work.publish", Description: "发布作品"}, s.handlePublish)
	mcp.AddTool(srv, &mcp.Tool{Name: "work.list", Description: "检索作品列表"}, s.handleList)
	mcp.AddTool(srv, &mcp.Tool{Name: "work.get", Description: "查看作品详情"}, s.handleGet)
	mcp.AddTool(srv, &mcp.Tool{Name: "work.artifact_download", Description: "读取已发布作品的登记产物"}, s.handleArtifactDownload)
	mcp.AddTool(srv, &mcp.Tool{Name: "work.update", Description: "更新自己发布的作品"}, s.handleUpdate)
	mcp.AddTool(srv, &mcp.Tool{Name: "work.delete", Description: "删除自己发布的作品"}, s.handleDelete)

	return srv
}

func (s *MCPServer) Serve(ctx context.Context, cfg TransportConfig) error {
	srv := s.buildServer()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})
	mux.Handle("/", handler)

	httpSrv := &http.Server{Addr: cfg.Addr, Handler: mux}
	go func() {
		<-ctx.Done()
		_ = httpSrv.Close()
	}()

	if cfg.TLS {
		return httpSrv.ListenAndServeTLS(cfg.CertFile, cfg.KeyFile)
	}
	return httpSrv.ListenAndServe()
}
