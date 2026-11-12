package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

type settings struct {
	examplesRoot string
	communityURL string
	assetAPIURL  string
	assetOwner   string
	token        string
	userMCPURL   string
	userName     string
	userPassword string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatalf("community-seed: %v", err)
	}
}

func run(ctx context.Context) error {
	cfg, err := loadSettings(ctx)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(cfg.examplesRoot)
	if err != nil {
		return fmt.Errorf("read examples: %w", err)
	}
	var directories []string
	for _, entry := range entries {
		if entry.IsDir() {
			directories = append(directories, filepath.Join(cfg.examplesRoot, entry.Name()))
		}
	}
	sort.Strings(directories)
	if len(directories) == 0 {
		return errors.New("examples root contains no project directories")
	}
	client, err := newSeedClient(ctx, cfg.communityURL, cfg.assetAPIURL, cfg.assetOwner, cfg.token)
	if err != nil {
		return err
	}
	defer client.Close()
	for _, directory := range directories {
		result, err := prepareExample(ctx, directory)
		if err != nil {
			return fmt.Errorf("prepare %s: %w", filepath.Base(directory), err)
		}
		exists, err := client.hasWork(ctx, result)
		if err != nil {
			return fmt.Errorf("check %s: %w", result.slug, err)
		}
		if exists {
			fmt.Printf("community-seed: %s already present\n", result.slug)
			continue
		}
		workID, err := client.publish(ctx, result)
		if err != nil {
			return fmt.Errorf("publish %s: %w", result.slug, err)
		}
		fmt.Printf("community-seed: %s -> %s\n", result.slug, workID)
	}
	return nil
}

func loadSettings(ctx context.Context) (settings, error) {
	result := settings{
		examplesRoot: os.Getenv("COMMUNITY_SEED_EXAMPLES_ROOT"),
		communityURL: envOr("COMMUNITY_SEED_MCP_URL", "http://127.0.0.1:8082"),
		assetAPIURL:  envOr("COMMUNITY_SEED_ASSET_API_URL", "http://127.0.0.1:8080"),
		assetOwner:   envOr("COMMUNITY_SEED_ASSET_OWNER_ID", "demo-owner"),
		token:        os.Getenv("COMMUNITY_SEED_TOKEN"),
		userMCPURL:   envOr("COMMUNITY_SEED_USER_MCP_URL", "http://127.0.0.1:8081"),
		userName:     os.Getenv("COMMUNITY_SEED_USER_NAME"),
		userPassword: os.Getenv("COMMUNITY_SEED_USER_PASSWORD"),
	}
	if result.examplesRoot == "" {
		return settings{}, errors.New("COMMUNITY_SEED_EXAMPLES_ROOT is required")
	}
	if result.token == "" {
		if result.userName == "" || result.userPassword == "" {
			return settings{}, errors.New("provide COMMUNITY_SEED_TOKEN or seed user name/password")
		}
		token, err := loginSeedUser(ctx, result.userMCPURL, result.userName, result.userPassword)
		if err != nil {
			return settings{}, err
		}
		result.token = token
	}
	return result, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

const operationTimeout = 60 * time.Second
