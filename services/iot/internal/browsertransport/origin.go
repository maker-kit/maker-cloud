package browsertransport

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// ParseOrigins accepts exact origins only. Empty configuration permits only
// same-origin WebSockets; HTTP APIs continue to use the existing same-origin facade.
func ParseOrigins(raw string, requireTLS bool) ([]string, error) {
	var origins []string
	if raw == "" {
		return origins, nil
	}
	for _, entry := range strings.Split(raw, ",") {
		origin := strings.TrimSpace(entry)
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil ||
			(u.Scheme != "http" && u.Scheme != "https") || (requireTLS && u.Scheme != "https") ||
			u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(origin, "*") || u.String() != origin {
			return nil, errors.New("IOT_BROWSER_ORIGINS requires exact HTTP(S) origins (HTTPS in prod)")
		}
		origins = append(origins, origin)
	}
	return origins, nil
}

func allowedOrigin(r *http.Request, origins []string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || len(r.Header.Values("Origin")) != 1 {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if origin == scheme+"://"+r.Host {
		return true
	}
	for _, allowed := range origins {
		if origin == allowed {
			return true
		}
	}
	return false
}
