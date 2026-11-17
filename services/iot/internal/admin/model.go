package admin

import "time"

// PublicUser is the only account shape the admin application may expose.
// Password hashes, tokens, signing material, and other credentials have no
// representation in this contract.
type PublicUser struct {
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type SourceState struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type Device struct {
	DeviceID string `json:"device_id"`
	OwnerID  string `json:"owner_id"`
	Status   string `json:"status"`
	Created  int64  `json:"created_at"`
	Updated  int64  `json:"updated_at"`
}

type App struct {
	AppID   string `json:"app_id"`
	OwnerID string `json:"owner_id"`
	Status  string `json:"status"`
	Created int64  `json:"created_at"`
	Updated int64  `json:"updated_at"`
}

type Grant struct {
	AppID       string `json:"app_id"`
	DeviceID    string `json:"device_id"`
	OwnerID     string `json:"owner_id"`
	AppToDevice bool   `json:"app_to_device"`
	DeviceToApp bool   `json:"device_to_app"`
	Created     int64  `json:"created_at"`
	Updated     int64  `json:"updated_at"`
}

type Snapshot struct {
	OwnerID        string       `json:"owner_id"`
	IdentityLinked bool         `json:"identity_linked"`
	IdentityNote   string       `json:"identity_note"`
	UserSource     SourceState  `json:"user_source"`
	Users          []PublicUser `json:"users"`
	Devices        []Device     `json:"devices"`
	Apps           []App        `json:"apps"`
	Grants         []Grant      `json:"grants"`
}

const (
	DefaultPageSize = 25
	MaxPageSize     = 100
)

type ListQuery struct {
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Query  string `json:"q,omitempty"`
}

type DeviceQuery struct {
	ListQuery
	ProvisioningState string `json:"provisioning_state,omitempty"`
	ClaimState        string `json:"claim_state,omitempty"`
	Presence          string `json:"presence,omitempty"`
}

type BindingQuery struct {
	ListQuery
	UserID     string `json:"user_id,omitempty"`
	ClaimState string `json:"claim_state,omitempty"`
}

type PublicUserPage struct {
	Items      []PublicUser `json:"items"`
	Offset     int          `json:"offset"`
	Limit      int          `json:"limit"`
	HasMore    bool         `json:"has_more"`
	NextOffset int          `json:"next_offset"`
}

// OnboardingDevice is the credential-free management projection of a device identity.
type OnboardingDevice struct {
	DeviceID          string     `json:"device_id"`
	DeviceName        string     `json:"device_name"`
	ProvisioningState string     `json:"provisioning_state"`
	ClaimState        string     `json:"claim_state"`
	OwnerUserID       string     `json:"owner_user_id,omitempty"`
	AppID             string     `json:"app_id,omitempty"`
	Presence          string     `json:"presence"`
	LastSeen          *time.Time `json:"last_seen,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type OnboardingDevicePage struct {
	Items      []OnboardingDevice `json:"items"`
	Offset     int                `json:"offset"`
	Limit      int                `json:"limit"`
	HasMore    bool               `json:"has_more"`
	NextOffset int                `json:"next_offset"`
}

// DeviceBinding is a real JWT-claim association, not a legacy cloud grant.
type DeviceBinding struct {
	UserID            string     `json:"user_id"`
	DeviceID          string     `json:"device_id"`
	DeviceName        string     `json:"device_name"`
	AppID             string     `json:"app_id"`
	ProvisioningState string     `json:"provisioning_state"`
	ClaimState        string     `json:"claim_state"`
	Presence          string     `json:"presence"`
	LastSeen          *time.Time `json:"last_seen,omitempty"`
}

type DeviceBindingPage struct {
	Items      []DeviceBinding `json:"items"`
	Offset     int             `json:"offset"`
	Limit      int             `json:"limit"`
	HasMore    bool            `json:"has_more"`
	NextOffset int             `json:"next_offset"`
}
