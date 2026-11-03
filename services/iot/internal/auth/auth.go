// Package auth 是 iot 服务的鉴权适配层。
//
// 当前行为与迁移前一致：沿用 cloud-sdk 的 identity.TrustedHeaderAuthenticator，
// 从可信上游注入的 X-Iot-Owner-Id 取 opaque owner_id，本服务不验签、不定义用户模型。
// 后续对接 services/user 时只替换此处的实现，cloud-sdk 与 HTTP/MCP 路由保持不变。
package auth

import "github.com/iot-kit/sdk/cloud-sdk/identity"

// NewOwnerAuthenticator 返回装配进 HTTP/MCP 门面的 OwnerAuthenticator。
func NewOwnerAuthenticator() identity.OwnerAuthenticator {
	return identity.TrustedHeaderAuthenticator{}
}
