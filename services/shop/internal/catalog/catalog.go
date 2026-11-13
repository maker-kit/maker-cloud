package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
)

var (
	ErrInvalidArgument = errors.New("shop: invalid argument")
	ErrNotFound        = errors.New("shop: product not found")
)

type Price struct {
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amount_minor"`
}

type Image struct {
	URL        string `json:"url"`
	SourceURL  string `json:"source_url"`
	Creator    string `json:"creator"`
	LicenseID  string `json:"license_id"`
	LicenseURL string `json:"license_url"`
}

type Product struct {
	ID          string            `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Summary     string            `json:"summary"`
	Description string            `json:"description"`
	Category    string            `json:"category"`
	Price       Price             `json:"price"`
	Image       Image             `json:"image"`
	Specs       map[string]string `json:"specs,omitempty"`
}

type File struct {
	Version  int       `json:"version"`
	DemoOnly bool      `json:"demo_only"`
	Products []Product `json:"products"`
}

type ListQuery struct {
	Category string
	Limit    int
	Offset   int
}

type ListResult struct {
	Items  []Product `json:"items"`
	Total  int       `json:"total"`
	Limit  int       `json:"limit"`
	Offset int       `json:"offset"`
}

type Store struct {
	products []Product
	byID     map[string]Product
}

func Load(path string) (*Store, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var config File
	if err := decoder.Decode(&config); err != nil {
		return nil, err
	}
	if config.Version != 1 || !config.DemoOnly || len(config.Products) == 0 {
		return nil, errors.New("shop: catalog header is invalid")
	}
	store := &Store{byID: make(map[string]Product, len(config.Products))}
	seenSlugs := map[string]bool{}
	for index, product := range config.Products {
		if err := validate(product); err != nil {
			return nil, fmt.Errorf("shop: product %d: %w", index, err)
		}
		if _, exists := store.byID[product.ID]; exists || seenSlugs[product.Slug] {
			return nil, fmt.Errorf("shop: product %d: duplicate id or slug", index)
		}
		store.byID[product.ID] = clone(product)
		seenSlugs[product.Slug] = true
		store.products = append(store.products, clone(product))
	}
	sort.Slice(store.products, func(i, j int) bool { return store.products[i].ID < store.products[j].ID })
	return store, nil
}

func (s *Store) List(query ListQuery) (ListResult, error) {
	if query.Limit <= 0 || query.Limit > 100 || query.Offset < 0 || (query.Category != "" && !validCategory(query.Category)) {
		return ListResult{}, ErrInvalidArgument
	}
	filtered := make([]Product, 0, len(s.products))
	for _, product := range s.products {
		if query.Category == "" || product.Category == query.Category {
			filtered = append(filtered, clone(product))
		}
	}
	end := query.Offset + query.Limit
	if end > len(filtered) {
		end = len(filtered)
	}
	items := []Product{}
	if query.Offset < len(filtered) {
		items = filtered[query.Offset:end]
	}
	return ListResult{Items: items, Total: len(filtered), Limit: query.Limit, Offset: query.Offset}, nil
}

func (s *Store) Get(id string) (Product, error) {
	product, ok := s.byID[strings.TrimSpace(id)]
	if !ok {
		return Product{}, ErrNotFound
	}
	return clone(product), nil
}

func validate(product Product) error {
	values := []string{product.ID, product.Slug, product.Name, product.Summary, product.Description, product.Category,
		product.Price.Currency, product.Image.URL, product.Image.SourceURL, product.Image.Creator, product.Image.LicenseID, product.Image.LicenseURL}
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return ErrInvalidArgument
		}
	}
	if !validID(product.ID) || !validID(product.Slug) || !validCategory(product.Category) ||
		product.Price.Currency != "CNY" || product.Price.AmountMinor < 0 || len(product.Specs) == 0 ||
		!httpsURL(product.Image.URL) || !httpsURL(product.Image.SourceURL) || !httpsURL(product.Image.LicenseURL) {
		return ErrInvalidArgument
	}
	for key, value := range product.Specs {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
			return ErrInvalidArgument
		}
	}
	return nil
}

func validID(value string) bool {
	if value == "" || len(value) > 80 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func validCategory(value string) bool {
	return value == "module" || value == "engraver" || value == "cutter" || value == "accessory"
}

func httpsURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}

func clone(product Product) Product {
	copy := product
	copy.Specs = make(map[string]string, len(product.Specs))
	for key, value := range product.Specs {
		copy.Specs[key] = value
	}
	return copy
}
