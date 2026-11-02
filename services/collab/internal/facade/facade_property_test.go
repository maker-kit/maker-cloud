package facade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
)

type capturedPush struct {
	token string
	in    syncobj.PushInput
}

type capturedPull struct {
	token string
	in    syncobj.PullInput
}

type capturedList struct {
	token string
}

type spySync struct {
	mu      sync.Mutex
	pushErr error
	pushes  []capturedPush
	pulls   []capturedPull
	lists   []capturedList
}

var _ syncobj.Sync = (*spySync)(nil)

func (s *spySync) Push(
	_ context.Context,
	token string,
	in syncobj.PushInput,
) (syncobj.PushResult, error) {
	s.mu.Lock()
	s.pushes = append(s.pushes, capturedPush{
		token: token,
		in: syncobj.PushInput{
			SyncObjectID: in.SyncObjectID,
			BaseVersion:  in.BaseVersion,
			Data:         append([]byte(nil), in.Data...),
		},
	})
	err := s.pushErr
	s.mu.Unlock()
	if err != nil {
		return syncobj.PushResult{}, err
	}
	return syncobj.PushResult{
		SyncObjectID: in.SyncObjectID,
		Version:      in.BaseVersion,
	}, nil
}

func (s *spySync) Pull(
	_ context.Context,
	token string,
	in syncobj.PullInput,
) (syncobj.PullResult, error) {
	captured := syncobj.PullInput{SyncObjectID: in.SyncObjectID}
	if in.KnownVersion != nil {
		knownVersion := *in.KnownVersion
		captured.KnownVersion = &knownVersion
	}
	s.mu.Lock()
	s.pulls = append(s.pulls, capturedPull{token: token, in: captured})
	s.mu.Unlock()
	return syncobj.PullResult{
		SyncObjectID: in.SyncObjectID,
		Data:         []byte{1},
	}, nil
}

func (s *spySync) List(_ context.Context, token string) (syncobj.ListResult, error) {
	s.mu.Lock()
	s.lists = append(s.lists, capturedList{token: token})
	s.mu.Unlock()
	return syncobj.ListResult{}, nil
}

func (s *spySync) snapshot() ([]capturedPush, []capturedPull, []capturedList) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pushes := append([]capturedPush(nil), s.pushes...)
	pulls := append([]capturedPull(nil), s.pulls...)
	lists := append([]capturedList(nil), s.lists...)
	return pushes, pulls, lists
}

type testFataler interface {
	Fatalf(format string, args ...any)
}

func connectInMemory(t testFataler, core syncobj.Sync) (*mcp.ClientSession, func()) {
	srv := NewMCPServer(core).buildServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect 失败: %v", err)
	}
	clientSession, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect 失败: %v", err)
	}
	return clientSession, func() {
		_ = clientSession.Close()
		_ = serverSession.Close()
	}
}

// Feature: mvp-sync, Property 1: 门面委派保真
func TestProperty1_FacadeDelegationFidelity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		spy := &spySync{}
		session, closer := connectInMemory(t, spy)
		defer closer()

		token := rapid.String().Draw(t, "token")
		syncObjectID := rapid.StringMatching(
			`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`,
		).Draw(t, "syncObjectID")
		baseVersion := rapid.Int64Range(0, maxSafeMCPVersion).Draw(t, "baseVersion")
		knownVersion := rapid.Ptr(
			rapid.Int64Range(0, maxSafeMCPVersion),
			true,
		).Draw(t, "knownVersion")
		data := rapid.SliceOfN(rapid.Byte(), 0, 128).Draw(t, "data")

		pushResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "sync.push",
			Arguments: map[string]any{
				"token":          token,
				"sync_object_id": syncObjectID,
				"base_version":   baseVersion,
				"data":           data,
			},
		})
		if err != nil {
			t.Fatalf("调用 sync.push 失败: %v", err)
		}
		if pushResult.IsError {
			t.Fatalf("sync.push 返回错误: %s", toolText(pushResult))
		}

		pullArguments := map[string]any{
			"token":          token,
			"sync_object_id": syncObjectID,
		}
		if knownVersion != nil {
			pullArguments["known_version"] = *knownVersion
		}
		pullResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "sync.pull",
			Arguments: pullArguments,
		})
		if err != nil {
			t.Fatalf("调用 sync.pull 失败: %v", err)
		}
		if pullResult.IsError {
			t.Fatalf("sync.pull 返回错误: %s", toolText(pullResult))
		}

		listResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "sync.list",
			Arguments: map[string]any{"token": token},
		})
		if err != nil {
			t.Fatalf("调用 sync.list 失败: %v", err)
		}
		if listResult.IsError {
			t.Fatalf("sync.list 返回错误: %s", toolText(listResult))
		}

		pushes, pulls, lists := spy.snapshot()
		if len(pushes) != 1 || len(pulls) != 1 || len(lists) != 1 {
			t.Fatalf(
				"每个核方法应恰调用一次，得 push=%d pull=%d list=%d",
				len(pushes),
				len(pulls),
				len(lists),
			)
		}

		if pushes[0].token != token {
			t.Fatalf("Push token 未原样透传: got %q want %q", pushes[0].token, token)
		}
		if pushes[0].in.SyncObjectID != syncObjectID {
			t.Fatalf("Push id 未原样透传: got %q want %q", pushes[0].in.SyncObjectID, syncObjectID)
		}
		if pushes[0].in.BaseVersion != baseVersion {
			t.Fatalf("Push base_version 未原样透传: got %d want %d", pushes[0].in.BaseVersion, baseVersion)
		}
		if !bytes.Equal(pushes[0].in.Data, data) {
			t.Fatalf("Push data 未原样透传: got %x want %x", pushes[0].in.Data, data)
		}

		if pulls[0].token != token {
			t.Fatalf("Pull token 未原样透传: got %q want %q", pulls[0].token, token)
		}
		if pulls[0].in.SyncObjectID != syncObjectID {
			t.Fatalf("Pull id 未原样透传: got %q want %q", pulls[0].in.SyncObjectID, syncObjectID)
		}
		if !reflect.DeepEqual(pulls[0].in.KnownVersion, knownVersion) {
			t.Fatalf(
				"Pull known_version 未原样透传: got %v want %v",
				pulls[0].in.KnownVersion,
				knownVersion,
			)
		}

		if lists[0].token != token {
			t.Fatalf("List token 未原样透传: got %q want %q", lists[0].token, token)
		}
	})
}

