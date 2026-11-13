package main

import (
	"log"
	"net/http"
	"os"

	"github.com/xt-line/maker-kit/maker-cloud/services/shop/internal/catalog"
	"github.com/xt-line/maker-kit/maker-cloud/services/shop/internal/transport"
)

func main() {
	catalogFile := envOr("SHOP_CATALOG_FILE", "/app/catalog/products.json")
	listenAddr := envOr("SHOP_LISTEN_ADDR", ":8083")
	store, err := catalog.Load(catalogFile)
	if err != nil {
		log.Fatalf("shop-service: load catalog: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/mcp", transport.MCPHandler(store))
	mux.Handle("/", transport.HTTPHandler(store))
	log.Printf("shop-service listening on %s", listenAddr)
	if err := http.ListenAndServe(listenAddr, mux); err != nil {
		log.Fatalf("shop-service: %v", err)
	}
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
