package work_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

type kit struct {
	core   work.Work
	repo   *memRepo
	clk    *fakeClock
	signer *testSigner
}

func setup(t *rapid.T) kit {
	repo := newMemRepo()
	clk := newFakeClock()
	signer, verifier, err := newTestSigner(clk)
	if err != nil {
		t.Fatalf("构造签名器失败: %v", err)
	}
	core := work.NewWorkCore(repo, verifier, clk, &seqIDGen{}, acceptingInspector{})
	return kit{core: core, repo: repo, clk: clk, signer: signer}
}

func userID() *rapid.Generator[string] { return rapid.StringMatching(`u-[a-z0-9]{1,12}`) }

// title 生成非空白标题（至少一个可见字符）——与核「TrimSpace 非空」语义一致。
func title() *rapid.Generator[string] { return rapid.StringMatching(`[a-zA-Z0-9]{1,30}`) }

func oneArtifact(t *rapid.T) []work.ArtifactRef {
	return []work.ArtifactRef{{
		URL:  rapid.StringMatching(`https://[a-z]{3,10}\.example/[a-z0-9]{1,8}`).Draw(t, "url"),
		Kind: rapid.SampledFrom([]string{"project", "thumbnail"}).Draw(t, "kind"),
	}}
}

func studioArtifacts() []work.ArtifactRef {
	projectSize, thumbnailSize, formatVersion := int64(1024), int64(256), 3
	return []work.ArtifactRef{
		{
			URL:  "cavo-object:owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/11111111111111111111111111111111",
			Kind: "project", MimeType: "application/zip",
			SHA256:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			SizeBytes: &projectSize, FormatVersion: &formatVersion,
		},
		{
			URL:  "cavo-object:owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/22222222222222222222222222222222",
			Kind: "thumbnail", MimeType: "image/png",
			SHA256:    "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
			SizeBytes: &thumbnailSize,
		},
	}
}

// Feature: mvp-gallery, Property 2: 验签取值正确
func TestProperty2_VerifyExtractsUserID(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		token := k.signer.signFor(uid)
		// 用发布路径观察核取出的 user_id：发布后详情的 publisher_user_id 即核验签取出的值。
		res, err := k.core.Publish(context.Background(), token, work.PublishInput{Title: "t", Artifacts: oneArtifact(t)})
		if err != nil {
			t.Fatalf("发布失败: %v", err)
		}
		d, _ := k.core.Get(context.Background(), res.WorkID)
		if d.PublisherUserID != uid {
			t.Fatalf("验签取出的 user_id %q ≠ 签入 %q", d.PublisherUserID, uid)
		}
	})
}

// Feature: mvp-gallery, Property 3: 坏 JWT 被拒且无副作用
func TestProperty3_BadJWTRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		good := k.signer.signFor(uid)
		// 先放一件合法作品，作为「删除坏 token」的目标。
		res, _ := k.core.Publish(context.Background(), good, work.PublishInput{Title: "t", Artifacts: oneArtifact(t)})
		countBefore := k.repo.count()

		kind := rapid.IntRange(0, 2).Draw(t, "kind")
		var bad string
		switch kind {
		case 0:
			bad = good + "x" // 篡改
		case 1:
			bad = rapid.StringMatching(`[a-z]{1,10}`).Draw(t, "garbage") // 格式非法
		case 2:
			bad = k.signer.signFor(uid)  // 此刻签（exp = now+1h）
			k.clk.advance(2 * time.Hour) // 快进越过 TTL，使其过期
		}

		if _, err := k.core.Publish(context.Background(), bad, work.PublishInput{Title: "t2", Artifacts: oneArtifact(t)}); !errors.Is(err, work.ErrInvalidToken) {
			t.Fatalf("坏 token 发布应拒 ErrInvalidToken，得 %v", err)
		}
		if err := k.core.Delete(context.Background(), bad, res.WorkID); !errors.Is(err, work.ErrInvalidToken) {
			t.Fatalf("坏 token 删除应拒 ErrInvalidToken，得 %v", err)
		}
		if k.repo.count() != countBefore {
			t.Fatalf("坏 token 不应改动作品数量")
		}
	})
}

