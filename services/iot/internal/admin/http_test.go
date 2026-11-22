package admin

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPageAndSnapshotAreServed(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, nil))
	for _, target := range []string{"/admin/", "/admin/api/snapshot"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d", target, recorder.Code)
		}
	}
}

func TestAdminWriteRejectsCrossOrigin(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, nil))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/admin/api/devices", bytes.NewBufferString(`{"device_id":"device-a"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://evil.example")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestSnapshotJSONCannotContainCredentialFields(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, userDirectoryFake{
		users: []PublicUser{{UserID: "user-a", Name: "alice", DisplayName: "Alice"}},
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/api/snapshot", nil))
	body := recorder.Body.String()
	for _, forbidden := range []string{"password", "token", "secret", "private_key"} {
		if strings.Contains(strings.ToLower(body), forbidden) {
			t.Fatalf("snapshot leaked forbidden field %q: %s", forbidden, body)
		}
	}
}

func TestReadOnlyManagementRoutesExposeCredentialFreePagesAndDetails(t *testing.T) {
	device := OnboardingDevice{
		DeviceID: "device-real", DeviceName: "Laser", OwnerUserID: "user-a",
		AppID: "app-real", ProvisioningState: "ready", ClaimState: "ready", Presence: "online",
	}
	binding := DeviceBinding{
		UserID: "user-a", DeviceID: device.DeviceID, DeviceName: device.DeviceName,
		AppID: device.AppID, ProvisioningState: "ready", ClaimState: "ready", Presence: "online",
	}
	handler := NewHTTPHandler(NewService(&cloudFake{}, userDirectoryFake{
		users: []PublicUser{{UserID: "user-a", Name: "alice", DisplayName: "Alice"}},
	}, onboardingDirectoryFake{
		devices: OnboardingDevicePage{Items: []OnboardingDevice{device}, Limit: 25},
		device:  device, bindings: DeviceBindingPage{Items: []DeviceBinding{binding}, Limit: 25}, binding: binding,
	}))
	for _, target := range []string{
		"/admin/api/users?offset=0&limit=25&q=ali",
		"/admin/api/users/user-a",
		"/admin/api/onboarding/devices?claim_state=ready&presence=online",
		"/admin/api/onboarding/devices/device-real",
		"/admin/api/onboarding/bindings?user_id=user-a",
		"/admin/api/onboarding/bindings/device-real",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", target, recorder.Code, recorder.Body.String())
		}
		body := strings.ToLower(recorder.Body.String())
		for _, forbidden := range []string{"password", "credential_hash", "credential_salt", "claim_token", "claim_pin", "session_token", "private_key"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s leaked %q: %s", target, forbidden, body)
			}
		}
		if recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s Cache-Control = %q", target, recorder.Header().Get("Cache-Control"))
		}
	}
}

func TestReadOnlyManagementRoutesRejectInvalidPagination(t *testing.T) {
	handler := NewHTTPHandler(NewService(&cloudFake{}, userDirectoryFake{}, onboardingDirectoryFake{}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/api/users?limit=101", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestEmbeddedAdminUIUsesOnlyReadManagementAPIs(t *testing.T) {
	app, err := embeddedWeb.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(app)
	for _, endpoint := range []string{"./api/users", "./api/onboarding/devices", "./api/onboarding/bindings"} {
		if !strings.Contains(source, endpoint) {
			t.Fatalf("admin UI does not use %s", endpoint)
		}
	}
	for _, forbidden := range []string{"api/snapshot", "api/grants", `method: "POST"`, `method: "PUT"`, `method: "DELETE"`, "sample-user", "sample-device"} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("admin UI contains forbidden write or prototype marker %q", forbidden)
		}
	}
}

