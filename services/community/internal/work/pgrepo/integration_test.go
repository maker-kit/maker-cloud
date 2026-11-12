package pgrepo

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

func TestPostgresMetadataFilteringAndBackfill(t *testing.T) {
	databaseURL := os.Getenv("COMMUNITY_PG_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set COMMUNITY_PG_TEST_DATABASE_URL for isolated PostgreSQL coverage")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE works"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "TRUNCATE works") })
	repository := NewPgWorkRepository(pool)
	base := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	thumbnailSize := int64(10)
	attribution := &work.SourceAttribution{
		OriginalTitle: "Original", Creator: "Maker", SourceURL: "https://museum.example/object",
		LicenseID: "CC0-1.0", LicenseURL: "https://creativecommons.org/publicdomain/zero/1.0/",
	}
	records := []work.WorkRecord{
		{
			WorkID: "00000000-0000-0000-0000-000000000001", PublisherUserID: "u-a", Title: "Glass inspiration",
			Artifacts: []work.ArtifactRef{{Kind: "thumbnail", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SizeBytes: &thumbnailSize}},
			Category:  work.CategoryGlass, Support: work.SupportInspiration, Attribution: attribution,
			CreatedAt: base.Add(3 * time.Minute), UpdatedAt: base.Add(3 * time.Minute),
		},
		{
			WorkID: "00000000-0000-0000-0000-000000000002", PublisherUserID: "u-b", Title: "Glass project",
			Artifacts: []work.ArtifactRef{{Kind: "project", SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
			Category:  work.CategoryGlass, Support: work.SupportEditable,
			CreatedAt: base.Add(2 * time.Minute), UpdatedAt: base.Add(2 * time.Minute),
		},
		{
			WorkID: "00000000-0000-0000-0000-000000000003", PublisherUserID: "u-a", Title: "Legacy", Description: "legacy",
			Artifacts: []work.ArtifactRef{{Kind: "thumbnail", SHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}},
			CreatedAt: base, UpdatedAt: base,
		},
		{
			WorkID: "00000000-0000-0000-0000-000000000004", PublisherUserID: "u-a", Title: "Newer furniture",
			Artifacts: []work.ArtifactRef{{Kind: "project", SHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}},
			Category:  work.CategoryFurniture, Support: work.SupportEditable,
			CreatedAt: base.Add(4 * time.Minute), UpdatedAt: base.Add(4 * time.Minute),
		},
	}
	for _, record := range records {
		if err := repository.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
	}

	items, err := repository.List(ctx, work.ListQuery{
		Category: categoryAddress(work.CategoryGlass), Support: supportAddress(work.SupportInspiration), Limit: 1,
	})
	if err != nil || len(items) != 1 || items[0].WorkID != records[0].WorkID {
		t.Fatalf("filtered list = %+v err=%v", items, err)
	}
	legacy, err := repository.List(ctx, work.ListQuery{
		Category: categoryAddress(work.CategoryUncategorized), Support: supportAddress(work.SupportUnknown), Limit: 10,
	})
	if err != nil || len(legacy) != 1 || legacy[0].WorkID != records[2].WorkID {
		t.Fatalf("legacy list = %+v err=%v", legacy, err)
	}
	detail, err := repository.FindByID(ctx, records[0].WorkID)
	if err != nil || detail.Attribution == nil || detail.Attribution.Creator != "Maker" {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}

	plan := MetadataBackfillPlan{Version: 1, Items: []MetadataBackfillItem{{
		Match: MetadataBackfillMatch{Title: "Legacy", Description: "legacy", Artifacts: []MetadataBackfillArtifactRef{{
			Kind: "thumbnail", SHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		}}},
		Category: work.CategoryPattern, Support: work.SupportInspiration, Attribution: attribution,
	}}}
	dryRun, err := repository.BackfillMetadata(ctx, plan, false)
	if err != nil || dryRun.Changed != 1 {
		t.Fatalf("dry-run = %+v err=%v", dryRun, err)
	}
	unchanged, err := repository.FindByID(ctx, records[2].WorkID)
	if err != nil || unchanged.Category != "" || unchanged.Support != "" {
		t.Fatalf("dry-run changed row: %+v err=%v", unchanged, err)
	}
	applied, err := repository.BackfillMetadata(ctx, plan, true)
	if err != nil || applied.Changed != 1 {
		t.Fatalf("apply = %+v err=%v", applied, err)
	}
	updated, err := repository.FindByID(ctx, records[2].WorkID)
	if err != nil || updated.Category != work.CategoryPattern || updated.Support != work.SupportInspiration {
		t.Fatalf("updated row = %+v err=%v", updated, err)
	}
	repeated, err := repository.BackfillMetadata(ctx, plan, true)
	if err != nil || repeated.Unchanged != 1 || repeated.Changed != 0 {
		t.Fatalf("repeated apply = %+v err=%v", repeated, err)
	}
}

func categoryAddress(value work.Category) *work.Category { return &value }

func supportAddress(value work.Support) *work.Support { return &value }