// Feature: mvp-gallery, Property 4: 发布往返
func TestProperty4_PublishRoundtrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		ttl := title().Draw(t, "title")
		desc := rapid.StringMatching(`[a-zA-Z0-9 ]{0,40}`).Draw(t, "desc")
		arts := oneArtifact(t)
		token := k.signer.signFor(uid)

		res, err := k.core.Publish(context.Background(), token, work.PublishInput{Title: ttl, Description: desc, Artifacts: arts})
		if err != nil {
			t.Fatalf("发布失败: %v", err)
		}
		d, err := k.core.Get(context.Background(), res.WorkID)
		if err != nil {
			t.Fatalf("详情失败: %v", err)
		}
		if d.Title != ttl || d.Description != desc || d.PublisherUserID != uid {
			t.Fatalf("往返不一致: %+v", d)
		}
		if len(d.Artifacts) != len(arts) || d.Artifacts[0].URL != arts[0].URL {
			t.Fatalf("产物引用不一致")
		}
	})
}

// Feature: mvp-gallery, Property 5: 缺必填字段被拒且无副作用
func TestProperty5_MissingFieldRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		token := k.signer.signFor(uid)

		which := rapid.IntRange(0, 1).Draw(t, "which")
		in := work.PublishInput{Title: title().Draw(t, "title"), Artifacts: oneArtifact(t)}
		if which == 0 {
			in.Title = rapid.SampledFrom([]string{"", "   ", "\t"}).Draw(t, "blank")
		} else {
			in.Artifacts = nil
		}
		if _, err := k.core.Publish(context.Background(), token, in); !errors.Is(err, work.ErrFieldMissing) {
			t.Fatalf("应返回 ErrFieldMissing，得 %v", err)
		}
		if k.repo.count() != 0 {
			t.Fatalf("不应新增作品")
		}
	})
}

// Feature: mvp-gallery, Property 6: work_id 全局唯一
func TestProperty6_WorkIDUnique(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		token := k.signer.signFor(uid)
		n := rapid.IntRange(1, 20).Draw(t, "n")
		seen := map[string]bool{}
		for i := 0; i < n; i++ {
			res, err := k.core.Publish(context.Background(), token, work.PublishInput{Title: "t", Artifacts: oneArtifact(t)})
			if err != nil {
				t.Fatalf("发布失败: %v", err)
			}
			if seen[res.WorkID] {
				t.Fatalf("work_id 重复: %s", res.WorkID)
			}
			seen[res.WorkID] = true
		}
	})
}

// Feature: mvp-gallery, Property 7: 发布者 user_id 不可变
func TestProperty7_PublisherImmutable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		token := k.signer.signFor(uid)
		res, _ := k.core.Publish(context.Background(), token, work.PublishInput{Title: "t", Artifacts: oneArtifact(t)})

		// 多次读取/检索后发布者始终不变（核无修改发布者的路径）。
		reps := rapid.IntRange(1, 5).Draw(t, "reps")
		for i := 0; i < reps; i++ {
			d, _ := k.core.Get(context.Background(), res.WorkID)
			if d.PublisherUserID != uid {
				t.Fatalf("发布者被改: %q", d.PublisherUserID)
			}
			_, _ = k.core.List(context.Background(), work.ListQuery{Limit: 10, Offset: 0})
		}
	})
}

