// Command community-service 是 community 服务的唯一组装点。
// 装配 Config → pgxpool → PgWorkRepo + EdDSAVerifier(公钥来自环境变量) → Core → MCPServer，起 Serve。
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/asset"
	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/config"
	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/facade"
	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work/pgrepo"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("community-service 启动失败（配置）: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("community-service 启动失败（数据库连接）: %v", err)
	}
	defer pool.Close()
	if err := pgrepo.Migrate(ctx, pool); err != nil {
		log.Fatalf("community-service 启动失败（数据库迁移）: %v", err)
	}

	clk := work.SystemClock{}
	// 验签公钥经环境变量注入；缺失/非法在此 fail fast。
	verifier, err := work.NewEdDSAVerifier(cfg.VerificationPublicKeyPEM, "sub", clk.Now)
	if err != nil {
		log.Fatalf("community-service 启动失败（验签公钥）: %v", err)
	}
	repo := pgrepo.NewPgWorkRepository(pool)
	assets, err := asset.NewInspector(cfg.AssetAPIURL, cfg.AssetOwnerID, cfg.AssetTimeout)
	if err != nil {
		log.Fatalf("community-service 启动失败（对象检查）: %v", err)
	}
	tickets, err := asset.NewTicketIssuer(cfg.AssetAPIURL, cfg.ArtifactTicketToken, cfg.AssetTimeout)
	if err != nil {
		log.Fatalf("community-service 启动失败（公共产物票据）: %v", err)
	}

	core := work.NewWorkCore(repo, verifier, clk, work.UUIDGenerator{}, assets, work.WithArtifactTicketIssuer(tickets))
	server := facade.NewMCPServer(core)

	log.Printf("community-service 监听 %s（TLS=%v）", cfg.ListenAddr, cfg.TLS)
	if err := server.Serve(ctx, facade.TransportConfig{
		Addr:     cfg.ListenAddr,
		TLS:      cfg.TLS,
		CertFile: cfg.CertFile,
		KeyFile:  cfg.KeyFile,
	}); err != nil {
		log.Printf("community-service 退出: %v", err)
	}
}
