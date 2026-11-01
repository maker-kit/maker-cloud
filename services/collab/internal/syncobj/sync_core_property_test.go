package syncobj_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
)

func userID() *rapid.Generator[string] {
	return rapid.StringMatching(`u-[a-z0-9]{1,12}`)
}

func objectID() string {
	return uuid.NewString()
}

func payload(t *rapid.T, label string) []byte {
	return []byte(rapid.StringMatching(`[a-zA-Z0-9]{1,64}`).Draw(t, label))
}

func version() *rapid.Generator[int64] {
	return rapid.Int64Range(1, 1_000_000)
}

// Feature: mvp-sync, Property 2: 验签取值正确
func TestProperty2_VerifyExtractsUserID(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		uid := userID().Draw(t, "user_id")
		id := objectID()
		token := k.tokens.signFor(uid)

		if _, err := k.core.Push(context.Background(), token, syncobj.PushInput{
			SyncObjectID: id,
			BaseVersion:  syncobj.InitialVersion,
			Data:         payload(t, "data"),
		}); err != nil {
			t.Fatalf("push failed: %v", err)
		}

		rec, ok := k.repo.record(id)
		if !ok {
			t.Fatalf("created object %q not found", id)
		}
		if rec.OwnerUserID != uid {
			t.Fatalf("verified user_id %q != signed user_id %q", rec.OwnerUserID, uid)
		}
	})
}

// Feature: mvp-sync, Property 3: 坏 JWT 被拒且无副作用
func TestProperty3_BadJWTRejectedWithoutSideEffects(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		id := objectID()
		seedRecord(k.repo, id, owner, version().Draw(t, "version"), payload(t, "original"), k.clock.Now())
		before := k.repo.snapshot()

		good := k.tokens.signFor(owner)
		var bad string
		switch rapid.IntRange(0, 2).Draw(t, "bad_kind") {
		case 0:
			bad = good + "tampered"
		case 1:
			bad = "not-a-jwt"
		case 2:
			bad = k.tokens.signFor(owner)
			k.clock.advance(2 * time.Hour)
		}

		_, pushErr := k.core.Push(context.Background(), bad, syncobj.PushInput{
			SyncObjectID: id,
			BaseVersion:  1,
			Data:         payload(t, "replacement"),
		})
		_, pullErr := k.core.Pull(context.Background(), bad, syncobj.PullInput{SyncObjectID: id})
		_, listErr := k.core.List(context.Background(), bad)
		for op, err := range map[string]error{"push": pushErr, "pull": pullErr, "list": listErr} {
			if !errors.Is(err, syncobj.ErrInvalidToken) {
				t.Fatalf("%s should reject bad JWT with ErrInvalidToken, got %v", op, err)
			}
		}
		if got := k.repo.snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("bad JWT changed repository: before=%#v after=%#v", before, got)
		}
	})
}

// Feature: mvp-sync, Property 4: 缺字段推送被拒且无副作用
func TestProperty4_MissingFieldsRejectedWithoutSideEffects(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		existingID := objectID()
		seedRecord(k.repo, existingID, owner, version().Draw(t, "version"), payload(t, "original"), k.clock.Now())
		before := k.repo.snapshot()
		token := k.tokens.signFor(owner)

		in := syncobj.PushInput{
			SyncObjectID: existingID,
			BaseVersion:  1,
			Data:         payload(t, "data"),
		}
		switch rapid.IntRange(0, 2).Draw(t, "missing_kind") {
		case 0:
			in.SyncObjectID = ""
		case 1:
			in.Data = nil
		case 2:
			in.SyncObjectID = "not-a-uuid"
		}

		if _, err := k.core.Push(context.Background(), token, in); !errors.Is(err, syncobj.ErrFieldMissing) {
			t.Fatalf("expected ErrFieldMissing, got %v", err)
		}
		if got := k.repo.snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("missing-field push changed repository")
		}

		// BaseVersion is int64 and zero is the valid create marker, so absence
		// cannot be represented by the current contract. The binding layer must
		// reject an omitted JSON field before constructing PushInput.
	})
}

// Feature: mvp-sync, Property 5: 版本匹配则写入且版本单调 +1
func TestProperty5_MatchingVersionIncrementsOnce(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		id := objectID()
		initialVersion := version().Draw(t, "version")
		seedRecord(k.repo, id, owner, initialVersion, payload(t, "before"), k.clock.Now())
		nextData := payload(t, "after")

		result, err := k.core.Push(context.Background(), k.tokens.signFor(owner), syncobj.PushInput{
			SyncObjectID: id,
			BaseVersion:  initialVersion,
			Data:         nextData,
		})
		if err != nil {
			t.Fatalf("push failed: %v", err)
		}
		if result.Version != initialVersion+1 {
			t.Fatalf("version = %d, want %d", result.Version, initialVersion+1)
		}
		rec, ok := k.repo.record(id)
		if !ok {
			t.Fatalf("object disappeared")
		}
		if rec.Version != initialVersion+1 || !bytes.Equal(rec.Data, nextData) {
			t.Fatalf("stored record mismatch: version=%d data=%q", rec.Version, rec.Data)
		}
	})
}

