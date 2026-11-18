package deviceclaim

import (
	"strings"
	"testing"
)

func TestDecodeDynSecResponseUsesPerCommandCorrelation(t *testing.T) {
	body := []byte(`{"responses":[{"command":"getClient","data":{"client":{"username":"cloud"}},"correlationData":"shape-check"}]}`)
	matched, err := decodeDynSecResponse(body, "shape-check")
	if !matched || err != nil {
		t.Fatalf("matched=%v err=%v", matched, err)
	}
	matched, err = decodeDynSecResponse(body, "another-request")
	if matched || err != nil {
		t.Fatalf("unrelated response matched=%v err=%v", matched, err)
	}
}

func TestDecodeDynSecResponsePreservesSafeErrorCategory(t *testing.T) {
	body := []byte(`{"responses":[{"command":"getClient","error":"Client not found","correlationData":"lookup"}]}`)
	matched, err := decodeDynSecResponse(body, "lookup")
	if !matched || err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("matched=%v err=%v", matched, err)
	}
}

func TestPrincipalContractUsesOnlyExactTopics(t *testing.T) {
	username, role, publish, subscribe := principalContract("device", "abc-123")
	if username != "device:abc-123" || role != username || publish != "iot/abc-123/up" || subscribe != "iot/abc-123/down" {
		t.Fatalf("unexpected device contract: %q %q %q %q", username, role, publish, subscribe)
	}
	for _, value := range []string{publish, subscribe} {
		if strings.ContainsAny(value, "+#") {
			t.Fatalf("principal ACL contains wildcard: %q", value)
		}
	}
}

func TestClientHasRoleRequiresExactPrincipalAndRole(t *testing.T) {
	body := []byte(`{"responses":[{"data":{"client":{"username":"app:test","roles":[{"rolename":"app:test","priority":-1}]}}}]}`)
	if !clientHasRole(body, "app:test", "app:test") {
		t.Fatal("existing role not detected")
	}
	if clientHasRole(body, "app:other", "app:test") || clientHasRole(body, "app:test", "app:other") {
		t.Fatal("unrelated role accepted")
	}
}
