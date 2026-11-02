package facade

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
)

type pushIn struct {
	Token        string `json:"token" jsonschema:"操作者 JWT"`
	SyncObjectID string `json:"sync_object_id" jsonschema:"同步对象标识"`
	BaseVersion  *int64 `json:"base_version,omitempty" jsonschema:"本次变更基于的版本，新建时为 0"`
	Data         []byte `json:"data" jsonschema:"同步对象完整数据"`
}

type pushOut struct {
	SyncObjectID   string `json:"sync_object_id,omitempty"`
	Version        *int64 `json:"version,omitempty"`
	Created        *bool  `json:"created,omitempty"`
	CurrentVersion *int64 `json:"current_version,omitempty"`
}

type pullIn struct {
	Token        string `json:"token" jsonschema:"操作者 JWT"`
	SyncObjectID string `json:"sync_object_id" jsonschema:"同步对象标识"`
	KnownVersion *int64 `json:"known_version,omitempty" jsonschema:"端已知版本，省略表示无条件拉取"`
}

type pullOut struct {
	SyncObjectID string `json:"sync_object_id,omitempty"`
	Data         []byte `json:"data,omitempty"`
	Version      *int64 `json:"version,omitempty"`
	UpToDate     *bool  `json:"up_to_date,omitempty"`
}

type listIn struct {
	Token string `json:"token" jsonschema:"操作者 JWT"`
}

type syncObjectSummaryIO struct {
	SyncObjectID string `json:"sync_object_id"`
	Version      int64  `json:"version"`
}

type listOut struct {
	Items []syncObjectSummaryIO `json:"items"`
}

func (s *MCPServer) handlePush(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in pushIn,
) (*mcp.CallToolResult, pushOut, error) {
	// base_version 的存在性是绑定层事实，int64 零值无法区分缺失与显式传 0。
	if in.BaseVersion == nil {
		return errResult(syncobj.ErrFieldMissing), pushOut{}, nil
	}

	res, err := s.core.Push(ctx, in.Token, syncobj.PushInput{
		SyncObjectID: in.SyncObjectID,
		BaseVersion:  *in.BaseVersion,
		Data:         in.Data,
	})
	if err != nil {
		return errResult(err), pushErrorOut(err), nil
	}

	version := res.Version
	created := res.Created
	return nil, pushOut{
		SyncObjectID: res.SyncObjectID,
		Version:      &version,
		Created:      &created,
	}, nil
}

func (s *MCPServer) handlePull(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in pullIn,
) (*mcp.CallToolResult, pullOut, error) {
	res, err := s.core.Pull(ctx, in.Token, syncobj.PullInput{
		SyncObjectID: in.SyncObjectID,
		KnownVersion: in.KnownVersion,
	})
	if err != nil {
		return errResult(err), pullOut{}, nil
	}

	version := res.Version
	upToDate := res.UpToDate
	return nil, pullOut{
		SyncObjectID: res.SyncObjectID,
		Data:         res.Data,
		Version:      &version,
		UpToDate:     &upToDate,
	}, nil
}

func (s *MCPServer) handleList(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in listIn,
) (*mcp.CallToolResult, listOut, error) {
	res, err := s.core.List(ctx, in.Token)
	if err != nil {
		return errResult(err), listOut{}, nil
	}

	items := make([]syncObjectSummaryIO, 0, len(res.Items))
	for _, item := range res.Items {
		items = append(items, syncObjectSummaryIO{
			SyncObjectID: item.SyncObjectID,
			Version:      item.Version,
		})
	}
	return nil, listOut{Items: items}, nil
}

func pushErrorOut(err error) pushOut {
	var conflict *syncobj.VersionConflictError
	if !errors.As(err, &conflict) {
		return pushOut{}
	}
	currentVersion := conflict.CurrentVersion
	return pushOut{CurrentVersion: &currentVersion}
}

// errResult 只翻译稳定错误类别；未知错误统一收敛，避免泄露 SQL、JWT 或内部堆栈。
func errResult(err error) *mcp.CallToolResult {
	msg := "sync: 服务内部错误"
	switch {
	case errors.Is(err, syncobj.ErrInvalidToken):
		msg = syncobj.ErrInvalidToken.Error()
	case errors.Is(err, syncobj.ErrFieldMissing):
		msg = syncobj.ErrFieldMissing.Error()
	case errors.Is(err, syncobj.ErrVersionConflict):
		msg = syncobj.ErrVersionConflict.Error()
	case errors.Is(err, syncobj.ErrNotAccessible):
		msg = syncobj.ErrNotAccessible.Error()
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}
