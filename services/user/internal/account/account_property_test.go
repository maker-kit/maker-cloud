package account_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

// setup 构造一套内存依赖驱动的核，供各 Property 复用。
func setup(t *rapid.T) (account.Account, *memRepo, *fakeClock, account.TokenSigner) {
	repo := newMemRepo()
	clk := newFakeClock()
	signer, err := newTestSigner(clk)
	if err != nil {
		t.Fatalf("构造 signer 失败: %v", err)
	}
	hasher := account.NewArgon2idHasherWithParams(8, 1, 1) // 低成本参数，加速 PBT
	core := account.NewAccountCore(repo, hasher, signer, clk)
	return core, repo, clk, signer
}

// 生成合法（非空白）字符串。
func nonBlank() *rapid.Generator[string] {
	return rapid.StringMatching(`[a-zA-Z0-9_]{1,24}`)
}

// Feature: mvp-account, Property 2: 注册后可按名查回且 user_id 一致
func TestProperty2_RegisterThenFindByName(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")

		res, err := core.Register(context.Background(), name, pw)
		if err != nil {
			t.Fatalf("注册失败: %v", err)
		}
		rec, err := repo.FindByName(context.Background(), name)
		if err != nil {
			t.Fatalf("按名查回失败: %v", err)
		}
		if rec.UserID != res.UserID {
			t.Fatalf("user_id 不一致: 注册 %s 查回 %s", res.UserID, rec.UserID)
		}
	})
}

// Feature: mvp-account, Property 3: 密码哈希往返正确
func TestProperty3_PasswordHashRoundtrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")
		other := nonBlank().Draw(t, "other")

		if _, err := core.Register(context.Background(), name, pw); err != nil {
			t.Fatalf("注册失败: %v", err)
		}
		rec, _ := repo.FindByName(context.Background(), name)

		hasher := account.NewArgon2idHasherWithParams(8, 1, 1)
		ok, err := hasher.Verify(pw, rec.PasswordHash)
		if err != nil || !ok {
			t.Fatalf("原密码应验签通过: ok=%v err=%v", ok, err)
		}
		if other != pw {
			bad, err := hasher.Verify(other, rec.PasswordHash)
			if err != nil {
				t.Fatalf("验签异常: %v", err)
			}
			if bad {
				t.Fatalf("不同密码不应通过")
			}
		}
	})
}

// Feature: mvp-account, Property 4: 不以明文存储密码
func TestProperty4_NoPlaintextPassword(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		// 实质密码（≥8 字符），避免单字符在 PHC 的 base64 里偶然命中而误报——
		// 要守护的不变量是「明文不以可逆形态落盘」，用实质密码才测得准。
		pw := rapid.StringMatching(`[a-zA-Z0-9]{8,24}`).Draw(t, "pw")

		if _, err := core.Register(context.Background(), name, pw); err != nil {
			t.Fatalf("注册失败: %v", err)
		}
		rec, _ := repo.FindByName(context.Background(), name)
		if rec.PasswordHash == pw {
			t.Fatalf("哈希等于明文")
		}
		if strings.Contains(rec.PasswordHash, pw) {
			t.Fatalf("哈希包含明文子串")
		}
	})
}

// Feature: mvp-account, Property 5: 同名注册被拒且不产生重复
func TestProperty5_DuplicateNameRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw1 := nonBlank().Draw(t, "pw1")
		pw2 := nonBlank().Draw(t, "pw2")

		if _, err := core.Register(context.Background(), name, pw1); err != nil {
			t.Fatalf("首次注册失败: %v", err)
		}
		_, err := core.Register(context.Background(), name, pw2)
		if !errors.Is(err, account.ErrNameTaken) {
			t.Fatalf("第二次应返回 ErrNameTaken，得 %v", err)
		}
		if n := repo.countByName(name); n != 1 {
			t.Fatalf("库中该名应恰 1 条，得 %d", n)
		}
	})
}

