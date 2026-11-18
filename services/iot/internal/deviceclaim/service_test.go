package deviceclaim

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
)

type memoryRepository struct {
	mu          sync.Mutex
	items       map[string]Identity
	credentials map[string]memoryAppCredential
	enrollments map[string]string
}

type memoryAppCredential struct {
	owner string
	salt  []byte
	hash  []byte
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{
		items: map[string]Identity{}, credentials: map[string]memoryAppCredential{}, enrollments: map[string]string{},
	}
}

func (r *memoryRepository) CreateIdentity(_ context.Context, value Identity) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.items[value.DeviceID]; exists {
		return Identity{}, ErrConflict
	}
	r.items[value.DeviceID] = value
	return value, nil
}

func (r *memoryRepository) GetIdentity(_ context.Context, id string) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.items[id]
	if !ok {
		return Identity{}, ErrNotFound
	}
	return value, nil
}

func (r *memoryRepository) SetProvisioningState(_ context.Context, id, state string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.items[id]
	if !ok {
		return ErrNotFound
	}
	value.ProvisioningState = state
	r.items[id] = value
	return nil
}

func (r *memoryRepository) RefreshClaim(_ context.Context, id string, tokenSalt, tokenHash, pinSalt, pinHash []byte, expiry time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.items[id]
	if !ok {
		return ErrNotFound
	}
	if value.OwnerUserID != "" {
		return ErrForbidden
	}
	value.ClaimTokenSalt, value.ClaimTokenHash = tokenSalt, tokenHash
	value.ClaimPINSalt, value.ClaimPINHash = pinSalt, pinHash
	value.ClaimExpiresAt, value.ClaimFailures = expiry, 0
	r.items[id] = value
	return nil
}

func (r *memoryRepository) Claim(_ context.Context, mutation ClaimMutation) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.items[mutation.DeviceID]
	if !ok {
		return Identity{}, ErrNotFound
	}
	if value.OwnerUserID != "" {
		if value.OwnerUserID != mutation.UserID {
			return Identity{}, ErrForbidden
		}
		if value.AppID != mutation.AppID || !sameBytes(value.AppCredentialHash, mutation.AppCredentialHash) {
			return Identity{}, ErrConflict
		}
		if err := r.enrollAppLocked(AppEnrollmentMutation{
			DeviceID: mutation.DeviceID, UserID: mutation.UserID, AppID: mutation.AppID,
			AppSecret: mutation.AppSecret, AppCredentialSalt: mutation.AppCredentialSalt,
			AppCredentialHash: mutation.AppCredentialHash,
		}); err != nil {
			return Identity{}, err
		}
		return value, nil
	}
	if value.ClaimFailures >= mutation.MaxFailures {
		return Identity{}, ErrRateLimited
	}
	if !mutation.Now.Before(value.ClaimExpiresAt) {
		return Identity{}, ErrExpired
	}
	valid := mutation.ClaimToken != "" && verifyCode(mutation.ClaimToken, value.ClaimTokenSalt, value.ClaimTokenHash) ||
		mutation.PIN != "" && verifyCode(mutation.PIN, value.ClaimPINSalt, value.ClaimPINHash)
	if !valid {
		value.ClaimFailures++
		r.items[mutation.DeviceID] = value
		return Identity{}, ErrUnauthenticated
	}
	value.OwnerUserID, value.ClaimState, value.AppID = mutation.UserID, ClaimPending, mutation.AppID
	value.AppCredentialSalt, value.AppCredentialHash = mutation.AppCredentialSalt, mutation.AppCredentialHash
	value.ClaimTokenSalt, value.ClaimTokenHash, value.ClaimPINSalt, value.ClaimPINHash = nil, nil, nil, nil
	r.items[mutation.DeviceID] = value
	if err := r.enrollAppLocked(AppEnrollmentMutation{
		DeviceID: mutation.DeviceID, UserID: mutation.UserID, AppID: mutation.AppID,
		AppSecret: mutation.AppSecret, AppCredentialSalt: mutation.AppCredentialSalt,
		AppCredentialHash: mutation.AppCredentialHash,
	}); err != nil {
		return Identity{}, err
	}
	return value, nil
}

