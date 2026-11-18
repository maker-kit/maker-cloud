package deviceclaim

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/core"
)

const (
	defaultClaimTTL    = 10 * time.Minute
	defaultSessionTTL  = 24 * time.Hour
	defaultPresenceTTL = 45 * time.Second
	defaultMaxPINTries = 5
	maxRuntimeState    = 64 << 10
)

type Repository interface {
	CreateIdentity(context.Context, Identity) (Identity, error)
	GetIdentity(context.Context, string) (Identity, error)
	SetProvisioningState(context.Context, string, string) error
	RefreshClaim(context.Context, string, []byte, []byte, []byte, []byte, time.Time) error
	Claim(context.Context, ClaimMutation) (Identity, error)
	SetClaimReady(context.Context, string, string) error
	EnrollApp(context.Context, AppEnrollmentMutation) error
	SetAppEnrollmentReady(context.Context, string, string, string) error
	RotateSession(context.Context, string, string, []byte, []byte, string, time.Time) (Identity, error)
	UpdatePresence(context.Context, PresenceInput, []byte, time.Time) (Identity, error)
	ListByOwner(context.Context, string) ([]Identity, error)
}

type BrokerProvisioner interface {
	EnsurePrincipal(context.Context, string, string, string) error
}

type Cloud interface {
	RegisterDevice(context.Context, string, string) (binding.Device, error)
	GetDevice(context.Context, string, string) (binding.Device, error)
	RegisterApp(context.Context, string, string) (binding.App, error)
	GetApp(context.Context, string, string) (binding.App, error)
	PutGrant(context.Context, string, binding.Grant) (binding.Grant, error)
}

type Config struct {
	BrokerEndpoint string
	ClaimTTL       time.Duration
	SessionTTL     time.Duration
	PresenceTTL    time.Duration
	MaxPINTries    int
	Now            func() time.Time
}

type Service struct {
	repo     Repository
	broker   BrokerProvisioner
	cloud    Cloud
	verifier TokenVerifier
	cfg      Config
}

