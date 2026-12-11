//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package common

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// stubLookupHost replaces common.LookupHost with f and restores it
// when the test ends. f receives the running call count (1-based),
// letting tests simulate "first lookup returns X, subsequent
// lookups return Y" rebinding attacks.
func stubLookupHost(t *testing.T, f func(host string, call int64) ([]string, error)) {
	t.Helper()
	var calls atomic.Int64
	orig := LookupHost
	LookupHost = func(host string) ([]string, error) {
		return f(host, calls.Add(1))
	}
	t.Cleanup(func() { LookupHost = orig })
}

// recordingAddrDialer captures every (network, addr) it is asked to
// dial. The test inspects the captured addr to assert the pin (or
// the rebinding fall-through) was honored.
type recordingAddrDialer struct {
	addrs []string
}

func (r *recordingAddrDialer) DialContext(_ context.Context, _ string, addr string) (net.Conn, error) {
	r.addrs = append(r.addrs, addr)
	return nil, errors.New("recording dialer does not connect")
}

// lookupHostDialer returns a DialContext that resolves the host
// through common.LookupHost — the same indirection AssertURLSafe
// uses. Tests use this to drive the rebinding stub for both the
// validation lookup and the transport's own dial.
func lookupHostDialer() func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := LookupHost(host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, &net.DNSError{Err: "no such host", Name: host}
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0], port))
	}
}

// TestStrictSSRFTransportDialsValidatedIP verifies the fix for the
// DNS-rebinding TOCTOU in strictSSRFTransport. The first LookupHost
// call (from AssertURLSafe inside RoundTrip) returns a public IP;
// the rebind target is a loopback IP. The transport must dial the
// validated IP — without the pin it would re-resolve inside its own
// DialContext and dial the rebound loopback.
func TestStrictSSRFTransportDialsValidatedIP(t *testing.T) {
	const validated = "93.184.216.34"
	const rebound = "127.0.0.1"

	stubLookupHost(t, func(_ string, call int64) ([]string, error) {
		// First call = AssertURLSafe = public IP.
		// Every later call = rebinding dialer = loopback.
		if call == 1 {
			return []string{validated}, nil
		}
		return []string{rebound}, nil
	})

	pinTable := NewPinTable()
	rec := &recordingAddrDialer{}

	transport := &http.Transport{
		DialContext: pinTable.WrapDialContext(rec.DialContext),
	}
	rt := &strictSSRFTransport{base: transport, pins: pinTable}

	req, err := http.NewRequest(http.MethodGet, "http://rebinding.example/", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if _, err := rt.RoundTrip(req); err == nil {
		t.Fatal("expected recording dialer error")
	}

	if got := len(rec.addrs); got != 1 {
		t.Fatalf("dialer invoked %d times, want 1 (pin must be honored, no re-resolve)", got)
	}
	if want := validated + ":80"; rec.addrs[0] != want {
		t.Fatalf("dialer saw %s; want %s (rebound to loopback instead of validated IP)", rec.addrs[0], want)
	}

	stored, ok := pinTable.Lookup("rebinding.example")
	if !ok || stored != validated {
		t.Fatalf("pin table missing entry for rebinding.example: ip=%q ok=%v", stored, ok)
	}
}

// TestStrictSSRFTransportRejectsPrivateRebind ensures the validation
// step still rejects an entirely-private rebind answer — pinning
// only closes the second-lookup gap; AssertURLSafe must still reject
// the initial validation lookup if its answer is private.
func TestStrictSSRFTransportRejectsPrivateRebind(t *testing.T) {
	stubLookupHost(t, func(_ string, _ int64) ([]string, error) {
		return []string{"127.0.0.1"}, nil
	})

	pinTable := NewPinTable()
	transport := &http.Transport{
		DialContext: pinTable.WrapDialContext((&recordingAddrDialer{}).DialContext),
	}
	rt := &strictSSRFTransport{base: transport, pins: pinTable}

	req, err := http.NewRequest(http.MethodGet, "http://private.example.com/", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if _, err := rt.RoundTrip(req); err == nil {
		t.Fatal("expected AssertURLSafe to reject private rebind, got no error")
	}
	if _, ok := pinTable.Lookup("private.example.com"); ok {
		t.Fatal("rejected requests must not populate the pin table")
	}
}

// TestDriverHTTPClientStrictPinsReboundHost is the end-to-end version
// of the rebinding regression. The configured BaseURL is
// "rebinding.example", and its hostname:
//
//  1. Resolves to a public IP for the first call (from
//     AssertURLSafe). Validation passes.
//  2. Resolves to a loopback IP for the second call (from the
//     transport's own DialContext, which lookupHostDialer wires
//     through common.LookupHost — the same indirection the test
//     stub is overriding).
//
// The first lookup's IP has no listener; the second's loopback IP has
// an httptest server. Pre-fix, the transport's DialContext re-resolves
// and reaches the listener. Post-fix, the pin forces the dialer to
// target the validated public IP and the connection is refused.
func TestDriverHTTPClientStrictPinsReboundHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	port := strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)

	const reboundHost = "rebinding.example"
	stubLookupHost(t, func(host string, call int64) ([]string, error) {
		if host != reboundHost {
			return nil, &net.DNSError{Err: "no such host", Name: host}
		}
		// First call (from AssertURLSafe) returns the public IP.
		// Every later call (from the transport's DialContext)
		// returns the loopback IP that has the httptest listener.
		if call == 1 {
			return []string{"93.184.216.34"}, nil
		}
		return []string{"127.0.0.1"}, nil
	})

	pinTable := NewPinTable()
	transport := &http.Transport{
		DialContext: pinTable.WrapDialContext(lookupHostDialer()),
	}
	client := &http.Client{Transport: &strictSSRFTransport{base: transport, pins: pinTable}}

	resp, err := client.Get("http://" + reboundHost + ":" + port + "/")
	if err == nil {
		resp.Body.Close()
		t.Fatalf("rebinding request unexpectedly succeeded (status=%d) — strictSSRFTransport is not pinning the validated IP", resp.StatusCode)
	}
}

