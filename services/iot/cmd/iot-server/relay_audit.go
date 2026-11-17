package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/frame"
)

var relayAuditMethods = map[string]struct{}{
	"device.device.get_status":     {},
	"device.device.home":           {},
	"device.job.cancel":            {},
	"device.job.download":          {},
	"device.job.download_progress": {},
	"device.job.failed":            {},
	"device.job.finished":          {},
	"device.job.load":              {},
	"device.job.progress":          {},
	"device.job.start":             {},
	"device.job.started":           {},
	"device.job.state":             {},
}

type relayAudit struct {
	kind           frame.Kind
	requestID      string
	source         frame.Addr
	target         frame.Addr
	method         string
	correlationKey *relayAuditKey
}

type relayAuditKey struct {
	appID     string
	deviceID  string
	requestID uint64
}

type relayAuditRequest struct {
	method string
	at     time.Time
}

type relayAuditTracker struct {
	mu       sync.Mutex
	now      func() time.Time
	requests map[relayAuditKey]relayAuditRequest
}

const (
	relayAuditMaxRequests = 512
	relayAuditRetention   = 5 * time.Minute
)

func newRelayAuditTracker(now func() time.Time) *relayAuditTracker {
	return &relayAuditTracker{now: now, requests: make(map[relayAuditKey]relayAuditRequest)}
}

// parse reads only the frame header and a whitelisted payload method. Params,
// results, signed URLs, and arbitrary business payloads stay opaque.
func (t *relayAuditTracker) parse(raw []byte) (relayAudit, bool) {
	value, err := frame.Decode(raw)
	if err != nil {
		return relayAudit{}, false
	}
	audit := relayAudit{
		kind: value.Kind, requestID: "-", source: value.Source,
		target: value.Target, method: "-",
	}
	if value.RequestId != nil {
		audit.requestID = strconv.FormatUint(*value.RequestId, 10)
	}
	if value.Kind == frame.KindResp {
		if value.RequestId == nil || value.Source.Role != frame.RoleDevice || value.Target.Role != frame.RoleClient {
			return relayAudit{}, false
		}
		key := relayAuditKey{appID: value.Target.Id, deviceID: value.Source.Id, requestID: *value.RequestId}
		method, ok := t.take(key)
		if !ok {
			return relayAudit{}, false
		}
		audit.method = method
		return audit, true
	}
	if value.Kind != frame.KindReq && value.Kind != frame.KindEvent {
		return relayAudit{}, false
	}
	var payload struct {
		Method string `json:"method"`
	}
	if json.Unmarshal(value.Payload, &payload) != nil {
		return relayAudit{}, false
	}
	if _, ok := relayAuditMethods[payload.Method]; !ok {
		return relayAudit{}, false
	}
	audit.method = payload.Method
	if value.Kind == frame.KindReq && value.RequestId != nil && value.Source.Role == frame.RoleClient && value.Target.Role == frame.RoleDevice {
		key := relayAuditKey{appID: value.Source.Id, deviceID: value.Target.Id, requestID: *value.RequestId}
		audit.correlationKey = &key
	}
	return audit, true
}

func (t *relayAuditTracker) remember(audit relayAudit) {
	if audit.correlationKey == nil {
		return
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, request := range t.requests {
		if now.Sub(request.at) > relayAuditRetention {
			delete(t.requests, key)
		}
	}
	if len(t.requests) >= relayAuditMaxRequests {
		return
	}
	t.requests[*audit.correlationKey] = relayAuditRequest{method: audit.method, at: now}
}

func (t *relayAuditTracker) take(key relayAuditKey) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	request, ok := t.requests[key]
	if !ok {
		return "", false
	}
	delete(t.requests, key)
	if t.now().Sub(request.at) > relayAuditRetention {
		return "", false
	}
	return request.method, true
}

func (a relayAudit) logLine(result, code string) string {
	return fmt.Sprintf(
		"kind=%s request_id=%s source=%q target=%q method=%q result=%s code=%s",
		a.kind, a.requestID,
		string(a.source.Role)+":"+a.source.Id,
		string(a.target.Role)+":"+a.target.Id,
		a.method, result, code,
	)
}
