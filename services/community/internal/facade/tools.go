package facade

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

// ——— tool 入/出结构体 ———

type artifactRefIO struct {
	URL           string `json:"url"`
	Kind          string `json:"kind"`
	MimeType      string `json:"mime_type,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	SizeBytes     *int64 `json:"size_bytes,omitempty"`
	FormatVersion *int   `json:"format_version,omitempty"`
}

type sourceAttributionIO struct {
	OriginalTitle string `json:"original_title"`
	Creator       string `json:"creator"`
	SourceURL     string `json:"source_url"`
	LicenseID     string `json:"license_id"`
	LicenseURL    string `json:"license_url"`
}

type publishIn struct {
	Token           string               `json:"token" jsonschema:"操作者 JWT"`
	ClientPublishID *string              `json:"client_publish_id,omitempty" jsonschema:"新版 Studio 发布幂等 UUID；旧调用可省略"`
	Title           string               `json:"title" jsonschema:"作品标题"`
	Description     string               `json:"description,omitempty" jsonschema:"作品描述"`
	Artifacts       []artifactRefIO      `json:"artifacts" jsonschema:"产物引用，至少一条"`
	Category        *string              `json:"category,omitempty" jsonschema:"题材：nameplate/pattern/glass/furniture/toy/figurine/decor"`
	Attribution     *sourceAttributionIO `json:"source_attribution,omitempty" jsonschema:"外部原作署名；灵感内容必填"`
}
type publishOut struct {
	WorkID string `json:"work_id"`
}

type listIn struct {
	PublisherUserID *string `json:"publisher_user_id,omitempty" jsonschema:"按发布者过滤，省略表示不过滤"`
	Mine            bool    `json:"mine,omitempty" jsonschema:"只看当前 JWT sub 发布的作品"`
	Token           string  `json:"token,omitempty" jsonschema:"mine 模式下必填的用户 JWT"`
	Category        *string `json:"category,omitempty" jsonschema:"题材过滤"`
	Support         *string `json:"support,omitempty" jsonschema:"用途过滤：editable/inspiration/asset/unknown"`
	Limit           int     `json:"limit" jsonschema:"每页条数"`
	Offset          int     `json:"offset" jsonschema:"偏移"`
}
type workSummaryIO struct {
	WorkID          string         `json:"work_id"`
	Title           string         `json:"title"`
	Thumbnail       *artifactRefIO `json:"thumbnail,omitempty"`
	PublisherUserID string         `json:"publisher_user_id"`
	Category        string         `json:"category"`
	Support         string         `json:"support"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}
type listOut struct {
	Items []workSummaryIO `json:"items"`
}

type getIn struct {
	WorkID string `json:"work_id" jsonschema:"作品标识"`
}
type workDetailIO struct {
	WorkID          string               `json:"work_id"`
	Title           string               `json:"title"`
	Description     string               `json:"description"`
	Artifacts       []artifactRefIO      `json:"artifacts"`
	PublisherUserID string               `json:"publisher_user_id"`
	Category        string               `json:"category"`
	Support         string               `json:"support"`
	Attribution     *sourceAttributionIO `json:"source_attribution,omitempty"`
	CreatedAt       time.Time            `json:"created_at"`
	UpdatedAt       time.Time            `json:"updated_at"`
}

type artifactDownloadIn struct {
	WorkID         string `json:"work_id" jsonschema:"作品标识"`
	ArtifactKind   string `json:"artifact_kind" jsonschema:"登记产物种类：project/thumbnail"`
	ArtifactSHA256 string `json:"artifact_sha256" jsonschema:"work.get 返回的登记产物 SHA-256"`
}

type downloadableArtifactIO struct {
	Kind          string `json:"kind"`
	MimeType      string `json:"mime_type"`
	SHA256        string `json:"sha256"`
	SizeBytes     int64  `json:"size_bytes"`
	FormatVersion *int   `json:"format_version,omitempty"`
}

