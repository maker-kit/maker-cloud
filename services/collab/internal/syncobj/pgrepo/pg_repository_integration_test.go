package pgrepo_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj/pgrepo"
)

func TestPgSyncRepositoryIntegration(t *testing.T) {
	dsn := os.Getenv("COLLAB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 COLLAB_TEST_DATABASE_URL，跳过真实 PostgreSQL 集成测试")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("连接 PostgreSQL 失败: %v", err)
	}
	defer admin.Close()

	schema := fmt.Sprintf("collab_pgrepo_test_%d", time.Now().UnixNano())
	schemaSQL := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schemaSQL); err != nil {
		t.Fatalf("创建测试 schema 失败: %v", err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("解析 PostgreSQL 配置失败: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("创建测试连接池失败: %v", err)
	}
	defer func() {
		pool.Close()
		if _, dropErr := admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaSQL+" CASCADE"); dropErr != nil {
			t.Errorf("删除测试 schema 失败: %v", dropErr)
		}
	}()

	createTestTable(t, ctx, pool)
	repo := pgrepo.NewPgSyncRepository(pool)

	ownerID := uuid.NewString()
	otherOwnerID := uuid.NewString()
	objectID := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)
	record := syncobj.SyncObjectRecord{
		SyncObjectID: objectID,
		OwnerUserID:  ownerID,
		Data:         []byte("v0"),
		Version:      0,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := repo.Create(ctx, record); err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	if err := repo.Create(ctx, record); !errors.Is(err, syncobj.ErrAlreadyExists) {
		t.Fatalf("重复 Create 应返回 ErrAlreadyExists，得 %v", err)
	}

	got, err := repo.FindOwned(ctx, objectID, ownerID)
	if err != nil {
		t.Fatalf("FindOwned 失败: %v", err)
	}
	if got.SyncObjectID != objectID || got.OwnerUserID != ownerID || !bytes.Equal(got.Data, []byte("v0")) || got.Version != 0 {
		t.Fatalf("FindOwned 往返不一致: %+v", got)
	}
	if _, err := repo.FindOwned(ctx, objectID, otherOwnerID); !errors.Is(err, syncobj.ErrNotAccessible) {
		t.Fatalf("非属主 FindOwned 应返回 ErrNotAccessible，得 %v", err)
	}

	items, err := repo.ListByOwner(ctx, ownerID)
	if err != nil {
		t.Fatalf("ListByOwner 失败: %v", err)
	}
	if len(items) != 1 || items[0].SyncObjectID != objectID || items[0].Version != 0 {
		t.Fatalf("ListByOwner 结果不一致: %+v", items)
	}
	if items, err := repo.ListByOwner(ctx, otherOwnerID); err != nil || len(items) != 0 {
		t.Fatalf("非属主列表应只返回空结果: items=%+v err=%v", items, err)
	}

	conflict, err := repo.CompareAndSwap(ctx, objectID, ownerID, 9, []byte("wrong-base"))
	if err != nil {
		t.Fatalf("版本不匹配 CAS 失败: %v", err)
	}
	if conflict.Outcome != syncobj.CASConflict || conflict.NewVersion != 0 {
		t.Fatalf("版本不匹配 CAS 结果错误: %+v", conflict)
	}

	notAccessible, err := repo.CompareAndSwap(ctx, objectID, otherOwnerID, 0, []byte("stolen"))
	if err != nil {
		t.Fatalf("非属主 CAS 失败: %v", err)
	}
	if notAccessible.Outcome != syncobj.CASNotAccessible {
		t.Fatalf("非属主 CAS 应不可访问: %+v", notAccessible)
	}

	applied, err := repo.CompareAndSwap(ctx, objectID, ownerID, 0, []byte("v1"))
	if err != nil {
		t.Fatalf("CAS 命中失败: %v", err)
	}
	if applied.Outcome != syncobj.CASApplied || applied.NewVersion != 1 {
		t.Fatalf("CAS 命中结果错误: %+v", applied)
	}

	type casCallResult struct {
		result syncobj.CASResult
		err    error
	}
	start := make(chan struct{})
	results := make(chan casCallResult, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(data []byte) {
			defer wg.Done()
			<-start
			result, err := repo.CompareAndSwap(ctx, objectID, ownerID, 1, data)
			results <- casCallResult{result: result, err: err}
		}([]byte(fmt.Sprintf("concurrent-%d", i)))
	}
	close(start)
	wg.Wait()
	close(results)

	appliedCount := 0
	conflictCount := 0
	for callResult := range results {
		if callResult.err != nil {
			t.Fatalf("并发 CAS 失败: %v", callResult.err)
		}
		switch callResult.result.Outcome {
		case syncobj.CASApplied:
			appliedCount++
			if callResult.result.NewVersion != 2 {
				t.Fatalf("并发 CAS 成功版本应为 2，得 %+v", callResult.result)
			}
		case syncobj.CASConflict:
			conflictCount++
			if callResult.result.NewVersion != 2 {
				t.Fatalf("并发 CAS 冲突应回传版本 2，得 %+v", callResult.result)
			}
		default:
			t.Fatalf("并发 CAS 出现意外结果: %+v", callResult.result)
		}
	}
	if appliedCount != 1 || conflictCount != 1 {
		t.Fatalf("并发 CAS 应恰一成功一冲突: applied=%d conflict=%d", appliedCount, conflictCount)
	}

	final, err := repo.FindOwned(ctx, objectID, ownerID)
	if err != nil {
		t.Fatalf("读取并发 CAS 最终状态失败: %v", err)
	}
	if final.Version != 2 {
		t.Fatalf("并发 CAS 后最终版本应为 2，得 %d", final.Version)
	}
	if !bytes.Equal(final.Data, []byte("concurrent-0")) && !bytes.Equal(final.Data, []byte("concurrent-1")) {
		t.Fatalf("并发 CAS 后数据不是任一成功写入: %q", final.Data)
	}
}

func createTestTable(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	const tableSQL = `
		CREATE TABLE sync_objects (
			sync_object_id UUID PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			data BYTEA NOT NULL,
			version BIGINT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`
	if _, err := pool.Exec(ctx, tableSQL); err != nil {
		t.Fatalf("创建 sync_objects 表失败: %v", err)
	}
	if _, err := pool.Exec(ctx, "CREATE INDEX idx_sync_objects_owner ON sync_objects (owner_user_id)"); err != nil {
		t.Fatalf("创建 owner 索引失败: %v", err)
	}
}
