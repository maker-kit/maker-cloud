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
	examplesRoot       string
	packageHandoff     string
	curatedFile        string
	curated3DFile      string
	curated3DAssetRoot string
	communityURL       string
	assetAPIURL        string
	assetOwner         string
	token              string
	userMCPURL         string
	userName           string
	userPassword       string
	dryRun             bool
	auditOnly          bool
	verifyOnly         bool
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

	var directories []string
	if cfg.examplesRoot != "" {
		entries, err := os.ReadDir(cfg.examplesRoot)
		if err != nil {
			return fmt.Errorf("read examples: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				directories = append(directories, filepath.Join(cfg.examplesRoot, entry.Name()))
			}
		}
		sort.Strings(directories)
	}

	var curated []preparedCurated
	if cfg.curatedFile != "" {
		curated, err = prepareCuratedManifest(cfg.curatedFile)
		if err != nil {
			return fmt.Errorf("prepare curated manifest: %w", err)
		}
	}
	var curated3D []preparedCurated3D
	if cfg.curated3DFile != "" {
		curated3D, err = prepareCurated3DManifest(cfg.curated3DFile, cfg.curated3DAssetRoot)
		if err != nil {
			return fmt.Errorf("prepare curated 3D manifest: %w", err)
		}
	}
	var exactPackage *preparedExample
	if cfg.packageHandoff != "" {
		prepared, err := preparePackageHandoff(cfg.packageHandoff)
		if err != nil {
			return fmt.Errorf("prepare package handoff: %w", err)
		}
		exactPackage = &prepared
	}
	if len(directories) == 0 && exactPackage == nil && len(curated) == 0 && len(curated3D) == 0 && !cfg.auditOnly {
		return errors.New("seed input contains no projects or curated items")
	}
	if cfg.dryRun {
		packages := 0
		if exactPackage != nil {
			packages = 1
		}
		fmt.Printf("community-seed: validated projects=%d packages=%d curated=%d curated_3d=%d\n", len(directories), packages, len(curated), len(curated3D))
		return nil
	}

	token, err := resolveToken(ctx, cfg)
	if err != nil {
		return err
	}
	cfg.token = token
	client, err := newSeedClient(ctx, cfg.communityURL, cfg.assetAPIURL, cfg.assetOwner, cfg.token)
	if err != nil {
		return err
	}
	defer client.Close()
	if cfg.auditOnly {
		return client.printAudit(ctx)
	}
	if exactPackage != nil {
		exists, err := client.hasWork(ctx, *exactPackage)
		if err != nil {
			return fmt.Errorf("check %s: %w", exactPackage.slug, err)
		}
		if exists {
			verb := "already present"
			if cfg.verifyOnly {
				verb = "verified"
			}
			fmt.Printf("community-seed: %s %s\n", exactPackage.slug, verb)
		} else if cfg.verifyOnly {
			return fmt.Errorf("verify %s: work is missing", exactPackage.slug)
		} else {
			workID, err := client.publish(ctx, *exactPackage)
			if err != nil {
				return fmt.Errorf("publish %s: %w", exactPackage.slug, err)
			}
			fmt.Printf("community-seed: %s -> %s (idempotency verified)\n", exactPackage.slug, workID)
		}
	}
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
			verb := "already present"
			if cfg.verifyOnly {
				verb = "verified"
			}
			fmt.Printf("community-seed: %s %s\n", result.slug, verb)
			continue
		}
		if cfg.verifyOnly {
			return fmt.Errorf("verify %s: work is missing", result.slug)
		}
		workID, err := client.publish(ctx, result)
		if err != nil {
			return fmt.Errorf("publish %s: %w", result.slug, err)
		}
		fmt.Printf("community-seed: %s -> %s\n", result.slug, workID)
	}
	for _, item := range curated {
		exists, err := client.hasCuratedWork(ctx, item)
		if err != nil {
			return fmt.Errorf("check %s: %w", item.Slug, err)
		}
		if exists {
			verb := "already present"
			if cfg.verifyOnly {
				verb = "verified"
			}
			fmt.Printf("community-seed: %s %s\n", item.Slug, verb)
			continue
		}
		if cfg.verifyOnly {
			return fmt.Errorf("verify %s: work is missing", item.Slug)
		}
		workID, err := client.publishCurated(ctx, item)
		if err != nil {
			return fmt.Errorf("publish %s: %w", item.Slug, err)
		}
		fmt.Printf("community-seed: %s -> %s\n", item.Slug, workID)
	}
	for _, item := range curated3D {
		exists, err := client.hasCurated3DWork(ctx, item)
		if err != nil {
			return fmt.Errorf("check %s: %w", item.Slug, err)
		}
		if exists {
			verb := "already present"
			if cfg.verifyOnly {
				verb = "verified"
			}
			fmt.Printf("community-seed: %s %s\n", item.Slug, verb)
			continue
		}
		if cfg.verifyOnly {
			return fmt.Errorf("verify %s: work is missing", item.Slug)
		}
		workID, err := client.publishCurated3D(ctx, item)
		if err != nil {
			return fmt.Errorf("publish %s: %w", item.Slug, err)
		}
		fmt.Printf("community-seed: %s -> %s\n", item.Slug, workID)
	}
	return nil
}

