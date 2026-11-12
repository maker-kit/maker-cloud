package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestInspectorVerifiesTicketBytesAndMetadata(t *testing.T) {
	body := []byte("actual community thumbnail")
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Host {
		case "asset-api.test":
			if request.Header.Get("X-Iot-Owner-Id") != "demo-owner" {
				t.Fatalf("owner header = %q", request.Header.Get("X-Iot-Owner-Id"))
			}
			return response(http.StatusOK, "application/json", `{"url":"http://blob.test/object"}`), nil
		case "blob.test":
			return response(http.StatusOK, "image/png", string(body)), nil
		default:
			t.Fatalf("unexpected request URL: %s", request.URL)
			return nil, nil
		}
	})}
	inspector, err := newInspector("http://asset-api.test", "demo-owner", time.Second, client)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	size := int64(len(body))
	artifact := work.ArtifactRef{
		URL: "cavo-object:owners/key", Kind: "thumbnail", MimeType: "image/png",
		SHA256: hex.EncodeToString(sum[:]), SizeBytes: &size,
	}
	if err := inspector.Inspect(context.Background(), artifact); err != nil {
		t.Fatal(err)
	}

	artifact.SHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := inspector.Inspect(context.Background(), artifact); err != work.ErrAssetUnavailable {
		t.Fatalf("mismatched digest error = %v", err)
	}
}

func response(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