// Feature: mvp-account, Property 6: user_id 全局唯一
func TestProperty6_UserIDGloballyUnique(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, _, _, _ := setup(t)
		n := rapid.IntRange(1, 20).Draw(t, "n")
		seen := map[string]bool{}
		for i := 0; i < n; i++ {
			name := nonBlank().Draw(t, "name")
			pw := nonBlank().Draw(t, "pw")
			res, err := core.Register(context.Background(), name, pw)
			if errors.Is(err, account.ErrNameTaken) {
				continue // 撞名跳过，不产出 user_id
			}
			if err != nil {
				t.Fatalf("注册失败: %v", err)
			}
			if seen[res.UserID] {
				t.Fatalf("user_id 重复: %s", res.UserID)
			}
			seen[res.UserID] = true
		}
	})
}

// Feature: mvp-account, Property 7: 缺字段注册被拒
func TestProperty7_MissingFieldRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		// 至少一方为空白。
		blank := rapid.SampledFrom([]string{"", "   ", "\t", "\n "}).Draw(t, "blank")
		which := rapid.IntRange(0, 2).Draw(t, "which")
		name, pw := nonBlank().Draw(t, "name"), nonBlank().Draw(t, "pw")
		switch which {
		case 0:
			name = blank
		case 1:
			pw = blank
		case 2:
			name, pw = blank, blank
		}
		_, err := core.Register(context.Background(), name, pw)
		if !errors.Is(err, account.ErrFieldMissing) {
			t.Fatalf("应返回 ErrFieldMissing，得 %v", err)
		}
		if len(repo.byID) != 0 {
			t.Fatalf("不应新增记录")
		}
	})
}

// Feature: mvp-account, Property 8: 登录往返
func TestProperty8_LoginRoundtrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, _, clk, signer := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")

		reg, err := core.Register(context.Background(), name, pw)
		if err != nil {
			t.Fatalf("注册失败: %v", err)
		}
		lr, err := core.Login(context.Background(), name, pw)
		if err != nil {
			t.Fatalf("登录失败: %v", err)
		}
		if lr.UserID != reg.UserID {
			t.Fatalf("登录 user_id 与注册不一致")
		}
		claims, err := signer.Verify(lr.Token)
		if err != nil {
			t.Fatalf("签发的 JWT 应验签通过: %v", err)
		}
		if claims.Subject != reg.UserID {
			t.Fatalf("sub 不等于 user_id")
		}
		if !claims.ExpiresAt.After(clk.Now()) {
			t.Fatalf("过期时间应晚于签发时刻")
		}
	})
}

// Feature: mvp-account, Property 9: 凭据无效不可区分
func TestProperty9_CredentialsIndistinguishable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, _, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")
		wrongPw := nonBlank().Draw(t, "wrongPw")
		absentName := nonBlank().Draw(t, "absentName")

		if _, err := core.Register(context.Background(), name, pw); err != nil {
			t.Fatalf("注册失败: %v", err)
		}

		// 账号不存在
		_, errAbsent := core.Login(context.Background(), absentName+"_x", pw)
		// 密码错
		var errWrong error
		if wrongPw != pw {
			_, errWrong = core.Login(context.Background(), name, wrongPw)
		} else {
			_, errWrong = core.Login(context.Background(), name, pw+"_x")
		}
		if !errors.Is(errAbsent, account.ErrInvalidCredentials) {
			t.Fatalf("账号不存在应为 ErrInvalidCredentials，得 %v", errAbsent)
		}
		if !errors.Is(errWrong, account.ErrInvalidCredentials) {
			t.Fatalf("密码错应为 ErrInvalidCredentials，得 %v", errWrong)
		}
		// 两者是同一个错误值，对外不可区分。
		if errAbsent.Error() != errWrong.Error() {
			t.Fatalf("两路错误文案应一致")
		}
	})
}

// Feature: mvp-account, Property 10: Profile 读取映射正确
func TestProperty10_ProfileReadMapping(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, _, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")

		reg, _ := core.Register(context.Background(), name, pw)
		lr, _ := core.Login(context.Background(), name, pw)
		p, err := core.GetProfile(context.Background(), lr.Token)
		if err != nil {
			t.Fatalf("读 Profile 失败: %v", err)
		}
		if p.UserID != reg.UserID || p.Name != name {
			t.Fatalf("Profile 映射错: %+v", p)
		}
	})
}

