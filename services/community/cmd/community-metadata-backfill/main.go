package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work/pgrepo"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatalf("community-metadata-backfill: %v", err)
	}
}

func run(ctx context.Context) error {
	databaseURL := os.Getenv("COMMUNITY_METADATA_BACKFILL_DATABASE_URL")
	planPath := os.Getenv("COMMUNITY_METADATA_BACKFILL_PLAN")
	if databaseURL == "" || planPath == "" {
		return errors.New("COMMUNITY_METADATA_BACKFILL_DATABASE_URL and COMMUNITY_METADATA_BACKFILL_PLAN are required")
	}
	plan, err := pgrepo.LoadMetadataBackfillPlan(planPath)
	if err != nil {
		return fmt.Errorf("load plan: %w", err)
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()
	apply := os.Getenv("COMMUNITY_METADATA_BACKFILL_APPLY") == "1"
	result, err := pgrepo.NewPgWorkRepository(pool).BackfillMetadata(ctx, plan, apply)
	if err != nil {
		return err
	}
	mode := "dry-run"
	if apply {
		mode = "apply"
	}
	log.Printf("mode=%s matched=%d changed=%d unchanged=%d", mode, result.Matched, result.Changed, result.Unchanged)
	return nil
}