func (r *memoryRepository) EnrollApp(_ context.Context, mutation AppEnrollmentMutation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.items[mutation.DeviceID]
	if !ok {
		return ErrNotFound
	}
	if value.OwnerUserID != mutation.UserID || value.ProvisioningState != ProvisionReady || value.ClaimState != ClaimReady {
		return ErrForbidden
	}
	return r.enrollAppLocked(mutation)
}

func (r *memoryRepository) enrollAppLocked(mutation AppEnrollmentMutation) error {
	credential, exists := r.credentials[mutation.AppID]
	if exists {
		if credential.owner != mutation.UserID || !verifyCredential(mutation.AppSecret, credential.salt, credential.hash) {
			return ErrConflict
		}
	} else {
		r.credentials[mutation.AppID] = memoryAppCredential{
			owner: mutation.UserID, salt: mutation.AppCredentialSalt, hash: mutation.AppCredentialHash,
		}
	}
	key := mutation.AppID + "\x00" + mutation.DeviceID
	if owner, exists := r.enrollments[key]; exists && owner != mutation.UserID+":pending" && owner != mutation.UserID+":ready" {
		return ErrConflict
	}
	r.enrollments[key] = mutation.UserID + ":pending"
	return nil
}

func (r *memoryRepository) SetAppEnrollmentReady(_ context.Context, owner, appID, deviceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := appID + "\x00" + deviceID
	value, ok := r.enrollments[key]
	if !ok || value != owner+":pending" && value != owner+":ready" {
		return ErrForbidden
	}
	r.enrollments[key] = owner + ":ready"
	return nil
}

func (r *memoryRepository) SetClaimReady(_ context.Context, id, owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value := r.items[id]
	if value.OwnerUserID != owner {
		return ErrForbidden
	}
	value.ClaimState = ClaimReady
	r.items[id] = value
	return nil
}

func (r *memoryRepository) RotateSession(_ context.Context, id, sessionID string, salt, hash []byte, bootID string, expiry time.Time) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.items[id]
	if !ok {
		return Identity{}, ErrNotFound
	}
	value.SessionID, value.SessionTokenSalt, value.SessionTokenHash = sessionID, salt, hash
	value.SessionEpoch++
	value.SessionExpiresAt, value.BootID = expiry, bootID
	value.LastSeq, value.LastSeen, value.RuntimeState = 0, nil, nil
	r.items[id] = value
	return value, nil
}

func (r *memoryRepository) UpdatePresence(_ context.Context, input PresenceInput, expectedHash []byte, now time.Time) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value := r.items[input.DeviceID]
	if value.SessionID != input.SessionID || value.BootID != input.BootID || !sameBytes(value.SessionTokenHash, expectedHash) || !now.Before(value.SessionExpiresAt) {
		return Identity{}, ErrUnauthenticated
	}
	if input.Seq <= value.LastSeq {
		return Identity{}, ErrStalePresence
	}
	value.LastSeq, value.LastSeen, value.RuntimeState = input.Seq, &now, input.State
	r.items[input.DeviceID] = value
	return value, nil
}

func (r *memoryRepository) ListByOwner(_ context.Context, owner string) ([]Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := []Identity{}
	for _, value := range r.items {
		if value.OwnerUserID == owner {
			result = append(result, value)
		}
	}
	return result, nil
}

type memoryBroker struct {
	mu         sync.Mutex
	principals map[string]string
}

func (b *memoryBroker) EnsurePrincipal(_ context.Context, kind, id, secret string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := kind + ":" + id
	if current, ok := b.principals[key]; ok && current != secret {
		return ErrConflict
	}
	b.principals[key] = secret
	return nil
}

type memoryCloud struct {
	devices map[string]string
	apps    map[string]string
	grants  map[string]binding.Grant
}

