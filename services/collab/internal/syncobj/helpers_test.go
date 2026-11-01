package syncobj_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
)

type memoryRepository struct {
	mu      sync.RWMutex
	records map[string]syncobj.SyncObjectRecord
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{records: make(map[string]syncobj.SyncObjectRecord)}
}

func cloneRecord(rec syncobj.SyncObjectRecord) syncobj.SyncObjectRecord {
	rec.Data = append([]byte(nil), rec.Data...)
	return rec
}

func (r *memoryRepository) Create(_ context.Context, rec syncobj.SyncObjectRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.records[rec.SyncObjectID]; exists {
		return syncobj.ErrAlreadyExists
	}
	r.records[rec.SyncObjectID] = cloneRecord(rec)
	return nil
}

func (r *memoryRepository) CompareAndSwap(
	_ context.Context,
	id, ownerUserID string,
	baseVersion int64,
	data []byte,
) (syncobj.CASResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, exists := r.records[id]
	if !exists || rec.OwnerUserID != ownerUserID {
		return syncobj.CASResult{Outcome: syncobj.CASNotAccessible}, nil
	}
	if rec.Version != baseVersion {
		return syncobj.CASResult{
			Outcome:    syncobj.CASConflict,
			NewVersion: rec.Version,
		}, nil
	}

	rec.Data = append([]byte(nil), data...)
	rec.Version++
	r.records[id] = rec
	return syncobj.CASResult{
		Outcome:    syncobj.CASApplied,
		NewVersion: rec.Version,
	}, nil
}

func (r *memoryRepository) FindOwned(
	_ context.Context,
	id, ownerUserID string,
) (syncobj.SyncObjectRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, exists := r.records[id]
	if !exists || rec.OwnerUserID != ownerUserID {
		return syncobj.SyncObjectRecord{}, syncobj.ErrNotAccessible
	}
	return cloneRecord(rec), nil
}

func (r *memoryRepository) ListByOwner(
	_ context.Context,
	ownerUserID string,
) ([]syncobj.SyncObjectSummary, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	items := make([]syncobj.SyncObjectSummary, 0)
	for _, rec := range r.records {
		if rec.OwnerUserID == ownerUserID {
			items = append(items, syncobj.SyncObjectSummary{
				SyncObjectID: rec.SyncObjectID,
				Version:      rec.Version,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].SyncObjectID < items[j].SyncObjectID
	})
	return items, nil
}

func (r *memoryRepository) seed(rec syncobj.SyncObjectRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[rec.SyncObjectID] = cloneRecord(rec)
}

func (r *memoryRepository) record(id string) (syncobj.SyncObjectRecord, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, exists := r.records[id]
	return cloneRecord(rec), exists
}

func (r *memoryRepository) count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.records)
}

func (r *memoryRepository) snapshot() map[string]syncobj.SyncObjectRecord {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]syncobj.SyncObjectRecord, len(r.records))
	for id, rec := range r.records {
		out[id] = cloneRecord(rec)
	}
	return out
}

type fakeClock struct {
	mu  sync.RWMutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, time.November, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type testTokens struct {
	privateKey ed25519.PrivateKey
	clock      *fakeClock
	verifier   syncobj.TokenVerifier
}

func newTestTokens(clock *fakeClock) (*testTokens, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate Ed25519 key: %w", err)
	}
	return &testTokens{
		privateKey: privateKey,
		clock:      clock,
		verifier:   &testTokenVerifier{publicKey: publicKey, clock: clock},
	}, nil
}

func (t *testTokens) signFor(userID string) string {
	now := t.clock.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
		Subject:   userID,
		Issuer:    "maker-cloud/user",
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	})
	signed, _ := token.SignedString(t.privateKey)
	return signed
}

type testTokenVerifier struct {
	publicKey ed25519.PublicKey
	clock     syncobj.Clock
}

func (v *testTokenVerifier) Verify(raw string) (syncobj.Claims, error) {
	var claims jwt.RegisteredClaims
	token, err := jwt.ParseWithClaims(
		raw,
		&claims,
		func(token *jwt.Token) (any, error) {
			if _, ok := token.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}
			return v.publicKey, nil
		},
		jwt.WithValidMethods([]string{"EdDSA"}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(v.clock.Now),
	)
	if err != nil || !token.Valid || claims.Subject == "" {
		return syncobj.Claims{}, syncobj.ErrInvalidToken
	}
	return syncobj.Claims{UserID: claims.Subject}, nil
}

type harness struct {
	core   syncobj.Sync
	repo   *memoryRepository
	clock  *fakeClock
	tokens *testTokens
}

type testReporter interface {
	Fatalf(format string, args ...any)
}

func newHarness(t testReporter) *harness {
	repo := newMemoryRepository()
	clock := newFakeClock()
	tokens, err := newTestTokens(clock)
	if err != nil {
		t.Fatalf("create test tokens: %v", err)
	}
	return &harness{
		core:   syncobj.NewSyncCore(repo, tokens.verifier, clock),
		repo:   repo,
		clock:  clock,
		tokens: tokens,
	}
}

func seedRecord(
	repo *memoryRepository,
	id, owner string,
	version int64,
	data []byte,
	now time.Time,
) syncobj.SyncObjectRecord {
	rec := syncobj.SyncObjectRecord{
		SyncObjectID: id,
		OwnerUserID:  owner,
		Data:         append([]byte(nil), data...),
		Version:      version,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	repo.seed(rec)
	return rec
}

func requireNotAccessible(t testReporter, err error) {
	if !errors.Is(err, syncobj.ErrNotAccessible) {
		t.Fatalf("expected ErrNotAccessible, got %v", err)
	}
}
