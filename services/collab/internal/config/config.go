// Package config loads collab service configuration from environment variables.
// Required values fail fast before any database connection is opened.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	envPublicKey = "COLLAB_VERIFICATION_PUBLIC_KEY"
	envDatabase  = "COLLAB_DATABASE_URL"
	envListen    = "COLLAB_LISTEN_ADDR"
	envTLS       = "COLLAB_TLS"
	envCert      = "COLLAB_TLS_CERT_FILE"
	envKey       = "COLLAB_TLS_KEY_FILE"

	defaultListenAddr = ":8083"
)

type Config struct {
	VerificationPublicKeyPEM string
	DatabaseURL              string
	ListenAddr               string
	TLS                      bool
	CertFile                 string
	KeyFile                  string
}

// Load reads and validates the collab service environment configuration.
func Load() (Config, error) {
	cfg := Config{
		VerificationPublicKeyPEM: strings.TrimSpace(os.Getenv(envPublicKey)),
		DatabaseURL:              strings.TrimSpace(os.Getenv(envDatabase)),
		ListenAddr:               strings.TrimSpace(os.Getenv(envListen)),
		CertFile:                 strings.TrimSpace(os.Getenv(envCert)),
		KeyFile:                  strings.TrimSpace(os.Getenv(envKey)),
	}

	tlsValue := strings.TrimSpace(os.Getenv(envTLS))
	if tlsValue != "" {
		tls, err := strconv.ParseBool(tlsValue)
		if err != nil {
			return Config{}, fmt.Errorf("config: 环境变量 %s 必须是布尔值: %w", envTLS, err)
		}
		cfg.TLS = tls
	}

	if cfg.VerificationPublicKeyPEM == "" {
		return Config{}, fmt.Errorf("config: 缺少验签公钥环境变量 %s", envPublicKey)
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("config: 缺少数据库连接环境变量 %s", envDatabase)
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaultListenAddr
	}
	if cfg.TLS && (cfg.CertFile == "" || cfg.KeyFile == "") {
		return Config{}, errors.New("config: 启用 TLS 时必须提供证书与私钥文件")
	}

	return cfg, nil
}