func TestPinTableNormalizesIDNA(t *testing.T) {
	for _, names := range [][2]string{
		{"bücher.example", "xn--bcher-kva.example"},
		{"xn--bcher-kva.example", "bücher.example"},
		{"BÜCHER.example", "xn--bcher-kva.example"},
		{"EXAMPLE.COM", "example.com"},
	} {
		pins := NewPinTable()
		pins.Pin(names[0], "93.184.216.34")
		if got, ok := pins.Lookup(names[1]); !ok || got != "93.184.216.34" {
			t.Errorf("pin %q lookup %q: ip=%q ok=%v", names[0], names[1], got, ok)
		}
	}
}

func TestStrictSSRFTransportPinsUnicodeHost(t *testing.T) {
	stubLookupHost(t, func(_ string, _ int64) ([]string, error) {
		return []string{"93.184.216.34"}, nil
	})
	pins := NewPinTable()
	rec := &recordingAddrDialer{}
	transport := &http.Transport{DialContext: pins.WrapDialContext(rec.DialContext)}
	defer transport.CloseIdleConnections()
	rt := &strictSSRFTransport{base: transport, pins: pins}
	req, _ := http.NewRequest(http.MethodGet, "http://bücher.example/", nil)
	_, _ = rt.RoundTrip(req)
	if len(rec.addrs) != 1 || rec.addrs[0] != "93.184.216.34:80" {
		t.Fatalf("Unicode host dialed %v, want validated IP", rec.addrs)
	}
}

func TestGetSSRFHTTPClientDoesNotUseProxy(t *testing.T) {
	originalDefault := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalDefault })
	stubLookupHost(t, func(_ string, _ int64) ([]string, error) {
		return []string{"93.184.216.34"}, nil
	})
	rec := &recordingAddrDialer{}
	http.DefaultTransport = &http.Transport{
		Proxy:       func(_ *http.Request) (*url.URL, error) { return url.Parse("http://proxy.example:8080") },
		DialContext: rec.DialContext,
	}
	client := newSSRFHTTPClient()
	t.Cleanup(client.CloseIdleConnections)
	req, _ := http.NewRequest(http.MethodGet, "http://validated.example/", nil)
	_, _ = client.Do(req)
	if len(rec.addrs) != 1 || rec.addrs[0] != "93.184.216.34:80" {
		t.Fatalf("strict SSRF client dialed %v, want validated origin without a proxy", rec.addrs)
	}
}