func (c *memoryCloud) RegisterDevice(_ context.Context, owner, id string) (binding.Device, error) {
	if _, ok := c.devices[id]; ok {
		return binding.Device{}, core.ErrConflict
	}
	c.devices[id] = owner
	return binding.Device{ID: id, Status: binding.StatusActive}, nil
}
func (c *memoryCloud) GetDevice(_ context.Context, owner, id string) (binding.Device, error) {
	if c.devices[id] != owner {
		return binding.Device{}, core.ErrNotFound
	}
	return binding.Device{ID: id, Status: binding.StatusActive}, nil
}
func (c *memoryCloud) RegisterApp(_ context.Context, owner, id string) (binding.App, error) {
	if _, ok := c.apps[id]; ok {
		return binding.App{}, core.ErrConflict
	}
	c.apps[id] = owner
	return binding.App{ID: id, Status: binding.StatusActive}, nil
}
func (c *memoryCloud) GetApp(_ context.Context, owner, id string) (binding.App, error) {
	if c.apps[id] != owner {
		return binding.App{}, core.ErrNotFound
	}
	return binding.App{ID: id, Status: binding.StatusActive}, nil
}
func (c *memoryCloud) PutGrant(_ context.Context, owner string, grant binding.Grant) (binding.Grant, error) {
	if c.devices[grant.DeviceID] != owner || c.apps[grant.AppID] != owner {
		return binding.Grant{}, core.ErrForbidden
	}
	c.grants[grant.AppID+"\x00"+grant.DeviceID] = grant
	return grant, nil
}

type testVerifier struct{}

func (testVerifier) Verify(token string) (Claims, error) {
	if len(token) <= 4 || token[:4] != "jwt:" {
		return Claims{}, ErrUnauthenticated
	}
	return Claims{UserID: token[4:]}, nil
}

func testSecret(fill byte) string {
	value := make([]byte, 32)
	for i := range value {
		value[i] = fill
	}
	return base64.RawURLEncoding.EncodeToString(value)
}

func newTestService(t *testing.T, now *time.Time) (*Service, *memoryRepository, *memoryBroker, *memoryCloud) {
	t.Helper()
	repo := newMemoryRepository()
	broker := &memoryBroker{principals: map[string]string{}}
	cloud := &memoryCloud{devices: map[string]string{}, apps: map[string]string{}, grants: map[string]binding.Grant{}}
	service, err := NewService(repo, broker, cloud, testVerifier{}, Config{
		BrokerEndpoint: "mqtt://127.0.0.1:1883", Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, repo, broker, cloud
}

func TestRegisterAndClaimKeepLongTermSecretsOutOfResults(t *testing.T) {
	now := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	service, repo, _, cloud := newTestService(t, &now)
	deviceSecret, appSecret := testSecret(1), testSecret(2)

	registered, err := service.Register(context.Background(), RegisterInput{DeviceID: "device-random-1", DeviceName: "Workshop Laser", DeviceSecret: deviceSecret})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(registered)
	if string(encoded) == "" || contains(string(encoded), deviceSecret) {
		t.Fatalf("registration response leaked device secret: %s", encoded)
	}
	stored, _ := repo.GetIdentity(context.Background(), "device-random-1")
	if len(stored.CredentialHash) == 0 || contains(string(stored.CredentialHash), deviceSecret) {
		t.Fatal("repository must contain only a credential hash")
	}

	claimed, err := service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-1", DeviceID: registered.DeviceID, ClaimToken: registered.Claim.Token,
		AppID: "mobile-random-1", AppSecret: appSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(claimed)
	if contains(string(encoded), appSecret) {
		t.Fatalf("claim response leaked app secret: %s", encoded)
	}
	if cloud.devices[registered.DeviceID] != "user-1" || cloud.apps["mobile-random-1"] != "user-1" {
		t.Fatalf("binding owner mismatch: devices=%v apps=%v", cloud.devices, cloud.apps)
	}
	if _, ok := cloud.grants["mobile-random-1\x00"+registered.DeviceID]; !ok {
		t.Fatal("claim did not establish the bidirectional grant")
	}

	if _, err := service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-1", DeviceID: registered.DeviceID, ClaimToken: "already-consumed",
		AppID: "mobile-random-1", AppSecret: appSecret,
	}); err != nil {
		t.Fatalf("same user and credentials must be idempotent: %v", err)
	}
	if _, err := service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-2", DeviceID: registered.DeviceID, ClaimToken: "already-consumed",
		AppID: "mobile-random-1", AppSecret: appSecret,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("other user claim error = %v, want forbidden", err)
	}
}