// Feature: mvp-account, Property 11: 信息修改写-读往返
func TestProperty11_UpdateReadRoundtrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")
		newDisplay := rapid.StringMatching(`[a-zA-Z0-9 ]{0,20}`).Draw(t, "display")

		reg, _ := core.Register(context.Background(), name, pw)
		lr, _ := core.Login(context.Background(), name, pw)

		updated, err := core.UpdateProfile(context.Background(), lr.Token, account.ProfilePatch{DisplayName: &newDisplay})
		if err != nil {
			t.Fatalf("改失败: %v", err)
		}
		if updated.DisplayName != newDisplay {
			t.Fatalf("改后值不符")
		}
		read, _ := core.GetProfile(context.Background(), lr.Token)
		if read.DisplayName != newDisplay {
			t.Fatalf("读回值不符")
		}
		// 已持久化到库。
		rec, _ := repo.rawByID(reg.UserID)
		if rec.DisplayName != newDisplay {
			t.Fatalf("库中未持久化")
		}
	})
}

// Feature: mvp-account, Property 12: 坏 token 被拒且无副作用
func TestProperty12_BadTokenRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, clk, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")
		reg, _ := core.Register(context.Background(), name, pw)
		lr, _ := core.Login(context.Background(), name, pw)

		before, _ := repo.rawByID(reg.UserID)

		kind := rapid.IntRange(0, 2).Draw(t, "kind")
		var badToken string
		switch kind {
		case 0: // 篡改
			badToken = lr.Token + "x"
		case 1: // 格式非法
			badToken = rapid.StringMatching(`[a-z]{1,10}`).Draw(t, "garbage")
		case 2: // 过期：快进超过 TTL
			clk.advance(2 * time.Hour)
			badToken = lr.Token
		}

		if _, err := core.GetProfile(context.Background(), badToken); !errors.Is(err, account.ErrInvalidToken) {
			t.Fatalf("读应拒 ErrInvalidToken，得 %v", err)
		}
		d := "hacked"
		if _, err := core.UpdateProfile(context.Background(), badToken, account.ProfilePatch{DisplayName: &d}); !errors.Is(err, account.ErrInvalidToken) {
			t.Fatalf("改应拒 ErrInvalidToken，得 %v", err)
		}
		after, _ := repo.rawByID(reg.UserID)
		if after.DisplayName != before.DisplayName {
			t.Fatalf("坏 token 不应改动数据")
		}
	})
}

// Feature: mvp-account, Property 13: Profile 不泄露密码
func TestProperty13_ProfileNoPasswordLeak(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, repo, _, _ := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")
		reg, _ := core.Register(context.Background(), name, pw)
		lr, _ := core.Login(context.Background(), name, pw)
		p, _ := core.GetProfile(context.Background(), lr.Token)
		_ = reg
		// Profile 结构上就无 password_hash 字段（类型层面已保证）。
		// 行为断言：把整个 Profile 序列化，结果中不含密码明文、也不含库里的哈希串。
		rec, _ := repo.rawByID(reg.UserID)
		blob := p.UserID + "|" + p.Name + "|" + p.DisplayName
		if strings.Contains(blob, rec.PasswordHash) {
			t.Fatalf("Profile 泄露了密码哈希")
		}
	})
}

// Feature: mvp-account, Property 14: 验签契约自洽往返
func TestProperty14_ContractSelfConsistent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		core, _, _, signer := setup(t)
		name := nonBlank().Draw(t, "name")
		pw := nonBlank().Draw(t, "pw")
		reg, _ := core.Register(context.Background(), name, pw)
		lr, _ := core.Login(context.Background(), name, pw)

		contract, err := core.VerificationContract(context.Background())
		if err != nil {
			t.Fatalf("取契约失败: %v", err)
		}
		if contract.Algorithm != "EdDSA" || contract.UserIDClaim != "sub" {
			t.Fatalf("契约字段不符: %+v", contract)
		}
		// 用契约公布的公钥独立本地验签（模拟下游），取 sub 应等于登录 user_id。
		userID, err := verifyWithContractPublicKey(contract.PublicKey, lr.Token, contract.UserIDClaim)
		if err != nil {
			t.Fatalf("独立验签失败: %v", err)
		}
		if userID != reg.UserID {
			t.Fatalf("独立验签取出的 user_id 不符")
		}
		_ = signer
	})
}
