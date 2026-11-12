package work_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

// ——— 内存 Repository：复刻 PRIMARY KEY 兜底与 ErrWorkNotFound 语义 ———

type memRepo struct {
	mu    sync.Mutex
	works map[string]work.WorkRecord
}

func newMemRepo() *memRepo { return &memRepo{works: map[string]work.WorkRecord{}} }

func (m *memRepo) Create(_ context.Context, w work.WorkRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.works[w.WorkID]; ok {
		return fmt.Errorf("work: 主键冲突")
	}
	m.works[w.WorkID] = w
	return nil
}

func (m *memRepo) CreateIdempotent(_ context.Context, w work.WorkRecord) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.works {
		if existing.PublisherUserID != w.PublisherUserID || existing.ClientPublishID == nil ||
			w.ClientPublishID == nil || *existing.ClientPublishID != *w.ClientPublishID {
			continue
		}
		if existing.RequestHash == nil || w.RequestHash == nil || *existing.RequestHash != *w.RequestHash {
			return "", work.ErrPublishConflict
		}
		return existing.WorkID, nil
	}
	m.works[w.WorkID] = w
	return w.WorkID, nil
}

func (m *memRepo) List(_ context.Context, q work.ListQuery) ([]work.WorkSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []work.WorkRecord
	for _, w := range m.works {
		if q.PublisherUserID != nil && w.PublisherUserID != *q.PublisherUserID {
			continue
		}
		category := w.Category
		if category == "" {
			category = work.CategoryUncategorized
		}
		if q.Category != nil && category != *q.Category {
			continue
		}
		support := w.Support
		if support == "" {
			support = work.SupportUnknown
		}
		if q.Support != nil && support != *q.Support {
			continue
		}
		all = append(all, w)
	}
	// 稳定排序：created_at 降序，work_id 降序 tie-break——与 pgrepo 一致。
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].WorkID > all[j].WorkID
	})
	// 分页。
	start := q.Offset
	if start > len(all) {
		start = len(all)
	}
	end := start + q.Limit
	if end > len(all) {
		end = len(all)
	}
	var items []work.WorkSummary
	for _, w := range all[start:end] {
		var thumbnail *work.ArtifactRef
		for _, artifact := range w.Artifacts {
			if artifact.Kind == "thumbnail" {
				copy := artifact
				thumbnail = &copy
				break
			}
		}
		items = append(items, work.WorkSummary{
			WorkID: w.WorkID, Title: w.Title, Thumbnail: thumbnail,
			PublisherUserID: w.PublisherUserID, Category: w.Category, Support: w.Support,
			CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
		})
	}
	return items, nil
}

func (m *memRepo) FindByID(_ context.Context, workID string) (work.WorkRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.works[workID]
	if !ok {
		return work.WorkRecord{}, work.ErrWorkNotFound
	}
	return w, nil
}

func (m *memRepo) Update(_ context.Context, w work.WorkRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.works[w.WorkID]; !ok {
		return work.ErrWorkNotFound
	}
	m.works[w.WorkID] = w
	return nil
}

func (m *memRepo) Delete(_ context.Context, workID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.works[workID]; !ok {
		return work.ErrWorkNotFound
	}
	delete(m.works, workID)
	return nil
}

type acceptingInspector struct{}

func (acceptingInspector) Inspect(context.Context, work.ArtifactRef) error { return nil }

type failingInspector struct{}

func (failingInspector) Inspect(context.Context, work.ArtifactRef) error {
	return work.ErrAssetUnavailable
}

func (m *memRepo) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.works)
}

// ——— 假时钟 ———

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Now()} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Millisecond) // 每次取时间微增，使 created_at 互异、列表排序稳定
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// ——— 确定 IDGenerator：序列号，验唯一性 ———

type seqIDGen struct {
	mu sync.Mutex
	n  int
}

func (g *seqIDGen) NewID() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	return fmt.Sprintf("work-%08d", g.n)
}

// ——— 测试签名器：持测试私钥签 JWT，核持对应公钥验签 ———

type testSigner struct {
	priv     ed25519.PrivateKey
	timeFunc func() time.Time
	pubPEM   string
}

// newTestSigner 生成一把 Ed25519 密钥对，返回签名器 + 核用的 EdDSAVerifier。
func newTestSigner(clk *fakeClock) (*testSigner, work.TokenVerifier, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	verifier, err := work.NewEdDSAVerifier(pubPEM, "sub", clk.Now)
	if err != nil {
		return nil, nil, err
	}
	return &testSigner{priv: priv, timeFunc: clk.Now, pubPEM: pubPEM}, verifier, nil
}

// signFor 为 userID 签一枚 1h 有效的 JWT。
func (s *testSigner) signFor(userID string) string {
	now := s.timeFunc()
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
		Subject:   userID,
		Issuer:    "maker-cloud/user",
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	})
	str, _ := tok.SignedString(s.priv)
	return str
}
