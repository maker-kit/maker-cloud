package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateRejectsCallerControlledSurfaceObjects(t *testing.T) {
	body := `{
  "schema_version": 1,
  "idempotency_key": "surface-with-object-override",
  "archive": {
    "object_ref": "rule-box",
    "sha256": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "size_bytes": 1,
    "mime_type": "application/vnd.cavo.project+zip"
  },
  "source": {
    "head_token": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "revision": 2
  },
  "cam_request": {
    "schemaVersion": 1,
    "sourceRevision": 2,
    "machineProfile": {"id": "cavo-virtual-c-v1", "version": "1"},
    "toleranceMm": 0.05,
    "surfaceBindingId": "front-decoration",
    "objectIds": ["caller-selected-object"]
  },
  "sdk_version": "0.1.0"
}`
	request := httptest.NewRequest(http.MethodPost, "/v1/cam/jobs", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	HTTPHandler(nil).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"invalid_argument"`) {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
}
