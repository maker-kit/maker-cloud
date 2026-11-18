// Package deviceclaim owns device bootstrap, user claim, and presence state.
// It deliberately leaves Frame routing and device action payloads in cloud-sdk.
package deviceclaim

import (
	"errors"
	"time"
)

const (
	ProvisionPending = "pending"
	ProvisionReady   = "ready"
	ProvisionFailed  = "failed"
	ClaimUnclaimed   = "unclaimed"
	ClaimPending     = "pending"
	ClaimReady       = "ready"
	LifecycleActive  = "active"
)

var (
	ErrInvalidArgument = errors.New("deviceclaim: invalid argument")
	ErrUnauthenticated = errors.New("deviceclaim: unauthenticated")
	ErrForbidden       = errors.New("deviceclaim: forbidden")
	ErrConflict        = errors.New("deviceclaim: conflict")
	ErrNotFound        = errors.New("deviceclaim: not found")
	ErrExpired         = errors.New("deviceclaim: expired")
	ErrRateLimited     = errors.New("deviceclaim: rate limited")
	ErrStalePresence   = errors.New("deviceclaim: stale presence")
	ErrUnavailable     = errors.New("deviceclaim: unavailable")
)

type RegisterInput struct {
	DeviceID     string `json:"device_id"`
	DeviceName   string `json:"device_name"`
	DeviceSecret string `json:"device_secret"`
}

type ClaimInput struct {
	Token      string `json:"token"`
	DeviceID   string `json:"device_id"`
	ClaimToken string `json:"claim_token,omitempty"`
	PIN        string `json:"pin,omitempty"`
	AppID      string `json:"app_id"`
	AppSecret  string `json:"app_secret"`
}

type EnrollAppInput struct {
	Token     string `json:"token"`
	DeviceID  string `json:"device_id"`
	AppID     string `json:"app_id"`
	AppSecret string `json:"app_secret"`
}

type ListInput struct {
	Token string `json:"token"`
}

type OpenSessionInput struct {
	DeviceID     string `json:"device_id"`
	DeviceSecret string `json:"device_secret"`
	BootID       string `json:"boot_id"`
}

type PresenceInput struct {
	DeviceID     string         `json:"device_id"`
	SessionID    string         `json:"session_id"`
	SessionToken string         `json:"session_token"`
	BootID       string         `json:"boot_id"`
	Seq          int64          `json:"seq"`
	State        map[string]any `json:"state"`
}

type BrokerAccess struct {
	Endpoint       string `json:"endpoint"`
	Username       string `json:"username"`
	PublishTopic   string `json:"publish_topic"`
	SubscribeTopic string `json:"subscribe_topic"`
}

type ClaimCode struct {
	Token     string    `json:"token"`
	PIN       string    `json:"pin"`
	ExpiresAt time.Time `json:"expires_at"`
}

type RegisterResult struct {
	DeviceID          string       `json:"device_id"`
	DeviceName        string       `json:"device_name"`
	ProvisioningState string       `json:"provisioning_state"`
	Broker            BrokerAccess `json:"broker"`
	Claim             ClaimCode    `json:"claim"`
}

type ClaimResult struct {
	DeviceID   string       `json:"device_id"`
	DeviceName string       `json:"device_name"`
	ClaimState string       `json:"claim_state"`
	Broker     BrokerAccess `json:"broker"`
}

type EnrollAppResult struct {
	DeviceID   string       `json:"device_id"`
	DeviceName string       `json:"device_name"`
	ClaimState string       `json:"claim_state"`
	Broker     BrokerAccess `json:"broker"`
}

type DeviceView struct {
	DeviceID          string         `json:"device_id"`
	DeviceName        string         `json:"device_name"`
	Lifecycle         string         `json:"lifecycle"`
	ProvisioningState string         `json:"provisioning_state"`
	ClaimState        string         `json:"claim_state"`
	Presence          string         `json:"presence"`
	LastSeen          *time.Time     `json:"last_seen,omitempty"`
	RuntimeState      map[string]any `json:"runtime_state,omitempty"`
}

type SessionResult struct {
	DeviceID       string     `json:"device_id"`
	SessionID      string     `json:"session_id"`
	SessionToken   string     `json:"session_token"`
	SessionEpoch   int64      `json:"session_epoch"`
	ExpiresAt      time.Time  `json:"expires_at"`
	ClaimState     string     `json:"claim_state"`
	ClaimExpiresAt *time.Time `json:"claim_expires_at,omitempty"`
}

type PresenceResult struct {
	Accepted       bool       `json:"accepted"`
	SessionEpoch   int64      `json:"session_epoch"`
	Seq            int64      `json:"seq"`
	LastSeen       time.Time  `json:"last_seen"`
	ClaimState     string     `json:"claim_state"`
	ClaimExpiresAt *time.Time `json:"claim_expires_at,omitempty"`
}

type Identity struct {
	DeviceID          string
	DeviceName        string
	CredentialSalt    []byte
	CredentialHash    []byte
	ProvisioningState string
	OwnerUserID       string
	ClaimState        string
	ClaimTokenSalt    []byte
	ClaimTokenHash    []byte
	ClaimPINSalt      []byte
	ClaimPINHash      []byte
	ClaimExpiresAt    time.Time
	ClaimFailures     int
	AppID             string
	AppCredentialSalt []byte
	AppCredentialHash []byte
	SessionID         string
	SessionTokenSalt  []byte
	SessionTokenHash  []byte
	SessionEpoch      int64
	SessionExpiresAt  time.Time
	BootID            string
	LastSeq           int64
	LastSeen          *time.Time
	RuntimeState      map[string]any
}

type ClaimMutation struct {
	DeviceID          string
	UserID            string
	ClaimToken        string
	PIN               string
	AppID             string
	AppSecret         string
	AppCredentialSalt []byte
	AppCredentialHash []byte
	Now               time.Time
	MaxFailures       int
}

type AppEnrollmentMutation struct {
	DeviceID          string
	UserID            string
	AppID             string
	AppSecret         string
	AppCredentialSalt []byte
	AppCredentialHash []byte
}