func TestToolRegistryExact(t *testing.T) {
	session, closer := connectInMemory(t, &spySync{})
	defer closer()

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools 失败: %v", err)
	}

	got := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		got = append(got, tool.Name)
	}
	slices.Sort(got)
	want := []string{"sync.list", "sync.pull", "sync.push"}
	if !slices.Equal(got, want) {
		t.Fatalf("tool 注册表不匹配: got %v want %v", got, want)
	}
}

func TestVersionFieldsUseSafeIntegerMaximum(t *testing.T) {
	session, closer := connectInMemory(t, &spySync{})
	defer closer()

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools 失败: %v", err)
	}

	tools := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
	}
	wantMaximum := float64(maxSafeMCPVersion)
	assertMaximum := func(t *testing.T, schema any, fields ...string) {
		t.Helper()
		for _, field := range fields {
			property := objectProperty(t, schema, field)
			if got := property["maximum"]; got != wantMaximum {
				t.Fatalf("%s maximum 不匹配: got %v want %v", field, got, wantMaximum)
			}
		}
	}

	t.Run("sync.push input", func(t *testing.T) {
		assertMaximum(t, tools["sync.push"].InputSchema, "base_version")
	})
	t.Run("sync.push output", func(t *testing.T) {
		assertMaximum(t, tools["sync.push"].OutputSchema, "version", "current_version")
	})
	t.Run("sync.pull input", func(t *testing.T) {
		assertMaximum(t, tools["sync.pull"].InputSchema, "known_version")
	})
	t.Run("sync.pull output", func(t *testing.T) {
		assertMaximum(t, tools["sync.pull"].OutputSchema, "version")
	})
	t.Run("sync.list output", func(t *testing.T) {
		items := objectProperty(t, tools["sync.list"].OutputSchema, "items")
		item := arrayItem(t, items)
		assertMaximum(t, item, "version")
	})
}

func TestByteFieldsUseBase64StringSchema(t *testing.T) {
	session, closer := connectInMemory(t, &spySync{})
	defer closer()

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools 失败: %v", err)
	}

	tools := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
	}
	tests := []struct {
		tool   string
		schema func(*mcp.Tool) any
	}{
		{
			tool: "sync.push",
			schema: func(tool *mcp.Tool) any {
				return tool.InputSchema
			},
		},
		{
			tool: "sync.pull",
			schema: func(tool *mcp.Tool) any {
				return tool.OutputSchema
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			tool, ok := tools[tt.tool]
			if !ok {
				t.Fatalf("未找到 tool %q", tt.tool)
			}
			dataSchema := objectProperty(t, tt.schema(tool), "data")
			if got, want := dataSchema["type"], "string"; got != want {
				t.Fatalf("data schema type 不匹配: got %v want %v", got, want)
			}
			if got, want := dataSchema["contentEncoding"], "base64"; got != want {
				t.Fatalf("data contentEncoding 不匹配: got %v want %v", got, want)
			}
		})
	}
}

func objectProperty(t *testing.T, schema any, field string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("序列化 schema 失败: %v", err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("解析 schema 失败: %v", err)
	}
	properties, ok := object["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema 缺少 properties: %v", object)
	}
	property, ok := properties[field].(map[string]any)
	if !ok {
		t.Fatalf("schema 缺少 property %q: %v", field, properties)
	}
	return property
}