func TestEnrollAppAllowsIndependentSecondClientAndRejectsCrossOwner(t *testing.T) {
	now := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	service, _, broker, cloud := newTestService(t, &now)
	registered, err := service.Register(context.Background(), RegisterInput{
		DeviceID: "device-multiclient", DeviceName: "Workshop Laser", DeviceSecret: testSecret(30),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-1", DeviceID: registered.DeviceID, ClaimToken: registered.Claim.Token,
		AppID: "mobile-client", AppSecret: testSecret(31),
	}); err != nil {
		t.Fatal(err)
	}

	desktop := EnrollAppInput{
		Token: "jwt:user-1", DeviceID: registered.DeviceID,
		AppID: "desktop-client", AppSecret: testSecret(32),
	}
	result, err := service.EnrollApp(context.Background(), desktop)
	if err != nil {
		t.Fatal(err)
	}
	if result.Broker.Username != "app:desktop-client" || result.ClaimState != ClaimReady {
		t.Fatalf("EnrollApp() = %+v", result)
	}
	if broker.principals["app:desktop-client"] != desktop.AppSecret {
		t.Fatal("desktop broker principal was not provisioned independently")
	}
	if _, ok := cloud.grants["desktop-client\x00"+registered.DeviceID]; !ok {
		t.Fatal("desktop grant was not created")
	}
	if _, err := service.EnrollApp(context.Background(), desktop); err != nil {
		t.Fatalf("same app credential retry must be idempotent: %v", err)
	}
	changed := desktop
	changed.AppSecret = testSecret(33)
	if _, err := service.EnrollApp(context.Background(), changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed secret error = %v, want conflict", err)
	}
	otherOwner := desktop
	otherOwner.Token = "jwt:user-2"
	if _, err := service.EnrollApp(context.Background(), otherOwner); !errors.Is(err, ErrForbidden) {
		t.Fatalf("other owner error = %v, want forbidden", err)
	}
}

