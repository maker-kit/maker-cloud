package main

import (
	"strings"
	"testing"
	"time"
)

func TestRelayAuditLogsWhitelistedRequestWithoutParams(t *testing.T) {
	tracker := newRelayAuditTracker(time.Now)
	raw := []byte(`{
		"source":{"role":"client","id":"B"},
		"target":{"role":"device","id":"A"},
		"kind":"req","request_id":2,
		"payload":{"method":"device.job.download","params":{"file_url":"https://objects.invalid/file?secret=do-not-log"}}
	}`)
	audit, ok := tracker.parse(raw)
	if !ok {
		t.Fatal("expected whitelisted audit metadata")
	}
	line := audit.logLine("forwarded", "ok")
	for _, expected := range []string{`kind=req`, `request_id=2`, `source="client:B"`, `target="device:A"`, `method="device.job.download"`, `result=forwarded`, `code=ok`} {
		if !strings.Contains(line, expected) {
			t.Fatalf("audit line %q does not contain %q", line, expected)
		}
	}
	for _, forbidden := range []string{"objects.invalid", "secret", "do-not-log", "file_url", "params"} {
		if strings.Contains(line, forbidden) {
			t.Fatalf("audit line leaked %q: %s", forbidden, line)
		}
	}
}

func TestRelayAuditRejectsNonWhitelistedMethod(t *testing.T) {
	tracker := newRelayAuditTracker(time.Now)
	raw := []byte(`{
		"source":{"role":"client","id":"B"},
		"target":{"role":"device","id":"A"},
		"kind":"req","request_id":3,
		"payload":{"method":"device.private.dump","params":{"token":"secret"}}
	}`)
	if _, ok := tracker.parse(raw); ok {
		t.Fatal("non-whitelisted method was audited")
	}
}

func TestRelayAuditCorrelatesResponseWithoutReadingResult(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 39, 34, 0, time.UTC)
	tracker := newRelayAuditTracker(func() time.Time { return now })
	request := []byte(`{
		"source":{"role":"client","id":"B"},
		"target":{"role":"device","id":"A"},
		"kind":"req","request_id":2,
		"payload":{"method":"device.job.download","params":{}}
	}`)
	requestAudit, ok := tracker.parse(request)
	if !ok {
		t.Fatal("expected request audit metadata")
	}
	tracker.remember(requestAudit)
	raw := []byte(`{
		"source":{"role":"device","id":"A"},
		"target":{"role":"client","id":"B"},
		"kind":"resp","request_id":2,
		"payload":{"ok":true,"result":{"url":"https://objects.invalid/private"}}
	}`)
	audit, ok := tracker.parse(raw)
	if !ok {
		t.Fatal("expected response audit metadata")
	}
	line := audit.logLine("forwarded", "ok")
	if !strings.Contains(line, `request_id=2`) || !strings.Contains(line, `method="device.job.download"`) {
		t.Fatalf("response audit line = %q", line)
	}
	if strings.Contains(line, "objects.invalid") || strings.Contains(line, "private") {
		t.Fatalf("response audit leaked result: %s", line)
	}
}

func TestRelayAuditEscapesUntrustedIdentifiers(t *testing.T) {
	tracker := newRelayAuditTracker(time.Now)
	raw := []byte("{\"source\":{\"role\":\"client\",\"id\":\"B\\nforged\"},\"target\":{\"role\":\"device\",\"id\":\"A\"},\"kind\":\"event\",\"payload\":{\"method\":\"device.job.state\"}}")
	audit, ok := tracker.parse(raw)
	if !ok {
		t.Fatal("expected response audit metadata")
	}
	line := audit.logLine("denied", "invalid_argument")
	if strings.Contains(line, "B\nforged") || !strings.Contains(line, `B\nforged`) {
		t.Fatalf("identifier was not safely quoted: %q", line)
	}
}

func TestRelayAuditDoesNotLogUnmatchedResponse(t *testing.T) {
	tracker := newRelayAuditTracker(time.Now)
	raw := []byte(`{
		"source":{"role":"device","id":"A"},
		"target":{"role":"client","id":"B"},
		"kind":"resp","request_id":99,
		"payload":{"ok":true,"result":{"secret":"do-not-log"}}
	}`)
	if _, ok := tracker.parse(raw); ok {
		t.Fatal("unmatched response was audited")
	}
}
