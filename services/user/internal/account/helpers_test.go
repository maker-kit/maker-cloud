package account_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

// ——— 内存 Repository：PBT 用，与 I/O 解耦，复刻 name UNIQUE 与 ErrNotFound 语义 ———

type memRepo struct {
	mu     sync.Mutex
	byID   map[string]account.AccountRecord
	byName map[string]string // name -> userID
}

func newMemRepo() *memRepo {
	return &memRepo{byID: map[string]account.AccountRecord{}, byName: map[string]string{}}
}

func (m *memRepo) Create(_ context.Context, a account.AccountRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byName[a.Name]; ok {
		return account.ErrNameTaken // 复刻 DB UNIQUE 约束
	}
	m.byName[a.Name] = a.UserID
	m.byID[a.UserID] = a
	return nil
}

func (m *memRepo) FindByName(_ context.Context, name string) (account.AccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byName[name]
	if !ok {
		return account.AccountRecord{}, account.ErrNotFound
	}
	return m.byID[id], nil
}

func (m *memRepo) FindByID(_ context.Context, userID string) (account.AccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.byID[userID]
	if !ok {
		return account.AccountRecord{}, account.ErrNotFound
	}
	return rec, nil
}

func (m *memRepo) ListPublicProfiles(_ context.Context, offset, limit int) ([]account.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	records := make([]account.AccountRecord, 0, len(m.byID))
	for _, record := range m.byID {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].UserID < records[j].UserID
		}
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})
	if offset >= len(records) {
		return []account.Profile{}, nil
	}
	end := min(offset+limit, len(records))
	out := make([]account.Profile, 0, end-offset)
	for _, record := range records[offset:end] {
		out = append(out, account.Profile{
			UserID: record.UserID, Name: record.Name, DisplayName: record.DisplayName,
		})
	}
	return out, nil
}

func (m *memRepo) UpdateProfile(_ context.Context, userID string, patch account.ProfilePatch) (account.AccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.byID[userID]
	if !ok {
		return account.AccountRecord{}, account.ErrNotFound
	}
	if patch.DisplayName != nil {
		rec.DisplayName = *patch.DisplayName
	}
	rec.UpdatedAt = rec.UpdatedAt.Add(time.Nanosecond)
	m.byID[userID] = rec
	return rec, nil
}

// count 返回某账号名在库中的记录数（Property 5 用）。
func (m *memRepo) countByName(name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byName[name]; ok {
		return 1
	}
	return 0
}

func (m *memRepo) rawByID(userID string) (account.AccountRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.byID[userID]
	return rec, ok
}

// ——— 假时钟：使过期可控、可快进 ———

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// 初始时间设为接近「现在」：下游独立验签用真实时间，假时钟签发的 token 不应被判过期；
// Property 12 需要过期时仍可用 advance 快进越过 TTL。
func newFakeClock() *fakeClock { return &fakeClock{t: time.Now()} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// ——— 测试用 EdDSA signer（生产实现 NewEdDSASigner，用假时钟驱动过期） ———

// newTestSigner 生成一把临时 Ed25519 私钥，构造生产 EdDSASigner，时间由假时钟驱动。
func newTestSigner(clk *fakeClock) (account.TokenSigner, error) {
	privPEM, err := genEd25519PrivatePEM()
	if err != nil {
		return nil, err
	}
	return account.NewEdDSASigner(privPEM, clk.Now)
}

// genEd25519PrivatePEM 生成一把 Ed25519 私钥并编码为 PKCS#8 PEM。
func genEd25519PrivatePEM() (string, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", err
	}
	block := &pem.Block{Type: "PRIVATE KEY", Bytes: der}
	return string(pem.EncodeToMemory(block)), nil
}

// verifyWithContractPublicKey 模拟下游：仅凭契约公布的 PEM 公钥 + 算法 + claim 名本地验签，
// 不回调 user。这正是 community/collab 的验签本质，用来守护 Property 14 的契约自洽。
func verifyWithContractPublicKey(pemPublicKey, token, userIDClaim string) (string, error) {
	block, _ := pem.Decode([]byte(pemPublicKey))
	if block == nil {
		return "", errors.New("公钥 PEM 解码失败")
	}
	anyKey, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", err
	}
	pub, ok := anyKey.(ed25519.PublicKey)
	if !ok {
		return "", errors.New("公钥不是 Ed25519")
	}
	var rc jwt.RegisteredClaims
	parsed, err := jwt.ParseWithClaims(token, &rc, func(*jwt.Token) (interface{}, error) {
		return pub, nil
	}, jwt.WithValidMethods([]string{"EdDSA"}))
	if err != nil || !parsed.Valid {
		return "", errors.New("验签失败")
	}
	if userIDClaim != "sub" {
		return "", errors.New("非预期 claim 名")
	}
	return rc.Subject, nil
}
