package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/xt-line/maker-kit/maker-cloud/services/shop/internal/catalog"
)

func testStore(t *testing.T) *catalog.Store {
	t.Helper()
	store, err := catalog.Load("../../catalog/products.json")
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestHTTPListAndDetail(t *testing.T) {
	handler := HTTPHandler(testStore(t))
	list := httptest.NewRecorder()
	handler.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/v1/products?category=cutter&limit=2&offset=0", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d", list.Code)
	}
	var page catalog.ListResult
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil || page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("page = %+v err=%v", page, err)
	}
	detail := httptest.NewRecorder()
	handler.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/v1/products/laser-head-cnc", nil))
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d", detail.Code)
	}
	missing := httptest.NewRecorder()
	handler.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/v1/products/missing", nil))
	if missing.Code != http.StatusNotFound || missing.Body.String() != "{\"code\":\"not_found\"}\n" {
		t.Fatalf("missing = %d %s", missing.Code, missing.Body.String())
	}
}