// Feature: mvp-gallery, Property 8: 发布者过滤只返回该发布者的作品
func TestProperty8_PublisherFilter(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uidA := "u-aaa"
		uidB := "u-bbb"
		tokA := k.signer.signFor(uidA)
		tokB := k.signer.signFor(uidB)
		na := rapid.IntRange(1, 6).Draw(t, "na")
		nb := rapid.IntRange(0, 6).Draw(t, "nb")
		for i := 0; i < na; i++ {
			_, _ = k.core.Publish(context.Background(), tokA, work.PublishInput{Title: "a", Artifacts: oneArtifact(t)})
		}
		for i := 0; i < nb; i++ {
			_, _ = k.core.Publish(context.Background(), tokB, work.PublishInput{Title: "b", Artifacts: oneArtifact(t)})
		}
		res, err := k.core.List(context.Background(), work.ListQuery{PublisherUserID: &uidA, Limit: 100, Offset: 0})
		if err != nil {
			t.Fatalf("列表失败: %v", err)
		}
		if len(res.Items) != na {
			t.Fatalf("应返回 A 的 %d 件，得 %d", na, len(res.Items))
		}
		for _, it := range res.Items {
			if it.PublisherUserID != uidA {
				t.Fatalf("混入他人作品: %q", it.PublisherUserID)
			}
		}
	})
}

// Feature: mvp-gallery, Property 9: 分页不重不漏
func TestProperty9_PaginationNoDupNoMiss(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		token := k.signer.signFor(uid)
		total := rapid.IntRange(0, 25).Draw(t, "total")
		for i := 0; i < total; i++ {
			_, _ = k.core.Publish(context.Background(), token, work.PublishInput{Title: "t", Artifacts: oneArtifact(t)})
		}
		limit := rapid.IntRange(1, 10).Draw(t, "limit")

		seen := map[string]bool{}
		offset := 0
		for {
			res, err := k.core.List(context.Background(), work.ListQuery{Limit: limit, Offset: offset})
			if err != nil {
				t.Fatalf("列表失败: %v", err)
			}
			if len(res.Items) == 0 {
				break
			}
			if len(res.Items) > limit {
				t.Fatalf("单页超过 limit")
			}
			for _, it := range res.Items {
				if seen[it.WorkID] {
					t.Fatalf("重复项: %s", it.WorkID)
				}
				seen[it.WorkID] = true
			}
			offset += limit
			if offset > total+limit {
				t.Fatalf("分页未收敛")
			}
		}
		if len(seen) != total {
			t.Fatalf("漏项: 覆盖 %d / 应 %d", len(seen), total)
		}
	})
}

// Feature: mvp-gallery, Property 10: 非法分页被拒
func TestProperty10_InvalidPaginationRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		kind := rapid.IntRange(0, 2).Draw(t, "kind")
		q := work.ListQuery{Limit: 10, Offset: 0}
		switch kind {
		case 0:
			q.Limit = rapid.IntRange(-5, 0).Draw(t, "negLimit")
		case 1:
			q.Offset = rapid.IntRange(-5, -1).Draw(t, "negOffset")
		case 2:
			q.Limit = rapid.IntRange(work.ListLimitMax+1, work.ListLimitMax+50).Draw(t, "overLimit")
		}
		res, err := k.core.List(context.Background(), q)
		if !errors.Is(err, work.ErrInvalidPagination) {
			t.Fatalf("应返回 ErrInvalidPagination，得 %v", err)
		}
		if len(res.Items) != 0 {
			t.Fatalf("非法分页不应返回数据")
		}
	})
}

// Feature: mvp-gallery, Property 11: 详情不存在被拒
func TestProperty11_GetNotFound(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		missing := rapid.StringMatching(`missing-[a-z0-9]{1,8}`).Draw(t, "missing")
		if _, err := k.core.Get(context.Background(), missing); !errors.Is(err, work.ErrWorkNotFound) {
			t.Fatalf("应返回 ErrWorkNotFound，得 %v", err)
		}
	})
}

