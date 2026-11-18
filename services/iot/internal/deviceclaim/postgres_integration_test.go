package deviceclaim

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestPostgresOnboardingStateMachine(t *testing.T) {
	dsn := os.Getenv("IOT_DEVICECLAIM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IOT_DEVICECLAIM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	repo, err := OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	credentialSalt := []byte("credential-salt")
	identity, err := repo.CreateIdentity(ctx, Identity{
		DeviceID: "integration-device", DeviceName: "Integration Device",
		CredentialSalt: credentialSalt, CredentialHash: hashCredential(testSecret(20), credentialSalt),
		ProvisioningState: ProvisionPending, ClaimState: ClaimUnclaimed,
	})
	if err != nil || identity.DeviceID == "" {
		t.Fatalf("CreateIdentity() = %+v, %v", identity, err)
	}
	if err := repo.SetProvisioningState(ctx, identity.DeviceID, ProvisionReady); err != nil {
		t.Fatal(err)
	}
	tokenSalt, pinSalt := []byte("token-salt"), []byte("pin-salt")
	now := time.Date(2026, 11, 13, 14, 0, 0, 0, time.UTC)
	if err := repo.RefreshClaim(ctx, identity.DeviceID,
		tokenSalt, hashCode("claim-token", tokenSalt), pinSalt, hashCode("12345678", pinSalt), now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	appSalt := []byte("app-credential-salt")
	claimed, err := repo.Claim(ctx, ClaimMutation{
		DeviceID: identity.DeviceID, UserID: "user-integration", ClaimToken: "claim-token",
		AppID: "app-integration", AppSecret: testSecret(21), AppCredentialSalt: appSalt,
		AppCredentialHash: hashCredential(testSecret(21), appSalt), Now: now, MaxFailures: 5,
	})
	if err != nil || claimed.OwnerUserID != "user-integration" {
		t.Fatalf("Claim() = %+v, %v", claimed, err)
	}
	if _, err := repo.Claim(ctx, ClaimMutation{
		DeviceID: identity.DeviceID, UserID: "other-user", ClaimToken: "claim-token",
		AppID: "app-integration", AppSecret: testSecret(21), AppCredentialSalt: appSalt,
		AppCredentialHash: hashCredential(testSecret(21), appSalt), Now: now, MaxFailures: 5,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("other owner claim error = %v", err)
	}
	if err := repo.SetClaimReady(ctx, identity.DeviceID, "user-integration"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAppEnrollmentReady(ctx, "user-integration", "app-integration", identity.DeviceID); err != nil {
		t.Fatal(err)
	}
	sessionSalt := []byte("session-salt")
	rotated, err := repo.RotateSession(ctx, identity.DeviceID, "session-1", sessionSalt, hashCode("session-token", sessionSalt), "boot-1", now.Add(time.Hour))
	if err != nil || rotated.SessionEpoch != 1 {
		t.Fatalf("RotateSession() = %+v, %v", rotated, err)
	}
	presence, err := repo.UpdatePresence(ctx, PresenceInput{
		DeviceID: identity.DeviceID, SessionID: "session-1", BootID: "boot-1", Seq: 1,
		State: map[string]any{"phase": "idle"},
	}, rotated.SessionTokenHash, now)
	if err != nil || presence.LastSeen == nil || presence.LastSeq != 1 {
		t.Fatalf("UpdatePresence() = %+v, %v", presence, err)
	}
	if _, err := repo.UpdatePresence(ctx, PresenceInput{
		DeviceID: identity.DeviceID, SessionID: "session-1", BootID: "boot-1", Seq: 1,
		State: map[string]any{"phase": "running"},
	}, rotated.SessionTokenHash, now.Add(time.Second)); !errors.Is(err, ErrStalePresence) {
		t.Fatalf("duplicate seq error = %v", err)
	}
}
