// Package config 加载 user 服务的运行配置（全部来自环境变量），并在关键项缺失时 fail fast——
// 不运行到一半才暴露接缝断裂。私钥/DB 凭据绝不入库、不进仓库。
package config

import (
	"errors"
	"fmt"
	"os"
)

// Config 是 user 服务启动所需的全部配置。
type Config struct {
	Env string
	// SigningPrivateKeyPEM：Ed25519 签名私钥（PEM），仅 user 进程持有（Req 2.3/5.5）。
	SigningPrivateKeyPEM string
	// DatabaseURL：user_db 连接串（pgx）。
	DatabaseURL string
	// ListenAddr：MCP 门面监听地址。
	ListenAddr string
	// AdminListEnabled exposes the bounded public user list tool in dev only.
	AdminListEnabled bool

	// TLS：公网强制 TLS；dev/内网可关。差异收敛在配置、不分叉代码。
	TLS      bool
	CertFile string
	KeyFile  string
}

// 环境变量名。
const (
	envPrivateKey  = "USER_SIGNING_PRIVATE_KEY"
	envEnvironment = "USER_ENV"
	envDatabase    = "USER_DATABASE_URL"
	envListen      = "USER_LISTEN_ADDR"
	envAdminList   = "USER_ADMIN_LIST_ENABLED"
	envTLS         = "USER_TLS"
	envCert        = "USER_TLS_CERT_FILE"
	envKey         = "USER_TLS_KEY_FILE"
)

// Load 从环境变量装配 Config 并校验。缺私钥/DB 凭据、或公网未配 TLS 一律 fail fast。
func Load() (Config, error) {
	cfg := Config{
		Env:                  os.Getenv(envEnvironment),
		SigningPrivateKeyPEM: os.Getenv(envPrivateKey),
		DatabaseURL:          os.Getenv(envDatabase),
		ListenAddr:           os.Getenv(envListen),
		AdminListEnabled:     os.Getenv(envAdminList) == "true",
		TLS:                  os.Getenv(envTLS) == "true",
		CertFile:             os.Getenv(envCert),
		KeyFile:              os.Getenv(envKey),
	}
	if cfg.SigningPrivateKeyPEM == "" {
		return Config{}, fmt.Errorf("config: 缺少签名私钥环境变量 %s", envPrivateKey)
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("config: 缺少数据库连接环境变量 %s", envDatabase)
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8081"
	}
	if cfg.Env == "" {
		cfg.Env = "dev"
	}
	if cfg.AdminListEnabled && cfg.Env != "dev" {
		return Config{}, errors.New("config: 公开用户列表只能在 dev 环境启用")
	}
	// 公网强制 TLS：开了 TLS 必须带证书对。
	if cfg.TLS && (cfg.CertFile == "" || cfg.KeyFile == "") {
		return Config{}, errors.New("config: 启用 TLS 时必须提供证书与私钥文件")
	}
	return cfg, nil
}
