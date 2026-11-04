package facade

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

// ——— tool 入/出结构体（typed AddTool 自动据此推 schema 并校验） ———

type registerIn struct {
	Name     string `json:"name" jsonschema:"账号名"`
	Password string `json:"password" jsonschema:"密码"`
}
type registerOut struct {
	UserID string `json:"user_id"`
}

type loginIn struct {
	Name     string `json:"name" jsonschema:"账号名"`
	Password string `json:"password" jsonschema:"密码"`
}
type loginOut struct {
	UserID string `json:"user_id"`
	Token  string `json:"token"`
}

type getProfileIn struct {
	Token string `json:"token" jsonschema:"登录签发的 JWT"`
}
type profileOut struct {
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type updateProfileIn struct {
	Token       string  `json:"token" jsonschema:"登录签发的 JWT"`
	DisplayName *string `json:"display_name,omitempty" jsonschema:"显示名，省略表示不改"`
}

type verificationContractIn struct{}
type verificationContractOut struct {
	Algorithm   string `json:"algorithm"`
	PublicKey   string `json:"public_key"`
	UserIDClaim string `json:"user_id_claim"`
}

type listPublicUsersIn struct {
	Offset int `json:"offset" jsonschema:"从 0 开始的偏移量"`
	Limit  int `json:"limit" jsonschema:"每页数量，0 使用默认值，最大 100"`
}

type listPublicUsersOut struct {
	Users      []profileOut `json:"users"`
	Offset     int          `json:"offset"`
	Limit      int          `json:"limit"`
	HasMore    bool         `json:"has_more"`
	NextOffset int          `json:"next_offset"`
}

// ——— 5 个 handler：解参由 SDK 完成，这里只「调 core → 译结果」，零业务判定 ———

func (s *MCPServer) handleRegister(ctx context.Context, _ *mcp.CallToolRequest, in registerIn) (*mcp.CallToolResult, registerOut, error) {
	res, err := s.core.Register(ctx, in.Name, in.Password)
	if err != nil {
		return errResult(err), registerOut{}, nil
	}
	return nil, registerOut{UserID: res.UserID}, nil
}

func (s *MCPServer) handleLogin(ctx context.Context, _ *mcp.CallToolRequest, in loginIn) (*mcp.CallToolResult, loginOut, error) {
	res, err := s.core.Login(ctx, in.Name, in.Password)
	if err != nil {
		return errResult(err), loginOut{}, nil
	}
	return nil, loginOut{UserID: res.UserID, Token: res.Token}, nil
}

func (s *MCPServer) handleGetProfile(ctx context.Context, _ *mcp.CallToolRequest, in getProfileIn) (*mcp.CallToolResult, profileOut, error) {
	p, err := s.core.GetProfile(ctx, in.Token)
	if err != nil {
		return errResult(err), profileOut{}, nil
	}
	return nil, toProfileOut(p), nil
}

func (s *MCPServer) handleUpdateProfile(ctx context.Context, _ *mcp.CallToolRequest, in updateProfileIn) (*mcp.CallToolResult, profileOut, error) {
	p, err := s.core.UpdateProfile(ctx, in.Token, account.ProfilePatch{DisplayName: in.DisplayName})
	if err != nil {
		return errResult(err), profileOut{}, nil
	}
	return nil, toProfileOut(p), nil
}

func (s *MCPServer) handleVerificationContract(ctx context.Context, _ *mcp.CallToolRequest, _ verificationContractIn) (*mcp.CallToolResult, verificationContractOut, error) {
	c, err := s.core.VerificationContract(ctx)
	if err != nil {
		return errResult(err), verificationContractOut{}, nil
	}
	return nil, verificationContractOut{
		Algorithm:   c.Algorithm,
		PublicKey:   c.PublicKey,
		UserIDClaim: c.UserIDClaim,
	}, nil
}

func (s *MCPServer) handleListPublicUsers(ctx context.Context, _ *mcp.CallToolRequest, in listPublicUsersIn) (*mcp.CallToolResult, listPublicUsersOut, error) {
	page, err := s.core.ListPublicUsers(ctx, in.Offset, in.Limit)
	if err != nil {
		return errResult(err), listPublicUsersOut{}, nil
	}
	users := make([]profileOut, 0, len(page.Users))
	for _, profile := range page.Users {
		users = append(users, toProfileOut(profile))
	}
	return nil, listPublicUsersOut{
		Users:      users,
		Offset:     page.Offset,
		Limit:      page.Limit,
		HasMore:    page.HasMore,
		NextOffset: page.NextOffset,
	}, nil
}

func toProfileOut(p account.Profile) profileOut {
	return profileOut{UserID: p.UserID, Name: p.Name, DisplayName: p.DisplayName}
}

// errResult 把核错误译为 MCP 的 isError 结果，保留对外信息、不外泄内部细节（堆栈/SQL/哈希参数）。
// 门面只翻译、不吞错、不改语义——核的错误值即对外文案。
func errResult(err error) *mcp.CallToolResult {
	// 已知业务错误直接用其对外文案；非预期错误给通用文案，不泄露内部。
	msg := err.Error()
	switch {
	case errors.Is(err, account.ErrFieldMissing),
		errors.Is(err, account.ErrNameTaken),
		errors.Is(err, account.ErrInvalidCredentials),
		errors.Is(err, account.ErrInvalidToken),
		errors.Is(err, account.ErrInvalidPagination):
		// 用核定义的对外文案
	default:
		msg = "account: 服务内部错误"
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}
