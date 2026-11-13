package catalog

import "testing"

func TestCheckedInCatalog(t *testing.T) {
	store, err := Load("../../catalog/products.json")
	if err != nil {
		t.Fatal(err)
	}
	all, err := store.List(ListQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 10 || len(all.Items) != 10 {
		t.Fatalf("catalog count = %+v", all)
	}
	modules, err := store.List(ListQuery{Category: "module", Limit: 2, Offset: 1})
	if err != nil || modules.Total != 3 || len(modules.Items) != 2 {
		t.Fatalf("module page = %+v err=%v", modules, err)
	}
	product, err := store.Get("laser-module-5mw-red")
	if err != nil || product.Image.LicenseID != "CC-BY-SA-4.0" || product.Image.Creator == "" {
		t.Fatalf("product = %+v err=%v", product, err)
	}
	product.Specs["use"] = "mutated"
	again, _ := store.Get(product.ID)
	if again.Specs["use"] == "mutated" {
		t.Fatal("caller mutated catalog state")
	}
}

func TestListRejectsInvalidPaginationAndCategory(t *testing.T) {
	store, err := Load("../../catalog/products.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []ListQuery{{Limit: 0}, {Limit: 101}, {Limit: 10, Offset: -1}, {Category: "orders", Limit: 10}} {
		if _, err := store.List(query); err != ErrInvalidArgument {
			t.Fatalf("query %+v error = %v", query, err)
		}
	}
}