func loadSettings(ctx context.Context) (settings, error) {
	result := settings{
		examplesRoot:       os.Getenv("COMMUNITY_SEED_EXAMPLES_ROOT"),
		packageHandoff:     os.Getenv("COMMUNITY_SEED_PACKAGE_HANDOFF"),
		curatedFile:        os.Getenv("COMMUNITY_SEED_CURATED_MANIFEST"),
		curated3DFile:      os.Getenv("COMMUNITY_SEED_3D_MANIFEST"),
		curated3DAssetRoot: os.Getenv("COMMUNITY_SEED_3D_ASSET_ROOT"),
		communityURL:       envOr("COMMUNITY_SEED_MCP_URL", "http://127.0.0.1:8082"),
		assetAPIURL:        envOr("COMMUNITY_SEED_ASSET_API_URL", "http://127.0.0.1:8080"),
		assetOwner:         envOr("COMMUNITY_SEED_ASSET_OWNER_ID", "demo-owner"),
		token:              os.Getenv("COMMUNITY_SEED_TOKEN"),
		userMCPURL:         envOr("COMMUNITY_SEED_USER_MCP_URL", "http://127.0.0.1:8081"),
		userName:           os.Getenv("COMMUNITY_SEED_USER_NAME"),
		userPassword:       os.Getenv("COMMUNITY_SEED_USER_PASSWORD"),
		dryRun:             os.Getenv("COMMUNITY_SEED_DRY_RUN") == "1",
		auditOnly:          os.Getenv("COMMUNITY_SEED_AUDIT_ONLY") == "1",
		verifyOnly:         os.Getenv("COMMUNITY_SEED_VERIFY_ONLY") == "1",
	}
	if result.examplesRoot == "" && result.packageHandoff == "" && result.curatedFile == "" && result.curated3DFile == "" && !result.auditOnly {
		return settings{}, errors.New("provide COMMUNITY_SEED_EXAMPLES_ROOT, COMMUNITY_SEED_PACKAGE_HANDOFF, COMMUNITY_SEED_CURATED_MANIFEST, or COMMUNITY_SEED_3D_MANIFEST")
	}
	return result, nil
}

func resolveToken(ctx context.Context, cfg settings) (string, error) {
	if cfg.auditOnly || cfg.verifyOnly {
		return "", nil
	}
	if cfg.token != "" {
		return cfg.token, nil
	}
	if cfg.userName == "" || cfg.userPassword == "" {
		return "", errors.New("provide COMMUNITY_SEED_TOKEN or seed user name/password")
	}
	token, err := loginSeedUser(ctx, cfg.userMCPURL, cfg.userName, cfg.userPassword)
	if err != nil {
		return "", err
	}
	return token, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

const operationTimeout = 60 * time.Second