// Feature: mvp-gallery, Property 12: 删除归属
func TestProperty12_DeleteOwnership(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		owner := "u-owner"
		other := "u-other"
		ownerTok := k.signer.signFor(owner)
		otherTok := k.signer.signFor(other)

		res, _ := k.core.Publish(context.Background(), ownerTok, work.PublishInput{Title: "t", Artifacts: oneArtifact(t)})

		// 非属主删：拒 ErrForbidden，作品仍在。
		if err := k.core.Delete(context.Background(), otherTok, res.WorkID); !errors.Is(err, work.ErrForbidden) {
			t.Fatalf("非属主删应拒 ErrForbidden，得 %v", err)
		}
		if _, err := k.core.Get(context.Background(), res.WorkID); err != nil {
			t.Fatalf("被拒后作品应仍可查: %v", err)
		}

		// 属主删：成功，随后详情不存在。
		if err := k.core.Delete(context.Background(), ownerTok, res.WorkID); err != nil {
			t.Fatalf("属主删应成功: %v", err)
		}
		if _, err := k.core.Get(context.Background(), res.WorkID); !errors.Is(err, work.ErrWorkNotFound) {
			t.Fatalf("删后应不存在，得 %v", err)
		}
	})
}

// Feature: mvp-gallery, Property 13: 删除不存在被拒
func TestProperty13_DeleteNotFound(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := setup(t)
		uid := userID().Draw(t, "uid")
		token := k.signer.signFor(uid)
		missing := rapid.StringMatching(`missing-[a-z0-9]{1,8}`).Draw(t, "missing")
		if err := k.core.Delete(context.Background(), token, missing); !errors.Is(err, work.ErrWorkNotFound) {
			t.Fatalf("应返回 ErrWorkNotFound，得 %v", err)
		}
	})
}