// Feature: mvp-sync, Property 6: 新建往返且归属写定
func TestProperty6_CreateRoundtripAndOwner(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		id := objectID()
		data := payload(t, "data")
		token := k.tokens.signFor(owner)

		result, err := k.core.Push(context.Background(), token, syncobj.PushInput{
			SyncObjectID: id,
			BaseVersion:  syncobj.InitialVersion,
			Data:         data,
		})
		if err != nil {
			t.Fatalf("create failed: %v", err)
		}
		if !result.Created || result.Version != syncobj.InitialVersion {
			t.Fatalf("unexpected create result: %+v", result)
		}

		pulled, err := k.core.Pull(context.Background(), token, syncobj.PullInput{SyncObjectID: id})
		if err != nil {
			t.Fatalf("pull failed: %v", err)
		}
		if !bytes.Equal(pulled.Data, data) || pulled.Version != syncobj.InitialVersion {
			t.Fatalf("roundtrip mismatch: %+v", pulled)
		}
		rec, _ := k.repo.record(id)
		if rec.OwnerUserID != owner {
			t.Fatalf("owner = %q, want %q", rec.OwnerUserID, owner)
		}
	})
}

// Feature: mvp-sync, Property 7: 版本冲突拒绝、不覆盖、不合并、回传最新
func TestProperty7_ConflictPreservesCurrentState(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		id := objectID()
		currentVersion := rapid.Int64Range(0, 1_000_000).Draw(t, "current_version")
		currentData := payload(t, "current")
		seedRecord(k.repo, id, owner, currentVersion, currentData, k.clock.Now())

		baseVersion := currentVersion + rapid.Int64Range(1, 100).Draw(t, "version_delta")
		_, err := k.core.Push(context.Background(), k.tokens.signFor(owner), syncobj.PushInput{
			SyncObjectID: id,
			BaseVersion:  baseVersion,
			Data:         payload(t, "replacement"),
		})
		if !errors.Is(err, syncobj.ErrVersionConflict) {
			t.Fatalf("expected ErrVersionConflict, got %v", err)
		}
		var conflict *syncobj.VersionConflictError
		if !errors.As(err, &conflict) || conflict.CurrentVersion != currentVersion {
			t.Fatalf("conflict current version = %#v, want %d", conflict, currentVersion)
		}
		rec, _ := k.repo.record(id)
		if rec.Version != currentVersion || !bytes.Equal(rec.Data, currentData) {
			t.Fatalf("conflict changed object: %+v", rec)
		}
	})
}

// Feature: mvp-sync, Property 8: 并发同 base_version 推送恰一个成功、丢更新不发生
func TestProperty8_ConcurrentPushHasExactlyOneWinner(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		id := objectID()
		baseVersion := version().Draw(t, "base_version")
		seedRecord(k.repo, id, owner, baseVersion, payload(t, "original"), k.clock.Now())
		token := k.tokens.signFor(owner)

		inputs := [2]syncobj.PushInput{
			{SyncObjectID: id, BaseVersion: baseVersion, Data: payload(t, "data_a")},
			{SyncObjectID: id, BaseVersion: baseVersion, Data: payload(t, "data_b")},
		}
		results := [2]syncobj.PushResult{}
		errs := [2]error{}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		for i := range inputs {
			go func(i int) {
				defer wg.Done()
				<-start
				results[i], errs[i] = k.core.Push(context.Background(), token, inputs[i])
			}(i)
		}
		close(start)
		wg.Wait()

		successes := 0
		conflicts := 0
		winner := -1
		for i, err := range errs {
			switch {
			case err == nil:
				successes++
				winner = i
				if results[i].Version != baseVersion+1 {
					t.Fatalf("winner version = %d, want %d", results[i].Version, baseVersion+1)
				}
			case errors.Is(err, syncobj.ErrVersionConflict):
				conflicts++
				var conflict *syncobj.VersionConflictError
				if !errors.As(err, &conflict) || conflict.CurrentVersion != baseVersion+1 {
					t.Fatalf("conflict did not report +1 version: %#v", conflict)
				}
			default:
				t.Fatalf("unexpected concurrent push error: %v", err)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("successes=%d conflicts=%d, want exactly one each", successes, conflicts)
		}

		rec, _ := k.repo.record(id)
		if rec.Version != baseVersion+1 {
			t.Fatalf("final version = %d, want %d", rec.Version, baseVersion+1)
		}
		if !bytes.Equal(rec.Data, inputs[winner].Data) {
			t.Fatalf("final data is not the winning write")
		}
	})
}