// TestStrictSSRFTransportFallsBackToNextValidatedAddress pins the fallback
// requirement: when a hostname resolves to several addresses that all pass
// validation, a refused connection to the first must fall through to the next
// validated address, and the hostname must not be resolved a second time.
//
// ALLOW_ANY_HOST is set so the two addresses can be loopback: the first has no
// listener and refuses, the second is the httptest server.
func TestStrictSSRFTransportFallsBackToNextValidatedAddress(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	port := strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)

	const host = "multi-address.example"
	var lookups atomic.Int64
	stubLookupHost(t, func(h string, _ int64) ([]string, error) {
		lookups.Add(1)
		if h != host {
			return nil, &net.DNSError{Err: "no such host", Name: h}
		}
		// 127.0.0.2 has no listener; 127.0.0.1 is the test server.
		return []string{"127.0.0.2", "127.0.0.1"}, nil
	})

	var attemptsMu sync.Mutex
	var attempts []string
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		attemptsMu.Lock()
		attempts = append(attempts, addr)
		attemptsMu.Unlock()
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, addr)
	}

	pins := NewPinTable()
	transport := &http.Transport{DialContext: pins.WrapDialContext(dial)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: &strictSSRFTransport{base: transport, pins: pins}}

	resp, err := client.Get("http://" + host + ":" + port + "/")
	if err != nil {
		t.Fatalf("request failed although a second validated address could serve it: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
	want := []string{"127.0.0.2:" + port, "127.0.0.1:" + port}
	attemptsMu.Lock()
	gotAttempts := append([]string(nil), attempts...)
	attemptsMu.Unlock()
	if len(gotAttempts) != len(want) || gotAttempts[0] != want[0] || gotAttempts[1] != want[1] {
		t.Fatalf("dial attempts = %v, want %v", gotAttempts, want)
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("hostname lookups = %d, want exactly 1 (validation only, no re-resolution)", got)
	}
}

// TestStrictSSRFClientKeepsOneBudgetAcrossAStalledAddress covers the case where
// the first validated address accepts the connection attempt but never answers.
// The strict client built by newSSRFHTTPClient must still serve the request from
// the next validated address inside one connection budget: the stalled attempt
// may not consume the budget the healthy address needs. Before the shared
// budget and the fallback delay, the serial dial spent the whole request
// deadline on the stalled address and the request failed.
func TestStrictSSRFClientKeepsOneBudgetAcrossAStalledAddress(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	port := strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)

	const host = "stalled-primary.example"
	var lookups atomic.Int64
	stubLookupHost(t, func(h string, _ int64) ([]string, error) {
		lookups.Add(1)
		if h != host {
			return nil, &net.DNSError{Err: "no such host", Name: h}
		}
		// 127.0.0.2 is the stalled address, 127.0.0.1 serves the request.
		return []string{"127.0.0.2", "127.0.0.1"}, nil
	})

	var stalled atomic.Int64
	innerDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "127.0.0.2:") {
			stalled.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	// The factory clones http.DefaultTransport, so installing a clone with the
	// stubbed dialer exercises newSSRFHTTPClient itself rather than a hand-built
	// transport.
	originalTransport := http.DefaultTransport
	baseTransport := originalTransport.(*http.Transport).Clone()
	baseTransport.DialContext = innerDial
	http.DefaultTransport = baseTransport
	defer func() {
		http.DefaultTransport = originalTransport
		baseTransport.CloseIdleConnections()
	}()

	client := newSSRFHTTPClient()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+":"+port+"/", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed although a second validated address could serve it: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("request took %s; the stalled address consumed the shared connection budget", elapsed)
	}
	if stalled.Load() == 0 {
		t.Fatal("the stalled address was never attempted")
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("hostname lookups = %d, want exactly 1 (validation only, no re-resolution)", got)
	}
}

// trackedDialConn records whether it was closed, so a test can assert that a
// connection losing the dial race is closed rather than leaked.
type trackedDialConn struct {
	net.Conn
	closed atomic.Bool
}

func (c *trackedDialConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// TestDialValidatedAddressesClosesTheLoserOfTheRace pins the ownership rule: a
// dial that connects after the race is decided must close its connection
// instead of leaving it open. The fixture keeps the first attempt in flight past
// the fallback delay, lets the second one win, then completes the first.
func TestDialValidatedAddressesClosesTheLoserOfTheRace(t *testing.T) {
	var mu sync.Mutex
	conns := map[string]*trackedDialConn{}
	inner := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if host == "127.0.0.1" {
			// Started first, answers after the race has been decided.
			time.Sleep(500 * time.Millisecond)
		}
		client, server := net.Pipe()
		_ = server.Close()
		conn := &trackedDialConn{Conn: client}
		mu.Lock()
		conns[host] = conn
		mu.Unlock()
		return conn, nil
	}

	conn, err := dialValidatedAddresses(context.Background(), inner, "tcp", []string{"127.0.0.1", "127.0.0.2"}, "443")
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	if conn == nil {
		t.Fatal("dial returned no connection")
	}
	defer conn.Close()

	mu.Lock()
	winner := conns["127.0.0.2"]
	mu.Unlock()
	if winner == nil || net.Conn(winner) != conn {
		t.Fatalf("the returned connection is not the second address's connection")
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		loser := conns["127.0.0.1"]
		mu.Unlock()
		if loser != nil && loser.closed.Load() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the connection that lost the dial race was never closed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestDialValidatedAddressesStartsOneAddressPerFamily pins the happy-eyeballs
// ordering: the first round starts one address from each family, so a stalled
// IPv6 set cannot delay a healthy IPv4 address by one fallback delay per
// preceding address.
func TestDialValidatedAddressesStartsOneAddressPerFamily(t *testing.T) {
	var mu sync.Mutex
	var order []string
	release := make(chan struct{})
	inner := func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		order = append(order, addr)
		mu.Unlock()
		if strings.HasPrefix(addr, "[2001:db8::") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		<-release
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}

	type result struct {
		conn net.Conn
		err  error
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan result, 1)
	go func() {
		conn, err := dialValidatedAddresses(ctx, inner, "tcp",
			[]string{"2001:db8::1", "2001:db8::2", "2001:db8::3", "127.0.0.1"}, "443")
		done <- result{conn, err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(order)
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d addresses were started", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)

	res := <-done
	if res.err != nil {
		t.Fatalf("dial failed although a healthy IPv4 address was in the list: %v", res.err)
	}
	_ = res.conn.Close()

	mu.Lock()
	first := append([]string(nil), order[:2]...)
	mu.Unlock()
	started := false
	for _, addr := range first {
		if strings.HasPrefix(addr, "127.0.0.1:") {
			started = true
		}
	}
	if !started {
		t.Fatalf("first started addresses = %v, want the IPv4 address among them", first)
	}
}