func TestStudioPublishIdempotencyAndConflict(t *testing.T) {
	k := setupRapidKit(t)
	token := k.signer.signFor("u-studio")
	clientID := "8461f170-4e41-4b4a-9ab7-48d3833c5447"
	in := work.PublishInput{
		ClientPublishID: &clientID,
		Title:           " Studio work ",
		Description:     "snapshot",
		Artifacts:       studioArtifacts(),
		Category:        category(work.CategoryFurniture),
	}

	first, err := k.core.Publish(context.Background(), token, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Artifacts[0], in.Artifacts[1] = in.Artifacts[1], in.Artifacts[0]
	second, err := k.core.Publish(context.Background(), token, in)
	if err != nil {
		t.Fatal(err)
	}
	if first.WorkID != second.WorkID || k.repo.count() != 1 {
		t.Fatalf("idempotent replay = (%q, %q, count=%d)", first.WorkID, second.WorkID, k.repo.count())
	}

	in.Category = category(work.CategoryGlass)
	if _, err := k.core.Publish(context.Background(), token, in); !errors.Is(err, work.ErrPublishConflict) {
		t.Fatalf("different payload error = %v, want conflict", err)
	}
}

func TestStudioPublishStrictValidationDoesNotAffectLegacy(t *testing.T) {
	k := setupRapidKit(t)
	token := k.signer.signFor("u-compat")
	legacy := work.PublishInput{
		Title:     "legacy",
		Artifacts: []work.ArtifactRef{{URL: "https://legacy.example/project.cavo", Kind: "project"}},
	}
	first, err := k.core.Publish(context.Background(), token, legacy)
	if err != nil {
		t.Fatal(err)
	}
	second, err := k.core.Publish(context.Background(), token, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if first.WorkID == second.WorkID || k.repo.count() != 2 {
		t.Fatalf("legacy calls must create distinct works: %+v %+v", first, second)
	}

	clientID := "e1af31fa-8375-4d94-bd3e-5535c9fd4500"
	legacy.ClientPublishID = &clientID
	if _, err := k.core.Publish(context.Background(), token, legacy); !errors.Is(err, work.ErrInvalidStudioPublish) {
		t.Fatalf("strict Studio error = %v", err)
	}
}

func TestListProjectsThumbnail(t *testing.T) {
	k := setupRapidKit(t)
	token := k.signer.signFor("u-list")
	clientID := "90662e3f-95b1-44d6-8374-b417e845766c"
	_, err := k.core.Publish(context.Background(), token, work.PublishInput{
		ClientPublishID: &clientID, Title: "with thumbnail", Artifacts: studioArtifacts(),
	})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := k.core.List(context.Background(), work.ListQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Thumbnail == nil || listed.Items[0].Thumbnail.Kind != "thumbnail" {
		t.Fatalf("thumbnail projection = %+v", listed.Items)
	}
}

func TestUpdateRequiresOwnerAndReplacesEditableFields(t *testing.T) {
	k := setupRapidKit(t)
	ownerToken := k.signer.signFor("u-owner")
	otherToken := k.signer.signFor("u-other")
	published, err := k.core.Publish(context.Background(), ownerToken, work.PublishInput{
		Title: "legacy", Artifacts: oneLegacyArtifact(),
	})
	if err != nil {
		t.Fatal(err)
	}
	input := work.UpdateInput{
		Title: " Updated ", Description: "new", Artifacts: studioArtifacts(),
		Category: category(work.CategoryFurniture), Attribution: sourceAttribution(),
	}
	if _, err := k.core.Update(context.Background(), otherToken, published.WorkID, input); !errors.Is(err, work.ErrForbidden) {
		t.Fatalf("foreign update error = %v", err)
	}
	result, err := k.core.Update(context.Background(), ownerToken, published.WorkID, input)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := k.core.Get(context.Background(), published.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	if result.WorkID != published.WorkID || detail.Title != "Updated" || detail.Description != "new" ||
		len(detail.Artifacts) != 2 || detail.Category != work.CategoryFurniture || detail.Support != work.SupportEditable ||
		detail.Attribution == nil || !detail.UpdatedAt.After(detail.CreatedAt) {
		t.Fatalf("updated work = %+v result=%+v", detail, result)
	}
}

func TestUpdateAssetFailureKeepsExistingWork(t *testing.T) {
	repo := newMemRepo()
	clk := newFakeClock()
	signer, verifier, err := newTestSigner(clk)
	if err != nil {
		t.Fatal(err)
	}
	core := work.NewWorkCore(repo, verifier, clk, &seqIDGen{}, failingInspector{})
	token := signer.signFor("u-owner")
	published, err := core.Publish(context.Background(), token, work.PublishInput{
		Title: "before", Artifacts: oneLegacyArtifact(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = core.Update(context.Background(), token, published.WorkID, work.UpdateInput{
		Title: "after", Artifacts: studioArtifacts(),
	})
	if !errors.Is(err, work.ErrAssetUnavailable) {
		t.Fatalf("asset failure = %v", err)
	}
	detail, err := core.Get(context.Background(), published.WorkID)
	if err != nil || detail.Title != "before" {
		t.Fatalf("work changed after failed inspection: %+v err=%v", detail, err)
	}
}

func oneLegacyArtifact() []work.ArtifactRef {
	return []work.ArtifactRef{{URL: "https://legacy.example/project.cavo", Kind: "project"}}
}

func inspirationArtifact() []work.ArtifactRef {
	size := int64(512)
	return []work.ArtifactRef{{
		URL:  "cavo-object:owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/33333333333333333333333333333333",
		Kind: "thumbnail", MimeType: "image/jpeg",
		SHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", SizeBytes: &size,
	}}
}

func modelAssetArtifacts() []work.ArtifactRef {
	modelSize, thumbnailSize := int64(4096), int64(512)
	return []work.ArtifactRef{
		{
			URL:  "cavo-object:owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/44444444444444444444444444444444",
			Kind: "model", MimeType: "model/gltf-binary",
			SHA256: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", SizeBytes: &modelSize,
		},
		{
			URL:  "cavo-object:owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/55555555555555555555555555555555",
			Kind: "thumbnail", MimeType: "image/jpeg",
			SHA256: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff", SizeBytes: &thumbnailSize,
		},
	}
}

func sourceAttribution() *work.SourceAttribution {
	return &work.SourceAttribution{
		OriginalTitle: "Museum object", Creator: "Original maker",
		SourceURL: "https://museum.example/object", LicenseID: "CC0-1.0",
		LicenseURL: "https://creativecommons.org/publicdomain/zero/1.0/",
	}
}

func category(value work.Category) *work.Category { return &value }

func support(value work.Support) *work.Support { return &value }

func TestStructuredMetadataDerivesSupportAndPreservesLegacy(t *testing.T) {
	k := setupRapidKit(t)
	token := k.signer.signFor("u-metadata")
	editableID := "02c74cf8-4772-42c2-b5d8-f1be610625d4"
	editable, err := k.core.Publish(context.Background(), token, work.PublishInput{
		ClientPublishID: &editableID, Title: "Table", Artifacts: studioArtifacts(),
		Category: category(work.CategoryFurniture),
	})
	if err != nil {
		t.Fatal(err)
	}
	editableDetail, err := k.core.Get(context.Background(), editable.WorkID)
	if err != nil || editableDetail.Category != work.CategoryFurniture || editableDetail.Support != work.SupportEditable {
		t.Fatalf("editable metadata = %+v err=%v", editableDetail, err)
	}

	inspirationID := "d5c56b3c-3f70-4f4c-a375-7f9e67f86f17"
	inspiration, err := k.core.Publish(context.Background(), token, work.PublishInput{
		ClientPublishID: &inspirationID, Title: "Glass study", Artifacts: inspirationArtifact(),
		Category: category(work.CategoryGlass), Attribution: sourceAttribution(),
	})
	if err != nil {
		t.Fatal(err)
	}
	inspirationDetail, err := k.core.Get(context.Background(), inspiration.WorkID)
	if err != nil || inspirationDetail.Category != work.CategoryGlass || inspirationDetail.Support != work.SupportInspiration ||
		inspirationDetail.Attribution == nil || inspirationDetail.Attribution.Creator != "Original maker" {
		t.Fatalf("inspiration metadata = %+v err=%v", inspirationDetail, err)
	}

	assetID := "7b1e0f56-1f0c-4b55-99c1-245191643d43"
	asset, err := k.core.Publish(context.Background(), token, work.PublishInput{
		ClientPublishID: &assetID, Title: "Toy car GLB", Artifacts: modelAssetArtifacts(),
		Category: category(work.CategoryToy), Attribution: sourceAttribution(),
	})
	if err != nil {
		t.Fatal(err)
	}
	assetDetail, err := k.core.Get(context.Background(), asset.WorkID)
	if err != nil || assetDetail.Category != work.CategoryToy || assetDetail.Support != work.SupportAsset ||
		len(assetDetail.Artifacts) != 2 || assetDetail.Artifacts[0].Kind != "model" {
		t.Fatalf("3D asset metadata = %+v err=%v", assetDetail, err)
	}

	invalidID := "84ec4297-1b52-4d21-8bfe-82ccf6c1b095"
	_, err = k.core.Publish(context.Background(), token, work.PublishInput{
		ClientPublishID: &invalidID, Title: "Unattributed image", Artifacts: inspirationArtifact(),
		Category: category(work.CategoryGlass),
	})
	if !errors.Is(err, work.ErrInvalidMetadata) {
		t.Fatalf("unattributed inspiration error = %v", err)
	}

	legacy, err := k.core.Publish(context.Background(), token, work.PublishInput{
		Title: "legacy", Artifacts: oneLegacyArtifact(), Category: category(work.CategoryNameplate),
		Attribution: sourceAttribution(),
	})
	if err != nil {
		t.Fatal(err)
	}
	legacyDetail, err := k.core.Get(context.Background(), legacy.WorkID)
	if err != nil || legacyDetail.Category != work.CategoryUncategorized || legacyDetail.Support != work.SupportUnknown ||
		legacyDetail.Attribution != nil {
		t.Fatalf("legacy metadata = %+v err=%v", legacyDetail, err)
	}
}

func TestListMetadataFiltersAndMineUseJWTSubject(t *testing.T) {
	k := setupRapidKit(t)
	tokenA := k.signer.signFor("u-a")
	tokenB := k.signer.signFor("u-b")
	publish := func(token, id, title string, categoryValue work.Category, artifacts []work.ArtifactRef, attribution *work.SourceAttribution) {
		t.Helper()
		_, err := k.core.Publish(context.Background(), token, work.PublishInput{
			ClientPublishID: &id, Title: title, Category: category(categoryValue),
			Artifacts: artifacts, Attribution: attribution,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	publish(tokenA, "34058f3d-177c-4c67-bf62-0ff39ae0f208", "A furniture", work.CategoryFurniture, studioArtifacts(), nil)
	publish(tokenA, "dcf76aa8-56db-450a-aa32-bfd61a4e927c", "A glass", work.CategoryGlass, inspirationArtifact(), sourceAttribution())
	publish(tokenB, "9ea4388a-82b8-43aa-a766-db60c29a5ae5", "B glass", work.CategoryGlass, studioArtifacts(), nil)
	if _, err := k.core.Publish(context.Background(), tokenB, work.PublishInput{Title: "legacy", Artifacts: oneLegacyArtifact()}); err != nil {
		t.Fatal(err)
	}

	result, err := k.core.List(context.Background(), work.ListQuery{
		Mine: true, Token: tokenA, Category: category(work.CategoryGlass), Support: support(work.SupportInspiration), Limit: 10,
	})
	if err != nil || len(result.Items) != 1 || result.Items[0].Title != "A glass" || result.Items[0].PublisherUserID != "u-a" {
		t.Fatalf("mine result = %+v err=%v", result, err)
	}

	glass, err := k.core.List(context.Background(), work.ListQuery{Category: category(work.CategoryGlass), Limit: 1, Offset: 1})
	if err != nil || len(glass.Items) != 1 || glass.Items[0].Category != work.CategoryGlass {
		t.Fatalf("filtered pagination = %+v err=%v", glass, err)
	}
	legacy, err := k.core.List(context.Background(), work.ListQuery{
		Category: category(work.CategoryUncategorized), Support: support(work.SupportUnknown), Limit: 10,
	})
	if err != nil || len(legacy.Items) != 1 || legacy.Items[0].Title != "legacy" {
		t.Fatalf("legacy filter = %+v err=%v", legacy, err)
	}

	uid := "u-a"
	_, err = k.core.List(context.Background(), work.ListQuery{Mine: true, Token: tokenA, PublisherUserID: &uid, Limit: 10})
	if !errors.Is(err, work.ErrInvalidMetadata) {
		t.Fatalf("mine plus publisher error = %v", err)
	}
	_, err = k.core.List(context.Background(), work.ListQuery{Mine: true, Token: "invalid", Limit: 10})
	if !errors.Is(err, work.ErrInvalidToken) {
		t.Fatalf("invalid mine token error = %v", err)
	}
	badCategory := work.Category("glass-photo")
	_, err = k.core.List(context.Background(), work.ListQuery{Category: &badCategory, Limit: 10})
	if !errors.Is(err, work.ErrInvalidMetadata) {
		t.Fatalf("invalid category error = %v", err)
	}
}

func setupRapidKit(t *testing.T) kit {
	t.Helper()
	repo := newMemRepo()
	clk := newFakeClock()
	signer, verifier, err := newTestSigner(clk)
	if err != nil {
		t.Fatal(err)
	}
	return kit{
		core: work.NewWorkCore(repo, verifier, clk, &seqIDGen{}, acceptingInspector{}),
		repo: repo, clk: clk, signer: signer,
	}
}
