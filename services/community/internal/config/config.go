// Package config 加载 community 服务配置（全部来自环境变量），关键项缺失即 fail fast。
// 验签公钥经环境变量注入、不入库不进仓库。
package config

import (
	"errors"
	"fmt"
	"os"
	"time"
)

type Config struct {
	// VerificationPublicKeyPEM：user 公布的 Ed25519 验签公钥（PEM），经环境变量注入（Req 2.4）。
	VerificationPublicKeyPEM string
	DatabaseURL              string
	ListenAddr               string
	TLS                      bool
	CertFile                 string
	KeyFile                  string
	AssetAPIURL              string
	AssetOwnerID             string
	AssetTimeout             time.Duration
}

const (
	envPublicKey  = "COMMUNITY_VERIFICATION_PUBLIC_KEY"
	envDatabase   = "COMMUNITY_DATABASE_URL"
	envListen     = "COMMUNITY_LISTEN_ADDR"
	envTLS        = "COMMUNITY_TLS"
	envCert       = "COMMUNITY_TLS_CERT_FILE"
	envKey        = "COMMUNITY_TLS_KEY_FILE"
	envAssetAPI   = "COMMUNITY_ASSET_API_URL"
	envAssetOwner = "COMMUNITY_ASSET_OWNER_ID"
)

func Load() (Config, error) {
	cfg := Config{
		VerificationPublicKeyPEM: os.Getenv(envPublicKey),
		DatabaseURL:              os.Getenv(envDatabase),
		ListenAddr:               os.Getenv(envListen),
		TLS:                      os.Getenv(envTLS) == "true",
		CertFile:                 os.Getenv(envCert),
		KeyFile:                  os.Getenv(envKey),
		AssetAPIURL:              os.Getenv(envAssetAPI),
		AssetOwnerID:             os.Getenv(envAssetOwner),
		AssetTimeout:             30 * time.Second,
	}
	if cfg.VerificationPublicKeyPEM == "" {
		return Config{}, fmt.Errorf("config: 缺少验签公钥环境变量 %s", envPublicKey)
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("config: 缺少数据库连接环境变量 %s", envDatabase)
	}
	if cfg.AssetAPIURL == "" || cfg.AssetOwnerID == "" {
		return Config{}, fmt.Errorf("config: 缺少对象检查配置 %s/%s", envAssetAPI, envAssetOwner)
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8082"
	}
	if cfg.TLS && (cfg.CertFile == "" || cfg.KeyFile == "") {
		return Config{}, errors.New("config: 启用 TLS 时必须提供证书与私钥文件")
	}
	return cfg, nil
}