func arrayItem(t *testing.T, schema any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("序列化 schema 失败: %v", err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("解析 schema 失败: %v", err)
	}
	item, ok := object["items"].(map[string]any)
	if !ok {
		t.Fatalf("schema 缺少 array items: %v", object)
	}
	return item
}

func TestPushMissingBaseVersionIsFieldMissing(t *testing.T) {
	spy := &spySync{}
	session, closer := connectInMemory(t, spy)
	defer closer()

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "sync.push",
		Arguments: map[string]any{
			"token":          "raw-token",
			"sync_object_id": "00000000-0000-0000-0000-000000000001",
			"data":           []byte("payload"),
		},
	})
	if err != nil {
		t.Fatalf("调用 sync.push 失败: %v", err)
	}
	if !result.IsError {
		t.Fatal("缺少 base_version 时应返回 tool error")
	}
	if got, want := toolText(result), syncobj.ErrFieldMissing.Error(); got != want {
		t.Fatalf("错误文案不匹配: got %q want %q", got, want)
	}

	pushes, _, _ := spy.snapshot()
	if len(pushes) != 0 {
		t.Fatalf("绑定层缺字段不应调用核，实际调用 %d 次", len(pushes))
	}
}

func TestVersionsAboveSafeMaximumAreRejectedBeforeCore(t *testing.T) {
	tooLarge := maxSafeMCPVersion + 1
	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
		coreCalls func(*spySync) int
	}{
		{
			name: "base_version",
			tool: "sync.push",
			arguments: map[string]any{
				"token":          "raw-token",
				"sync_object_id": "00000000-0000-0000-0000-000000000001",
				"base_version":   tooLarge,
				"data":           []byte("payload"),
			},
			coreCalls: func(spy *spySync) int {
				pushes, _, _ := spy.snapshot()
				return len(pushes)
			},
		},
		{
			name: "known_version",
			tool: "sync.pull",
			arguments: map[string]any{
				"token":          "raw-token",
				"sync_object_id": "00000000-0000-0000-0000-000000000001",
				"known_version":  tooLarge,
			},
			coreCalls: func(spy *spySync) int {
				_, pulls, _ := spy.snapshot()
				return len(pulls)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spy := &spySync{}
			session, closer := connectInMemory(t, spy)
			defer closer()

			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tt.tool,
				Arguments: tt.arguments,
			})
			if err == nil && (result == nil || !result.IsError) {
				t.Fatalf("%s 超过安全整数上限时应被拒绝", tt.name)
			}
			if got := tt.coreCalls(spy); got != 0 {
				t.Fatalf("schema 拒绝后不应调用核，实际调用 %d 次", got)
			}
		})
	}
}

func TestErrorTranslation(t *testing.T) {
	conflictVersion := maxSafeMCPVersion
	tests := []struct {
		name               string
		err                error
		wantText           string
		wantCurrentVersion *int64
		forbiddenText      string
	}{
		{
			name:               "version conflict keeps current version",
			err:                &syncobj.VersionConflictError{CurrentVersion: conflictVersion},
			wantText:           syncobj.ErrVersionConflict.Error(),
			wantCurrentVersion: &conflictVersion,
		},
		{
			name:          "unknown error is redacted",
			err:           errors.New("pq: secret SQL detail"),
			wantText:      "sync: 服务内部错误",
			forbiddenText: "secret SQL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spy := &spySync{pushErr: tt.err}
			session, closer := connectInMemory(t, spy)
			defer closer()

			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "sync.push",
				Arguments: map[string]any{
					"token":          "raw-token",
					"sync_object_id": "00000000-0000-0000-0000-000000000001",
					"base_version":   3,
					"data":           []byte("payload"),
				},
			})
			if err != nil {
				t.Fatalf("调用 sync.push 失败: %v", err)
			}
			if !result.IsError {
				t.Fatal("核错误应译为 tool error")
			}

			gotText := toolText(result)
			if gotText != tt.wantText {
				t.Fatalf("错误文案不匹配: got %q want %q", gotText, tt.wantText)
			}
			if tt.forbiddenText != "" && strings.Contains(gotText, tt.forbiddenText) {
				t.Fatalf("错误文案泄露内部细节: %q", gotText)
			}

			gotCurrentVersion := structuredCurrentVersion(t, result)
			if !reflect.DeepEqual(gotCurrentVersion, tt.wantCurrentVersion) {
				t.Fatalf(
					"current_version 不匹配: got %v want %v",
					gotCurrentVersion,
					tt.wantCurrentVersion,
				)
			}
		})
	}
}

func structuredCurrentVersion(t *testing.T, result *mcp.CallToolResult) *int64 {
	t.Helper()
	if result.StructuredContent == nil {
		return nil
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("序列化 structured content 失败: %v", err)
	}
	var out pushOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析 structured content 失败: %v", err)
	}
	return out.CurrentVersion
}

func toolText(result *mcp.CallToolResult) string {
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}
