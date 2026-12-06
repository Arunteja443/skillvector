package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// Fault is a provider failure that can be switched on at run time to show
// and test how the service degrades. Faults are injected at the HTTP
// transport, so the real client code — classification, retries, fallback —
// handles them exactly as it would handle the real thing.
type Fault string

const (
	FaultNone      Fault = ""
	FaultDown      Fault = "down"
	FaultTimeout   Fault = "timeout"
	FaultRateLimit Fault = "rate_limit"
	FaultAuth      Fault = "auth"
	FaultServer    Fault = "server_error"
	FaultMalformed Fault = "malformed"
	FaultEmpty     Fault = "empty"
	FaultBadTool   Fault = "bad_tool"
)

// Faults lists the faults with a label for the UI.
var Faults = []struct {
	Fault Fault
	Label string
}{
	{FaultNone, "Off (real provider)"},
	{FaultDown, "Provider down (connection refused)"},
	{FaultTimeout, "Timeout"},
	{FaultRateLimit, "Rate limited (429)"},
	{FaultAuth, "Bad credentials (401)"},
	{FaultServer, "Server error (503)"},
	{FaultMalformed, "Malformed JSON"},
	{FaultEmpty, "Empty reply"},
	{FaultBadTool, "Invalid tool arguments"},
}

// Injector is an http.RoundTripper that fails requests according to the
// currently selected fault and otherwise passes them to Next.
type Injector struct {
	Next  http.RoundTripper
	fault atomic.Value // Fault
}

// Set selects the fault. It reports false for an unknown fault.
func (i *Injector) Set(f Fault) bool {
	for _, known := range Faults {
		if known.Fault == f {
			i.fault.Store(f)
			return true
		}
	}
	return false
}

// Current returns the selected fault.
func (i *Injector) Current() Fault {
	f, _ := i.fault.Load().(Fault)
	return f
}

// RoundTrip implements http.RoundTripper.
func (i *Injector) RoundTrip(req *http.Request) (*http.Response, error) {
	reply := func(status int, body string) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		return &http.Response{
			StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
			Header:  http.Header{"Content-Type": {"application/json"}, "Retry-After": {"1"}},
			Body:    io.NopCloser(strings.NewReader(body)),
			Request: req,
		}, nil
	}
	switch i.Current() {
	case FaultDown:
		return nil, errors.New("simulated: connection refused")
	case FaultTimeout:
		select { // a short stall stands in for a long one so the demo stays watchable
		case <-time.After(1500 * time.Millisecond):
		case <-req.Context().Done():
		}
		return nil, context.DeadlineExceeded
	case FaultRateLimit:
		return reply(http.StatusTooManyRequests, `{"error":"simulated rate limit"}`)
	case FaultAuth:
		return reply(http.StatusUnauthorized, `{"error":"simulated bad key"}`)
	case FaultServer:
		return reply(http.StatusServiceUnavailable, `{"error":"simulated outage"}`)
	case FaultMalformed:
		return reply(http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"Sure, here is`)
	case FaultEmpty:
		return reply(http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":""}}]}`)
	case FaultBadTool:
		return reply(http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"sim1","type":"function","function":{"name":"propose_plan_revision","arguments":"{\"reason\":\"simulated\",\"changes\":[{\"op\":\"remove_skill\",\"skill\":\"Quantum Basket Weaving\"},{\"op\":\"teleport\"}]}"}}]}}]}`)
	}
	next := i.Next
	if next == nil {
		next = http.DefaultTransport
	}
	return next.RoundTrip(req)
}
