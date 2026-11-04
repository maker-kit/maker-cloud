// Command user-service 是 user 服务的唯一组装点。
// 依赖倒置的「倒」就倒在这里：装配 Config → pgxpool → PgRepo + argon2idHasher + EdDSASigner → Core → MCPServer，起 Serve。
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account/pgrepo"
	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/config"
	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/facade"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("user-service 启动失败（配置）: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 连接 user_db（独占）。
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("user-service 启动失败（数据库连接）: %v", err)
	}
	defer pool.Close()

	// 装配核的三个替换点实现。
	clk := account.SystemClock{}
	signer, err := account.NewEdDSASigner(cfg.SigningPrivateKeyPEM, clk.Now)
	if err != nil {
		log.Fatalf("user-service 启动失败（签名私钥）: %v", err)
	}
	repo := pgrepo.NewPgAccountRepository(pool)
	hasher := account.NewArgon2idHasher()

	// 组装：核 ← 三实现；门面 ← 核。
	core := account.NewAccountCore(repo, hasher, signer, clk)
	options := []facade.Option{}
	if cfg.AdminListEnabled {
		options = append(options, facade.WithPublicUserList())
	}
	server := facade.NewMCPServer(core, options...)

	log.Printf("user-service 监听 %s（TLS=%v）", cfg.ListenAddr, cfg.TLS)
	if err := server.Serve(ctx, facade.TransportConfig{
		Addr:     cfg.ListenAddr,
		TLS:      cfg.TLS,
		CertFile: cfg.CertFile,
		KeyFile:  cfg.KeyFile,
	}); err != nil {
		log.Printf("user-service 退出: %v", err)
	}
}