// Feature: mvp-sync, Property 9: 数据隔离——非属主被拒且数据不变
func TestProperty9_NonOwnerRejectedWithoutMutation(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		other := owner + "-other"
		id := objectID()
		currentVersion := rapid.Int64Range(0, 1_000_000).Draw(t, "version")
		currentData := payload(t, "current")
		seedRecord(k.repo, id, owner, currentVersion, currentData, k.clock.Now())
		before := k.repo.snapshot()
		otherToken := k.tokens.signFor(other)

		_, pushErr := k.core.Push(context.Background(), otherToken, syncobj.PushInput{
			SyncObjectID: id,
			BaseVersion:  currentVersion,
			Data:         payload(t, "intrusion"),
		})
		_, pullErr := k.core.Pull(context.Background(), otherToken, syncobj.PullInput{SyncObjectID: id})
		requireNotAccessible(t, pushErr)
		requireNotAccessible(t, pullErr)

		if got := k.repo.snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("non-owner request changed repository")
		}
		rec, _ := k.repo.record(id)
		if rec.Version != currentVersion || !bytes.Equal(rec.Data, currentData) {
			t.Fatalf("non-owner request changed object: %+v", rec)
		}
	})
}

// Feature: mvp-sync, Property 10: 列表只含自己的对象且版本如实
func TestProperty10_ListIsOwnerScopedAndAccurate(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		requester := userID().Draw(t, "requester")
		other := requester + "-other"
		expected := make(map[string]int64)
		for i, n := 0, rapid.IntRange(0, 8).Draw(t, "requester_count"); i < n; i++ {
			id := objectID()
			v := rapid.Int64Range(0, 1_000_000).Draw(t, "requester_version")
			seedRecord(k.repo, id, requester, v, payload(t, "data"), k.clock.Now())
			expected[id] = v
		}
		for i, n := 0, rapid.IntRange(0, 8).Draw(t, "other_count"); i < n; i++ {
			id := objectID()
			v := rapid.Int64Range(0, 1_000_000).Draw(t, "other_version")
			seedRecord(k.repo, id, other, v, payload(t, "data"), k.clock.Now())
		}

		result, err := k.core.List(context.Background(), k.tokens.signFor(requester))
		if err != nil {
			t.Fatalf("list failed: %v", err)
		}
		if len(result.Items) != len(expected) {
			t.Fatalf("listed %d items, want %d", len(result.Items), len(expected))
		}
		for _, item := range result.Items {
			wantVersion, belongs := expected[item.SyncObjectID]
			if !belongs {
				t.Fatalf("list leaked object %q", item.SyncObjectID)
			}
			if item.Version != wantVersion {
				t.Fatalf("object %q version = %d, want %d", item.SyncObjectID, item.Version, wantVersion)
			}
			delete(expected, item.SyncObjectID)
		}
		if len(expected) != 0 {
			t.Fatalf("list missed %d owned objects", len(expected))
		}
	})
}

// Feature: mvp-sync, Property 11: 拉取返回最新数据与版本并如实判定端是否最新
func TestProperty11_PullReturnsLatestAndUpToDate(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		id := objectID()
		currentVersion := rapid.Int64Range(0, 1_000_000).Draw(t, "version")
		currentData := payload(t, "current")
		seedRecord(k.repo, id, owner, currentVersion, currentData, k.clock.Now())
		token := k.tokens.signFor(owner)

		lower := currentVersion - 1
		equal := currentVersion
		higher := currentVersion + 1
		cases := []struct {
			name     string
			known    *int64
			upToDate bool
		}{
			{name: "unknown", upToDate: false},
			{name: "lower", known: &lower, upToDate: false},
			{name: "equal", known: &equal, upToDate: true},
			{name: "higher", known: &higher, upToDate: true},
		}
		for _, tc := range cases {
			result, err := k.core.Pull(context.Background(), token, syncobj.PullInput{
				SyncObjectID: id,
				KnownVersion: tc.known,
			})
			if err != nil {
				t.Fatalf("%s pull failed: %v", tc.name, err)
			}
			if result.Version != currentVersion || !bytes.Equal(result.Data, currentData) {
				t.Fatalf("%s pull returned stale content: %+v", tc.name, result)
			}
			if result.UpToDate != tc.upToDate {
				t.Fatalf("%s UpToDate = %v, want %v", tc.name, result.UpToDate, tc.upToDate)
			}
		}
	})
}

// Feature: mvp-sync, Property 12: 拉取不存在被拒
func TestProperty12_PullMissingObjectRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := newHarness(t)
		owner := userID().Draw(t, "owner")
		before := k.repo.count()
		_, err := k.core.Pull(context.Background(), k.tokens.signFor(owner), syncobj.PullInput{
			SyncObjectID: objectID(),
		})
		requireNotAccessible(t, err)
		if k.repo.count() != before {
			t.Fatalf("pull missing object changed repository size")
		}
	})
}