func TestDeviceSessionReportsAuthoritativeClaimState(t *testing.T) {
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	service, _, _, _ := newTestService(t, &now)
	deviceSecret := testSecret(34)
	registered, err := service.Register(context.Background(), RegisterInput{
		DeviceID: "device-claim-status", DeviceName: "Workshop Laser", DeviceSecret: deviceSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	unclaimed, err := service.OpenSession(context.Background(), OpenSessionInput{
		DeviceID: registered.DeviceID, DeviceSecret: deviceSecret, BootID: "boot-unclaimed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if unclaimed.ClaimState != ClaimUnclaimed || unclaimed.ClaimExpiresAt == nil || !unclaimed.ClaimExpiresAt.Equal(registered.Claim.ExpiresAt) {
		t.Fatalf("unclaimed session status = %+v", unclaimed)
	}
	if _, err := service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-1", DeviceID: registered.DeviceID, PIN: registered.Claim.PIN,
		AppID: "claim-status-client", AppSecret: testSecret(35),
	}); err != nil {
		t.Fatal(err)
	}
	claimed, err := service.OpenSession(context.Background(), OpenSessionInput{
		DeviceID: registered.DeviceID, DeviceSecret: deviceSecret, BootID: "boot-claimed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed.ClaimState != ClaimReady || claimed.ClaimExpiresAt != nil {
		t.Fatalf("claimed session status = %+v", claimed)
	}
}

func TestRegistrationRetryRequiresSameCredentialAndName(t *testing.T) {
	now := time.Now()
	service, _, broker, _ := newTestService(t, &now)
	input := RegisterInput{DeviceID: "device-random-2", DeviceName: "Laser", DeviceSecret: testSecret(3)}
	if _, err := service.Register(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Register(context.Background(), input); err != nil {
		t.Fatalf("same credential retry failed: %v", err)
	}
	if _, err := service.Register(context.Background(), RegisterInput{DeviceID: input.DeviceID, DeviceName: input.DeviceName, DeviceSecret: testSecret(4)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("different secret error = %v, want conflict", err)
	}
	if broker.principals["device:"+input.DeviceID] != input.DeviceSecret {
		t.Fatal("different credential overwrote broker principal")
	}
}

func TestPresenceRejectsOldSessionAndNonIncreasingSequence(t *testing.T) {
	now := time.Date(2026, 11, 13, 11, 0, 0, 0, time.UTC)
	service, _, _, _ := newTestService(t, &now)
	deviceSecret := testSecret(5)
	if _, err := service.Register(context.Background(), RegisterInput{DeviceID: "device-random-3", DeviceName: "Laser", DeviceSecret: deviceSecret}); err != nil {
		t.Fatal(err)
	}
	first, err := service.OpenSession(context.Background(), OpenSessionInput{DeviceID: "device-random-3", DeviceSecret: deviceSecret, BootID: "boot-1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.OpenSession(context.Background(), OpenSessionInput{DeviceID: "device-random-3", DeviceSecret: deviceSecret, BootID: "boot-2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.SessionEpoch <= first.SessionEpoch {
		t.Fatalf("session epoch did not increase: first=%d second=%d", first.SessionEpoch, second.SessionEpoch)
	}
	old := PresenceInput{DeviceID: "device-random-3", SessionID: first.SessionID, SessionToken: first.SessionToken, BootID: "boot-1", Seq: 1, State: map[string]any{"phase": "running"}}
	if _, err := service.ReportPresence(context.Background(), old); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old session error = %v, want unauthenticated", err)
	}
	current := PresenceInput{DeviceID: "device-random-3", SessionID: second.SessionID, SessionToken: second.SessionToken, BootID: "boot-2", Seq: 1, State: map[string]any{"phase": "idle"}}
	if _, err := service.ReportPresence(context.Background(), current); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReportPresence(context.Background(), current); !errors.Is(err, ErrStalePresence) {
		t.Fatalf("duplicate seq error = %v, want stale presence", err)
	}
}

func TestPINExpiresAndStopsAfterFiveFailures(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	service, _, _, _ := newTestService(t, &now)
	registered, err := service.Register(context.Background(), RegisterInput{DeviceID: "device-random-4", DeviceName: "Laser", DeviceSecret: testSecret(6)})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		_, err = service.Claim(context.Background(), ClaimInput{
			Token: "jwt:user-1", DeviceID: registered.DeviceID, PIN: "99999999",
			AppID: "mobile-random-4", AppSecret: testSecret(7),
		})
		if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("attempt %d error = %v", i+1, err)
		}
	}
	_, err = service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-1", DeviceID: registered.DeviceID, PIN: registered.Claim.PIN,
		AppID: "mobile-random-4", AppSecret: testSecret(7),
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("correct PIN after limit error = %v, want rate limited", err)
	}

	second, err := service.Register(context.Background(), RegisterInput{DeviceID: "device-random-5", DeviceName: "Laser", DeviceSecret: testSecret(8)})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	_, err = service.Claim(context.Background(), ClaimInput{
		Token: "jwt:user-1", DeviceID: second.DeviceID, PIN: second.Claim.PIN,
		AppID: "mobile-random-5", AppSecret: testSecret(9),
	})
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("expired PIN error = %v, want expired", err)
	}
}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
