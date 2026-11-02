// Command collab-service assembles the collab MCP facade, sync core, verifier,
// and PostgreSQL repository.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/config"
	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/facade"
	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj/pgrepo"
)

type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now()
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "collab-service 启动失败: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("collab-service", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "加载并校验配置后退出，不连接数据库或启动监听")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("不支持的位置参数: %v", flags.Args())
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	verifier, err := syncobj.NewEdDSAVerifier(
		cfg.VerificationPublicKeyPEM,
		"sub",
		systemClock{}.Now,
	)
	if err != nil {
		return fmt.Errorf("验签公钥无效: %w", err)
	}
	if *check {
		fmt.Fprintf(
			stdout,
			"collab-service check ok: listen=%s tls=%t database=configured\n",
			cfg.ListenAddr,
			cfg.TLS,
		)
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("数据库连接配置无效: %w", err)
	}
	defer pool.Close()

	core := syncobj.NewSyncCore(
		pgrepo.NewPgSyncRepository(pool),
		verifier,
		systemClock{},
	)
	server := facade.NewMCPServer(core)

	log.Printf("collab-service 监听 %s（TLS=%t）", cfg.ListenAddr, cfg.TLS)
	err = server.Serve(ctx, facade.TransportConfig{
		Addr:     cfg.ListenAddr,
		TLS:      cfg.TLS,
		CertFile: cfg.CertFile,
		KeyFile:  cfg.KeyFile,
	})
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