func TestEmbeddedAdminUIUsesUnifiedCavoThemes(t *testing.T) {
	readAsset := func(name string) string {
		t.Helper()
		asset, err := embeddedWeb.ReadFile("web/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(asset)
	}

	index := readAsset("index.html")
	start := strings.Index(index, `<select id="palette">`)
	if start < 0 {
		t.Fatal("palette selector is missing")
	}
	paletteSelect := index[start:]
	end := strings.Index(paletteSelect, "</select>")
	if end < 0 {
		t.Fatal("palette selector is not closed")
	}
	paletteSelect = paletteSelect[:end]
	wantPalettes := []string{"laser", "gradient", "lavender", "tiffany", "orange", "apricot", "yellow", "cabernet", "glacier", "blue", "teal", "green", "coral"}
	if count := strings.Count(paletteSelect, `<option value="`); count != len(wantPalettes) {
		t.Fatalf("palette option count = %d, want %d", count, len(wantPalettes))
	}
	cursor := 0
	for _, palette := range wantPalettes {
		position := strings.Index(paletteSelect[cursor:], `<option value="`+palette+`">`)
		if position < 0 {
			t.Fatalf("palette %q is missing or out of order", palette)
		}
		cursor += position + 1
	}
	if strings.Contains(paletteSelect, `value="pine"`) {
		t.Fatal("legacy pine palette is still exposed as a production option")
	}
	if strings.Count(paletteSelect, "· 默认") != 1 || !strings.Contains(paletteSelect, `<option value="laser">蓝紫激光渐变 · 默认</option>`) {
		t.Fatal("laser must be the sole labeled default palette")
	}
	if !strings.Contains(index, `<body data-theme="light" data-palette="laser">`) || !strings.Contains(index, `class="appearance-swatch"`) {
		t.Fatal("admin UI does not start with laser or expose the current fill preview")
	}

	style := readAsset("style.css")
	for _, fragment := range []string{
		`--soft: #f1f3f4;`, `--line: #e1e5e7;`, `--good: #236444;`, `--danger: #b5373d;`,
		`--soft: #2b3236;`, `--line: #3a4448;`, `--good: #92d4aa;`, `--danger: #ffadb2;`,
		`body[data-palette="laser"] { --accent: #6c8cff; --accent-ink: #4e57bd; --button: #6c8cff; --on-button: #141827; --tint: #eff0ff; }`,
		`body[data-palette="gradient"] { --accent: #6c8cff; --accent-ink: #4e57bd; --button: #6c8cff; --on-button: #141827; --tint: #eff0ff; }`,
		`body[data-palette="lavender"] { --accent: #b18cff; --accent-ink: #7250b2; --button: #b18cff; --on-button: #241735; --tint: #f3eefc; }`,
		`body[data-palette="tiffany"] { --accent: #81d8d0; --accent-ink: #146e69; --button: #81d8d0; --on-button: #173f3c; --tint: #e5f7f4; }`,
		`body[data-palette="orange"] { --accent: #f28b61; --accent-ink: #a8431b; --button: #f28b61; --on-button: #252a26; --tint: #fff0e8; }`,
		`body[data-palette="apricot"] { --accent: #f4a078; --accent-ink: #994216; --button: #f4a078; --on-button: #252a26; --tint: #fff3e9; }`,
		`body[data-palette="yellow"] { --accent: #e5be3a; --accent-ink: #786008; --button: #e5be3a; --on-button: #252a26; --tint: #fbf3d8; }`,
		`body[data-palette="cabernet"] { --accent: #75313e; --accent-ink: #75313e; --button: #7a3b42; --on-button: #ffffff; --tint: #f6ecee; }`,
		`body[data-palette="glacier"] { --accent: #276678; --accent-ink: #276678; --button: #4a9db0; --on-button: #04212a; --tint: rgba(74, 157, 176, .14); }`,
		`body[data-palette="blue"] { --accent: #3366ee; --accent-ink: #3366ee; --button: #3366ee; --on-button: #ffffff; --tint: #edf2ff; }`,
		`body[data-palette="teal"] { --accent: #087e8b; --accent-ink: #087e8b; --button: #087e8b; --on-button: #ffffff; --tint: #e7f4f5; }`,
		`body[data-palette="green"] { --accent: #16784b; --accent-ink: #16784b; --button: #16784b; --on-button: #ffffff; --tint: #eaf5ee; }`,
		`body[data-palette="coral"] { --accent: #c44458; --accent-ink: #c44458; --button: #c44458; --on-button: #ffffff; --tint: #fceef1; }`,
		`body[data-theme="dark"][data-palette="orange"] { --accent: #f28b61; --accent-ink: #ffb58f; --button: #f28b61; --on-button: #252a26; --tint: #483126; }`,
		`body[data-theme="dark"][data-palette="apricot"] { --accent: #f4a078; --accent-ink: #ffd0b6; --button: #f4a078; --on-button: #252a26; --tint: #443129; }`,
		`body[data-theme="dark"][data-palette="yellow"] { --accent: #e5be3a; --accent-ink: #ebd16c; --button: #e5be3a; --on-button: #252a26; --tint: #38321d; }`,
		`body[data-theme="dark"][data-palette="cabernet"] { --accent: #e6abb6; --accent-ink: #e6abb6; --button: #d28d9a; --on-button: #2a171d; --tint: #3e2b30; }`,
		`body[data-theme="dark"][data-palette="glacier"] { --accent: #72d7ff; --accent-ink: #72d7ff; --button: #72d7ff; --on-button: #061016; --tint: rgba(114, 215, 255, .14); }`,
		`body[data-theme="dark"][data-palette="blue"] { --accent: #8baaff; --accent-ink: #8baaff; --button: #3366ee; --on-button: #ffffff; --tint: #2a3758; }`,
		`body[data-theme="dark"][data-palette="teal"] { --accent: #61c9d2; --accent-ink: #61c9d2; --button: #087e8b; --on-button: #ffffff; --tint: #213f46; }`,
		`body[data-theme="dark"][data-palette="green"] { --accent: #72cda1; --accent-ink: #72cda1; --button: #16784b; --on-button: #ffffff; --tint: #263e32; }`,
		`body[data-theme="dark"][data-palette="coral"] { --accent: #ff95a6; --accent-ink: #ff95a6; --button: #c44458; --on-button: #ffffff; --tint: #492e38; }`,
		`body[data-theme="dark"][data-palette="laser"] { --accent: #6c8cff; --accent-ink: #9cafff; --button: #6c8cff; --on-button: #141827; --tint: #293249; }`,
		`body[data-theme="dark"][data-palette="gradient"] { --accent: #6c8cff; --accent-ink: #9cafff; --button: #6c8cff; --on-button: #141827; --tint: #293249; }`,
		`body[data-theme="dark"][data-palette="lavender"] { --accent: #b18cff; --accent-ink: #b18cff; --button: #b18cff; --on-button: #241735; --tint: #322b43; }`,
		`body[data-theme="dark"][data-palette="tiffany"] { --accent: #81d8d0; --accent-ink: #91e1d9; --button: #81d8d0; --on-button: #173f3c; --tint: #203e3c; }`,
		`--action-fill: linear-gradient(90deg, #6c8cff 0%, #b18cff 100%);`,
		`body[data-palette="gradient"] { --action-fill: linear-gradient(90deg, #6c8cff 0%, #b18cff 55%, #fb7185 100%); }`,
		`body:not([data-palette="laser"]):not([data-palette="gradient"]) { --action-fill: var(--button); }`,
		`.search-submit { position: absolute; top: 2px; right: 2px; min-height: 32px; padding: 5px 10px; background: var(--action-fill); color: var(--on-button); }`,
		`.appearance-swatch { width: 32px; height: 12px; margin-left: 6px; display: inline-block; vertical-align: middle; border-radius: 6px; background: var(--action-fill, var(--button)); }`,
	} {
		if !strings.Contains(style, fragment) {
			t.Fatalf("theme stylesheet is missing %q", fragment)
		}
	}
	if strings.Contains(style, `data-palette="pine"`) {
		t.Fatal("legacy pine palette still has a production CSS theme")
	}

	app := readAsset("app.js")
	for _, fragment := range []string{
		`colors: { light: "laser", dark: "laser" }`,
		`const migrated = value === "pine" ? "green" : value;`,
		`normalizePalette(saved?.colors?.[mode]) || legacyPalette || "laser"`,
		`appearance.palette = appearance.colors[appearance.theme];`,
		`appearance.colors[appearance.theme] = appearance.palette;`,
		`["laser", "linear-gradient(90deg, #6C8CFF 0%, #B18CFF 100%)"]`,
		`["gradient", "linear-gradient(90deg, #6C8CFF 0%, #B18CFF 55%, #FB7185 100%)"]`,
		`paletteFills.get(appearance.palette) || "var(--button)"`,
		`localStorage.setItem(appearanceKey, JSON.stringify(appearance));`,
	} {
		if !strings.Contains(app, fragment) {
			t.Fatalf("appearance persistence is missing %q", fragment)
		}
	}
}