func NewService(repo Repository, broker BrokerProvisioner, cloud Cloud, verifier TokenVerifier, cfg Config) (*Service, error) {
	if repo == nil || broker == nil || cloud == nil || verifier == nil || strings.TrimSpace(cfg.BrokerEndpoint) == "" {
		return nil, ErrInvalidArgument
	}
	if cfg.ClaimTTL <= 0 {
		cfg.ClaimTTL = defaultClaimTTL
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = defaultSessionTTL
	}
	if cfg.PresenceTTL <= 0 {
		cfg.PresenceTTL = defaultPresenceTTL
	}
	if cfg.MaxPINTries <= 0 {
		cfg.MaxPINTries = defaultMaxPINTries
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{repo: repo, broker: broker, cloud: cloud, verifier: verifier, cfg: cfg}, nil
}

func (s *Service) Register(ctx context.Context, in RegisterInput) (RegisterResult, error) {
	if !validID(in.DeviceID) || !validName(in.DeviceName) || !validSecret(in.DeviceSecret) {
		return RegisterResult{}, ErrInvalidArgument
	}
	identity, err := s.repo.GetIdentity(ctx, in.DeviceID)
	if errors.Is(err, ErrNotFound) {
		salt, saltErr := newSalt()
		if saltErr != nil {
			return RegisterResult{}, ErrUnavailable
		}
		identity, err = s.repo.CreateIdentity(ctx, Identity{
			DeviceID: in.DeviceID, DeviceName: strings.TrimSpace(in.DeviceName),
			CredentialSalt: salt, CredentialHash: hashCredential(in.DeviceSecret, salt),
			ProvisioningState: ProvisionPending, ClaimState: ClaimUnclaimed,
		})
		if errors.Is(err, ErrConflict) {
			identity, err = s.repo.GetIdentity(ctx, in.DeviceID)
		}
	}
	if err != nil {
		return RegisterResult{}, mapRepositoryError(err)
	}
	if identity.DeviceName != strings.TrimSpace(in.DeviceName) || !verifyCredential(in.DeviceSecret, identity.CredentialSalt, identity.CredentialHash) {
		return RegisterResult{}, ErrConflict
	}
	if identity.OwnerUserID != "" {
		return RegisterResult{}, ErrForbidden
	}

	if err := s.broker.EnsurePrincipal(ctx, "device", in.DeviceID, in.DeviceSecret); err != nil {
		_ = s.repo.SetProvisioningState(ctx, in.DeviceID, ProvisionFailed)
		return RegisterResult{}, mapBrokerError(err)
	}
	if err := s.repo.SetProvisioningState(ctx, in.DeviceID, ProvisionReady); err != nil {
		return RegisterResult{}, mapRepositoryError(err)
	}
	claimToken, tokenSalt, tokenHash, pin, pinSalt, pinHash, err := newClaimCodes()
	if err != nil {
		return RegisterResult{}, ErrUnavailable
	}
	expiresAt := s.cfg.Now().Add(s.cfg.ClaimTTL)
	if err := s.repo.RefreshClaim(ctx, in.DeviceID, tokenSalt, tokenHash, pinSalt, pinHash, expiresAt); err != nil {
		return RegisterResult{}, mapRepositoryError(err)
	}
	return RegisterResult{
		DeviceID: in.DeviceID, DeviceName: strings.TrimSpace(in.DeviceName), ProvisioningState: ProvisionReady,
		Broker: s.brokerAccess("device", in.DeviceID),
		Claim:  ClaimCode{Token: claimToken, PIN: pin, ExpiresAt: expiresAt},
	}, nil
}

func (s *Service) Claim(ctx context.Context, in ClaimInput) (ClaimResult, error) {
	claims, err := s.verifier.Verify(in.Token)
	if err != nil || strings.TrimSpace(claims.UserID) == "" {
		return ClaimResult{}, ErrUnauthenticated
	}
	if !validID(in.DeviceID) || !validID(in.AppID) || !validSecret(in.AppSecret) || ((in.ClaimToken == "") == (in.PIN == "")) {
		return ClaimResult{}, ErrInvalidArgument
	}
	identity, err := s.repo.GetIdentity(ctx, in.DeviceID)
	if err != nil {
		return ClaimResult{}, mapRepositoryError(err)
	}
	if identity.OwnerUserID != "" && identity.OwnerUserID != claims.UserID {
		return ClaimResult{}, ErrForbidden
	}
	var appSalt, appHash []byte
	if identity.AppID == "" {
		appSalt, err = newSalt()
		if err != nil {
			return ClaimResult{}, ErrUnavailable
		}
		appHash = hashCredential(in.AppSecret, appSalt)
	} else {
		if identity.AppID != in.AppID || !verifyCredential(in.AppSecret, identity.AppCredentialSalt, identity.AppCredentialHash) {
			return ClaimResult{}, ErrConflict
		}
		appSalt, appHash = identity.AppCredentialSalt, identity.AppCredentialHash
	}
	identity, err = s.repo.Claim(ctx, ClaimMutation{
		DeviceID: in.DeviceID, UserID: claims.UserID, ClaimToken: in.ClaimToken, PIN: in.PIN,
		AppID: in.AppID, AppSecret: in.AppSecret, AppCredentialSalt: appSalt, AppCredentialHash: appHash,
		Now: s.cfg.Now(), MaxFailures: s.cfg.MaxPINTries,
	})
	if err != nil {
		return ClaimResult{}, mapRepositoryError(err)
	}
	if err := s.broker.EnsurePrincipal(ctx, "app", in.AppID, in.AppSecret); err != nil {
		return ClaimResult{}, mapBrokerError(err)
	}
	if err := s.ensureBindings(ctx, claims.UserID, in.AppID, in.DeviceID); err != nil {
		return ClaimResult{}, err
	}
	if err := s.repo.SetAppEnrollmentReady(ctx, claims.UserID, in.AppID, in.DeviceID); err != nil {
		return ClaimResult{}, mapRepositoryError(err)
	}
	if err := s.repo.SetClaimReady(ctx, in.DeviceID, claims.UserID); err != nil {
		return ClaimResult{}, mapRepositoryError(err)
	}
	return ClaimResult{
		DeviceID: identity.DeviceID, DeviceName: identity.DeviceName, ClaimState: ClaimReady,
		Broker: s.brokerAccess("app", in.AppID),
	}, nil
}

func (s *Service) EnrollApp(ctx context.Context, in EnrollAppInput) (EnrollAppResult, error) {
	claims, err := s.verifier.Verify(in.Token)
	if err != nil || strings.TrimSpace(claims.UserID) == "" {
		return EnrollAppResult{}, ErrUnauthenticated
	}
	if !validID(in.DeviceID) || !validID(in.AppID) || !validSecret(in.AppSecret) {
		return EnrollAppResult{}, ErrInvalidArgument
	}
	identity, err := s.repo.GetIdentity(ctx, in.DeviceID)
	if err != nil {
		return EnrollAppResult{}, mapRepositoryError(err)
	}
	if identity.OwnerUserID != claims.UserID {
		return EnrollAppResult{}, ErrForbidden
	}
	if identity.ProvisioningState != ProvisionReady || identity.ClaimState != ClaimReady {
		return EnrollAppResult{}, ErrForbidden
	}
	salt, err := newSalt()
	if err != nil {
		return EnrollAppResult{}, ErrUnavailable
	}
	if err := s.repo.EnrollApp(ctx, AppEnrollmentMutation{
		DeviceID: in.DeviceID, UserID: claims.UserID, AppID: in.AppID, AppSecret: in.AppSecret,
		AppCredentialSalt: salt, AppCredentialHash: hashCredential(in.AppSecret, salt),
	}); err != nil {
		return EnrollAppResult{}, mapRepositoryError(err)
	}
	if err := s.broker.EnsurePrincipal(ctx, "app", in.AppID, in.AppSecret); err != nil {
		return EnrollAppResult{}, mapBrokerError(err)
	}
	if err := s.ensureBindings(ctx, claims.UserID, in.AppID, in.DeviceID); err != nil {
		return EnrollAppResult{}, err
	}
	if err := s.repo.SetAppEnrollmentReady(ctx, claims.UserID, in.AppID, in.DeviceID); err != nil {
		return EnrollAppResult{}, mapRepositoryError(err)
	}
	return EnrollAppResult{
		DeviceID: identity.DeviceID, DeviceName: identity.DeviceName, ClaimState: identity.ClaimState,
		Broker: s.brokerAccess("app", in.AppID),
	}, nil
}

func (s *Service) List(ctx context.Context, in ListInput) ([]DeviceView, error) {
	claims, err := s.verifier.Verify(in.Token)
	if err != nil || strings.TrimSpace(claims.UserID) == "" {
		return nil, ErrUnauthenticated
	}
	items, err := s.repo.ListByOwner(ctx, claims.UserID)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	now := s.cfg.Now()
	out := make([]DeviceView, 0, len(items))
	for _, item := range items {
		presence := "offline"
		if item.LastSeen != nil && now.Sub(*item.LastSeen) <= s.cfg.PresenceTTL {
			presence = "online"
		}
		out = append(out, DeviceView{
			DeviceID: item.DeviceID, DeviceName: item.DeviceName, Lifecycle: LifecycleActive,
			ProvisioningState: item.ProvisioningState, ClaimState: item.ClaimState,
			Presence: presence, LastSeen: item.LastSeen, RuntimeState: item.RuntimeState,
		})
	}
	return out, nil
}

func (s *Service) OpenSession(ctx context.Context, in OpenSessionInput) (SessionResult, error) {
	if !validID(in.DeviceID) || !validID(in.BootID) || !validSecret(in.DeviceSecret) {
		return SessionResult{}, ErrInvalidArgument
	}
	identity, err := s.repo.GetIdentity(ctx, in.DeviceID)
	if err != nil {
		return SessionResult{}, mapRepositoryError(err)
	}
	if identity.ProvisioningState != ProvisionReady || !verifyCredential(in.DeviceSecret, identity.CredentialSalt, identity.CredentialHash) {
		return SessionResult{}, ErrUnauthenticated
	}
	sessionID, err := newRandomToken(16)
	if err != nil {
		return SessionResult{}, ErrUnavailable
	}
	sessionToken, err := newRandomToken(32)
	if err != nil {
		return SessionResult{}, ErrUnavailable
	}
	salt, err := newSalt()
	if err != nil {
		return SessionResult{}, ErrUnavailable
	}
	expiresAt := s.cfg.Now().Add(s.cfg.SessionTTL)
	identity, err = s.repo.RotateSession(ctx, in.DeviceID, sessionID, salt, hashCode(sessionToken, salt), in.BootID, expiresAt)
	if err != nil {
		return SessionResult{}, mapRepositoryError(err)
	}
	return SessionResult{
		DeviceID: in.DeviceID, SessionID: sessionID, SessionToken: sessionToken,
		SessionEpoch: identity.SessionEpoch, ExpiresAt: expiresAt,
		ClaimState: identity.ClaimState, ClaimExpiresAt: visibleClaimExpiry(identity),
	}, nil
}

func (s *Service) ReportPresence(ctx context.Context, in PresenceInput) (PresenceResult, error) {
	if !validID(in.DeviceID) || !validID(in.BootID) || strings.TrimSpace(in.SessionID) == "" || strings.TrimSpace(in.SessionToken) == "" || in.Seq <= 0 {
		return PresenceResult{}, ErrInvalidArgument
	}
	rawState, err := json.Marshal(in.State)
	if err != nil || len(rawState) > maxRuntimeState {
		return PresenceResult{}, ErrInvalidArgument
	}
	identity, err := s.repo.GetIdentity(ctx, in.DeviceID)
	if err != nil {
		return PresenceResult{}, mapRepositoryError(err)
	}
	if !verifyCode(in.SessionToken, identity.SessionTokenSalt, identity.SessionTokenHash) {
		return PresenceResult{}, ErrUnauthenticated
	}
	now := s.cfg.Now()
	identity, err = s.repo.UpdatePresence(ctx, in, identity.SessionTokenHash, now)
	if err != nil {
		return PresenceResult{}, mapRepositoryError(err)
	}
	return PresenceResult{
		Accepted: true, SessionEpoch: identity.SessionEpoch, Seq: identity.LastSeq, LastSeen: *identity.LastSeen,
		ClaimState: identity.ClaimState, ClaimExpiresAt: visibleClaimExpiry(identity),
	}, nil
}

func visibleClaimExpiry(identity Identity) *time.Time {
	if identity.ClaimState != ClaimUnclaimed || identity.ClaimExpiresAt.IsZero() {
		return nil
	}
	expiresAt := identity.ClaimExpiresAt
	return &expiresAt
}

func (s *Service) ensureBindings(ctx context.Context, owner, appID, deviceID string) error {
	if _, err := s.cloud.RegisterDevice(ctx, owner, deviceID); err != nil {
		if core.CodeOf(err) != core.CodeConflict {
			return mapCloudError(err)
		}
		if _, getErr := s.cloud.GetDevice(ctx, owner, deviceID); getErr != nil {
			return ErrConflict
		}
	}
	if _, err := s.cloud.RegisterApp(ctx, owner, appID); err != nil {
		if core.CodeOf(err) != core.CodeConflict {
			return mapCloudError(err)
		}
		if _, getErr := s.cloud.GetApp(ctx, owner, appID); getErr != nil {
			return ErrConflict
		}
	}
	_, err := s.cloud.PutGrant(ctx, owner, binding.Grant{
		AppID: appID, DeviceID: deviceID, AppToDevice: true, DeviceToApp: true,
	})
	return mapCloudError(err)
}

func (s *Service) brokerAccess(kind, id string) BrokerAccess {
	if kind == "device" {
		return BrokerAccess{Endpoint: s.cfg.BrokerEndpoint, Username: "device:" + id, PublishTopic: "iot/" + id + "/up", SubscribeTopic: "iot/" + id + "/down"}
	}
	return BrokerAccess{Endpoint: s.cfg.BrokerEndpoint, Username: "app:" + id, PublishTopic: "app/" + id + "/send", SubscribeTopic: "app/" + id + "/recv"}
}

func newClaimCodes() (string, []byte, []byte, string, []byte, []byte, error) {
	token, err := newRandomToken(16)
	if err != nil {
		return "", nil, nil, "", nil, nil, err
	}
	pin, err := newPIN()
	if err != nil {
		return "", nil, nil, "", nil, nil, err
	}
	tokenSalt, err := newSalt()
	if err != nil {
		return "", nil, nil, "", nil, nil, err
	}
	pinSalt, err := newSalt()
	if err != nil {
		return "", nil, nil, "", nil, nil, err
	}
	return token, tokenSalt, hashCode(token, tokenSalt), pin, pinSalt, hashCode(pin, pinSalt), nil
}

func validID(value string) bool { return binding.ValidID(value) }

func validName(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed != "" && len(trimmed) <= 100
}

func mapRepositoryError(err error) error {
	for _, candidate := range []error{ErrInvalidArgument, ErrUnauthenticated, ErrForbidden, ErrConflict, ErrNotFound, ErrExpired, ErrRateLimited, ErrStalePresence} {
		if errors.Is(err, candidate) {
			return candidate
		}
	}
	return ErrUnavailable
}

func mapBrokerError(err error) error {
	if errors.Is(err, ErrConflict) {
		return ErrConflict
	}
	return ErrUnavailable
}

func mapCloudError(err error) error {
	if err == nil {
		return nil
	}
	switch core.CodeOf(err) {
	case core.CodeInvalidArgument:
		return ErrInvalidArgument
	case core.CodeForbidden, core.CodeUnauthenticated:
		return ErrForbidden
	case core.CodeConflict:
		return ErrConflict
	case core.CodeNotFound:
		return ErrNotFound
	default:
		return ErrUnavailable
	}
}