type downloadTicketIO struct {
	Method    string    `json:"method"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type artifactDownloadOut struct {
	WorkID   string                 `json:"work_id"`
	Artifact downloadableArtifactIO `json:"artifact"`
	Download downloadTicketIO       `json:"download"`
}

type updateIn struct {
	Token       string               `json:"token" jsonschema:"操作者 JWT"`
	WorkID      string               `json:"work_id" jsonschema:"作品标识"`
	Title       string               `json:"title" jsonschema:"作品标题"`
	Description string               `json:"description,omitempty" jsonschema:"作品描述"`
	Artifacts   []artifactRefIO      `json:"artifacts" jsonschema:"完整 project+thumbnail、model+thumbnail 或单 thumbnail 产物集合"`
	Category    *string              `json:"category,omitempty" jsonschema:"题材；省略时保留"`
	Attribution *sourceAttributionIO `json:"source_attribution,omitempty" jsonschema:"来源署名；省略时保留"`
}
type updateOut struct {
	WorkID    string    `json:"work_id"`
	UpdatedAt time.Time `json:"updated_at"`
}

type deleteIn struct {
	Token  string `json:"token" jsonschema:"操作者 JWT"`
	WorkID string `json:"work_id" jsonschema:"要删除的作品标识"`
}
type deleteOut struct {
	Deleted bool `json:"deleted"`
}

// ——— handlers：调 core → 译结果，零业务判定 ———

func (s *MCPServer) handlePublish(ctx context.Context, _ *mcp.CallToolRequest, in publishIn) (*mcp.CallToolResult, publishOut, error) {
	res, err := s.core.Publish(ctx, in.Token, work.PublishInput{
		ClientPublishID: in.ClientPublishID,
		Title:           in.Title,
		Description:     in.Description,
		Artifacts:       toArtifactRefs(in.Artifacts),
		Category:        toCategory(in.Category),
		Attribution:     toAttribution(in.Attribution),
	})
	if err != nil {
		return errResult(err), publishOut{}, nil
	}
	return nil, publishOut{WorkID: res.WorkID}, nil
}

func (s *MCPServer) handleList(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, listOut, error) {
	res, err := s.core.List(ctx, work.ListQuery{
		PublisherUserID: in.PublisherUserID,
		Mine:            in.Mine,
		Token:           in.Token,
		Category:        toCategory(in.Category),
		Support:         toSupport(in.Support),
		Limit:           in.Limit,
		Offset:          in.Offset,
	})
	if err != nil {
		return errResult(err), listOut{}, nil
	}
	items := make([]workSummaryIO, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, workSummaryIO{
			WorkID:          it.WorkID,
			Title:           it.Title,
			Thumbnail:       fromArtifactRef(it.Thumbnail),
			PublisherUserID: it.PublisherUserID,
			Category:        string(it.Category),
			Support:         string(it.Support),
			CreatedAt:       it.CreatedAt,
			UpdatedAt:       it.UpdatedAt,
		})
	}
	return nil, listOut{Items: items}, nil
}

func (s *MCPServer) handleGet(ctx context.Context, _ *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, workDetailIO, error) {
	d, err := s.core.Get(ctx, in.WorkID)
	if err != nil {
		return errResult(err), workDetailIO{}, nil
	}
	return nil, workDetailIO{
		WorkID:          d.WorkID,
		Title:           d.Title,
		Description:     d.Description,
		Artifacts:       fromArtifactRefs(d.Artifacts),
		PublisherUserID: d.PublisherUserID,
		Category:        string(d.Category),
		Support:         string(d.Support),
		Attribution:     fromAttribution(d.Attribution),
		CreatedAt:       d.CreatedAt,
		UpdatedAt:       d.UpdatedAt,
	}, nil
}

func (s *MCPServer) handleArtifactDownload(ctx context.Context, _ *mcp.CallToolRequest, in artifactDownloadIn) (*mcp.CallToolResult, artifactDownloadOut, error) {
	result, err := s.core.DownloadArtifact(ctx, work.ArtifactDownloadInput{
		WorkID: in.WorkID, ArtifactKind: in.ArtifactKind, ArtifactSHA256: in.ArtifactSHA256,
	})
	if err != nil {
		return errResult(err), artifactDownloadOut{}, nil
	}
	return nil, artifactDownloadOut{
		WorkID: result.WorkID,
		Artifact: downloadableArtifactIO{
			Kind: result.Artifact.Kind, MimeType: result.Artifact.MimeType, SHA256: result.Artifact.SHA256,
			SizeBytes: *result.Artifact.SizeBytes, FormatVersion: result.Artifact.FormatVersion,
		},
		Download: downloadTicketIO{
			Method: result.Ticket.Method, URL: result.Ticket.URL, ExpiresAt: result.Ticket.ExpiresAt,
		},
	}, nil
}

func (s *MCPServer) handleUpdate(ctx context.Context, _ *mcp.CallToolRequest, in updateIn) (*mcp.CallToolResult, updateOut, error) {
	result, err := s.core.Update(ctx, in.Token, in.WorkID, work.UpdateInput{
		Title: in.Title, Description: in.Description, Artifacts: toArtifactRefs(in.Artifacts),
		Category: toCategory(in.Category), Attribution: toAttribution(in.Attribution),
	})
	if err != nil {
		return errResult(err), updateOut{}, nil
	}
	return nil, updateOut{WorkID: result.WorkID, UpdatedAt: result.UpdatedAt}, nil
}

func (s *MCPServer) handleDelete(ctx context.Context, _ *mcp.CallToolRequest, in deleteIn) (*mcp.CallToolResult, deleteOut, error) {
	if err := s.core.Delete(ctx, in.Token, in.WorkID); err != nil {
		return errResult(err), deleteOut{}, nil
	}
	return nil, deleteOut{Deleted: true}, nil
}

func toArtifactRefs(in []artifactRefIO) []work.ArtifactRef {
	out := make([]work.ArtifactRef, 0, len(in))
	for _, a := range in {
		out = append(out, work.ArtifactRef{
			URL: a.URL, Kind: a.Kind, MimeType: a.MimeType, SHA256: a.SHA256,
			SizeBytes: a.SizeBytes, FormatVersion: a.FormatVersion,
		})
	}
	return out
}

func fromArtifactRefs(in []work.ArtifactRef) []artifactRefIO {
	out := make([]artifactRefIO, 0, len(in))
	for _, a := range in {
		out = append(out, artifactRefIO{
			URL: a.URL, Kind: a.Kind, MimeType: a.MimeType, SHA256: a.SHA256,
			SizeBytes: a.SizeBytes, FormatVersion: a.FormatVersion,
		})
	}
	return out
}

func fromArtifactRef(in *work.ArtifactRef) *artifactRefIO {
	if in == nil {
		return nil
	}
	out := fromArtifactRefs([]work.ArtifactRef{*in})
	return &out[0]
}

func toCategory(value *string) *work.Category {
	if value == nil {
		return nil
	}
	result := work.Category(*value)
	return &result
}

func toSupport(value *string) *work.Support {
	if value == nil {
		return nil
	}
	result := work.Support(*value)
	return &result
}

func toAttribution(value *sourceAttributionIO) *work.SourceAttribution {
	if value == nil {
		return nil
	}
	return &work.SourceAttribution{
		OriginalTitle: value.OriginalTitle, Creator: value.Creator, SourceURL: value.SourceURL,
		LicenseID: value.LicenseID, LicenseURL: value.LicenseURL,
	}
}

func fromAttribution(value *work.SourceAttribution) *sourceAttributionIO {
	if value == nil {
		return nil
	}
	return &sourceAttributionIO{
		OriginalTitle: value.OriginalTitle, Creator: value.Creator, SourceURL: value.SourceURL,
		LicenseID: value.LicenseID, LicenseURL: value.LicenseURL,
	}
}

// errResult 把核错误译为 MCP isError 结果，保留对外文案、不外泄内部细节。
func errResult(err error) *mcp.CallToolResult {
	msg := err.Error()
	switch {
	case errors.Is(err, work.ErrInvalidToken),
		errors.Is(err, work.ErrFieldMissing),
		errors.Is(err, work.ErrInvalidStudioPublish),
		errors.Is(err, work.ErrPublishConflict),
		errors.Is(err, work.ErrAssetUnavailable),
		errors.Is(err, work.ErrForbidden),
		errors.Is(err, work.ErrWorkNotFound),
		errors.Is(err, work.ErrInvalidPagination),
		errors.Is(err, work.ErrInvalidMetadata):
	default:
		msg = "work: 服务内部错误"
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}
