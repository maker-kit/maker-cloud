package admin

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
