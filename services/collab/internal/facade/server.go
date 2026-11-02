// Package facade 是 collab 服务的薄壳：注册 3 个 MCP tool，并把调用委派给 Sync_Core。
// 验签、字段校验、归属与版本裁决全部留在核内。
package facade

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
)

type MCPServer struct {
	core syncobj.Sync
}

// maxSafeMCPVersion is the largest integer that survives the MCP SDK's
// map[string]any JSON validation path without losing float64 precision.
const maxSafeMCPVersion = int64(1<<53 - 1)

func NewMCPServer(core syncobj.Sync) *MCPServer {
	return &MCPServer{core: core}
}

type TransportConfig struct {
	Addr     string
	TLS      bool
	CertFile string
	KeyFile  string
}

const shutdownTimeout = 10 * time.Second

func (s *MCPServer) buildServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "maker-cloud/collab",
		Version: "v0.1.0",
	}, nil)

	pushInput := schemaWithBase64Bytes[pushIn]("data")
	limitVersionMaximum(pushInput, "base_version")
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "sync.push",
		Description:  "推送同步对象变更",
		InputSchema:  pushInput,
		OutputSchema: versionLimitedSchema[pushOut]("version", "current_version"),
	}, s.handlePush)
	pullInput := schemaFor[pullIn]()
	limitVersionMaximum(pullInput, "known_version")
	pullOutput := schemaWithBase64Bytes[pullOut]("data")
	limitVersionMaximum(pullOutput, "version")
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "sync.pull",
		Description:  "拉取同步对象最新数据",
		InputSchema:  pullInput,
		OutputSchema: pullOutput,
	}, s.handlePull)

	listOutput := schemaFor[listOut]()
	limitNestedVersionMaximum(listOutput, "items", "version")
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "sync.list",
		Description:  "列出当前用户的同步对象",
		OutputSchema: listOutput,
	}, s.handleList)

	return srv
}

func schemaFor[T any]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("facade: infer schema for %T: %v", new(T), err))
	}
	return schema
}

// schemaWithBase64Bytes aligns schema inference with encoding/json's byte-slice
// representation on the wire.
func schemaWithBase64Bytes[T any](field string) *jsonschema.Schema {
	schema := schemaFor[T]()
	property, ok := schema.Properties[field]
	if !ok {
		panic(fmt.Sprintf("facade: schema for %T has no %q property", new(T), field))
	}
	schema.Properties[field] = &jsonschema.Schema{
		Type:            "string",
		Description:     property.Description,
		ContentEncoding: "base64",
	}
	return schema
}

func versionLimitedSchema[T any](fields ...string) *jsonschema.Schema {
	schema := schemaFor[T]()
	limitVersionMaximum(schema, fields...)
	return schema
}

func limitVersionMaximum(schema *jsonschema.Schema, fields ...string) {
	maximum := float64(maxSafeMCPVersion)
	for _, field := range fields {
		property, ok := schema.Properties[field]
		if !ok {
			panic(fmt.Sprintf("facade: schema has no %q property", field))
		}
		property.Maximum = &maximum
	}
}

func limitNestedVersionMaximum(schema *jsonschema.Schema, field, nestedField string) {
	property, ok := schema.Properties[field]
	if !ok || property.Items == nil {
		panic(fmt.Sprintf("facade: schema has no array property %q", field))
	}
	limitVersionMaximum(property.Items, nestedField)
}

func (s *MCPServer) Serve(ctx context.Context, cfg TransportConfig) error {
	srv := s.buildServer()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, nil)

	serverCtx, stopServer := context.WithCancel(ctx)
	defer stopServer()

	httpSrv := &http.Server{Addr: cfg.Addr, Handler: handler}
	go func() {
		<-serverCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			_ = httpSrv.Close()
		}
	}()

	var err error
	if cfg.TLS {
		err = httpSrv.ListenAndServeTLS(cfg.CertFile, cfg.KeyFile)
	} else {
		err = httpSrv.ListenAndServe()
	}
	stopServer()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
