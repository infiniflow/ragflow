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
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// The dial hook is the one place where the checked address and the dialed
// address are the same by construction, so it refuses a non-public address on
// its own, whatever the request-level check decided.
func TestSSRFDialControlRefusesANonPublicAddress(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "")
	if err := ssrfDialControl("tcp", "127.0.0.1:80", nil); err == nil {
		t.Fatal("want the dial hook to refuse a loopback address")
	} else if !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("err = %v, want the non-public address refusal", err)
	}
	if err := ssrfDialControl("tcp", "[::1]:80", nil); err == nil {
		t.Fatal("want the dial hook to refuse an IPv6 loopback address")
	}
	if err := ssrfDialControl("tcp", "8.8.8.8:443", nil); err != nil {
		t.Fatalf("public address refused: %v", err)
	}
	if err := ssrfDialControl("tcp", "not-an-ip:443", nil); err == nil {
		t.Fatal("want an error when the dial address is not an IP")
	}
}

// A deployment that opted into private hosts keeps working: the hook allows
// what the request-level check already allowed.
func TestSSRFDialControlAllowsAPrivateAddressWithTheOptIn(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1")
	if err := ssrfDialControl("tcp", "127.0.0.1:80", nil); err != nil {
		t.Fatalf("private address refused with the opt-in enabled: %v", err)
	}
}

func usePublicDNSAnswer(t *testing.T) {
	t.Helper()
	previous := AssertURLSafeWithContext
	AssertURLSafeWithContext = func(_ context.Context, rawURL string) (string, string, error) {
		return assertURLSafe(rawURL, func(string) ([]string, error) { return []string{"8.8.8.8"}, nil })
	}
	t.Cleanup(func() { AssertURLSafeWithContext = previous })
}

func TestSSRFTransportPassesRequestContextToDNS(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	previous := AssertURLSafeWithContext
	AssertURLSafeWithContext = func(got context.Context, rawURL string) (string, string, error) {
		cancel()
		if got != ctx || rawURL != req.URL.String() {
			t.Fatal("guard did not receive request context and URL")
		}
		return "", "", got.Err()
	}
	t.Cleanup(func() { AssertURLSafeWithContext = previous })
	if _, err := (&strictSSRFTransport{}).RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("RoundTrip error = %v, want cancellation", err)
	}
}

// The request-level check can approve a public address while the connection is
// made to a private one; that is the rebinding window. The hook stops the
// connection at connect time, before any byte of the request is sent.
func TestSSRFClientRefusesAConnectionToAnAddressValidationDidNotSee(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "")
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached = true
	}))
	defer server.Close()

	// The guard's resolver reports a public address, the dialer reaches the
	// loopback server the test started: the two disagree exactly as they do
	// when a name is rebound between the check and the connect.
	usePublicDNSAnswer(t)

	response, err := GetSSRFHTTPClient().Get(server.URL)
	if err == nil {
		response.Body.Close()
		t.Fatal("want the request to fail when the connection goes to an address validation did not see")
	}
	if !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("err = %v, want the dial-time refusal", err)
	}
	if reached {
		t.Fatal("the request reached the server although the dial should have been refused")
	}
}

// firstDialFamily reports the loopback family the standard dialer tries first
// for a name, so the server can be put on the other one and the first attempt
// is refused whatever order the resolver returns.
func firstDialFamily(t *testing.T) string {
	t.Helper()
	var first string
	probe := &net.Dialer{Timeout: 2 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		if first == "" {
			first = address
		}
		return nil
	}}
	// Port 1 is closed, so the probe fails; only the order of its attempts matters.
	if conn, err := probe.Dial("tcp", "localhost:1"); err == nil {
		conn.Close()
	}
	if first == "" {
		t.Skip("the dialer reported no attempt for localhost")
	}
	host, _, err := net.SplitHostPort(first)
	if err != nil {
		t.Skipf("cannot read the probed address %q: %v", first, err)
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		return "tcp4"
	}
	return "tcp6"
}

// listenOnTheOtherFamily starts a server on the loopback family the dialer does
// not try first, so reaching it proves the dialer moved on from an address it
// could not use. Independent of which family the resolver returns first.
func listenOnTheOtherFamily(t *testing.T, handler http.Handler) (*httptest.Server, string) {
	t.Helper()
	network, host := "tcp6", "[::1]"
	if firstDialFamily(t) == "tcp6" {
		network, host = "tcp4", "127.0.0.1"
	}
	listener, err := net.Listen(network, host+":0")
	if err != nil {
		t.Skipf("cannot listen on %s %s: %v", network, host, err)
	}
	// The name has to have an address in the family the listener is on, or the
	// dial can never reach it and the test would fail for the wrong reason.
	addrs, lookupErr := net.LookupHost("localhost")
	if lookupErr != nil {
		t.Skipf("cannot resolve localhost: %v", lookupErr)
	}
	wantIPv4 := network == "tcp4"
	found := false
	for _, addr := range addrs {
		if ip := net.ParseIP(addr); ip != nil && (ip.To4() != nil) == wantIPv4 {
			found = true
			break
		}
	}
	if !found {
		t.Skipf("localhost resolves to %v, with no address on the listener family %s", addrs, network)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	server.Start()
	t.Cleanup(server.Close)
	return server, strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

// noContentOnTheOtherFamily starts the shared no-content server on the family
// the resolver does not return first and returns its port. Both dial tests need
// the same setup and the same SSRF opt-in.
func noContentOnTheOtherFamily(t *testing.T) string {
	t.Helper()
	t.Setenv(EnvAllowAnyHost, "1")
	_, port := listenOnTheOtherFamily(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	return port
}

// The standard dialer walks the addresses a name resolves to. The listener
// sits on the family the resolver does not return first, so reaching it means
// the dialer moved on from an address it could not use; the hook is the
// production one, wrapped only to record what it was asked about.
func TestSSRFDialerFallsBackToTheNextAddress(t *testing.T) {
	port := noContentOnTheOtherFamily(t)

	// net.Dialer runs Control from the goroutines racing the addresses, so the
	// recorder is guarded.
	var mu sync.Mutex
	var attempted []string
	dialer := &net.Dialer{Control: func(network, address string, raw syscall.RawConn) error {
		mu.Lock()
		attempted = append(attempted, address)
		mu.Unlock()
		return ssrfDialControl(network, address, raw)
	}}
	conn, err := dialer.Dial("tcp", "localhost:"+port)
	// A losing attempt can still be appending when Dial returns, so the reads
	// below work from a snapshot taken under the same lock.
	mu.Lock()
	snapshot := append([]string(nil), attempted...)
	mu.Unlock()
	if err != nil {
		t.Fatalf("dial localhost:%s: %v (attempted %v)", port, err, snapshot)
	}
	conn.Close()
	if len(snapshot) < 2 {
		t.Fatalf("attempted %v, want the dialer to try more than one address before connecting", snapshot)
	}
	if !strings.Contains(snapshot[0], ":") || !strings.HasSuffix(snapshot[len(snapshot)-1], ":"+port) {
		t.Fatalf("attempted %v, want the last attempt to be the listening address", snapshot)
	}
}

// The client built by newSSRFHTTPClient goes through the same dialer, so a name
// with several addresses still connects once the first one is unusable.
func TestSSRFClientReachesANameWithSeveralAddresses(t *testing.T) {
	port := noContentOnTheOtherFamily(t)

	response, err := newSSRFHTTPClient().Get("http://localhost:" + port + "/")
	if err != nil {
		t.Fatalf("multi-address dial failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
	}
}

// The hook runs for TLS connections too: the request-level check is satisfied
// by a public answer while the socket reaches loopback, and the connection is
// refused before the handshake.
func TestSSRFClientValidatesTheAddressOfATLSConnection(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "")
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	usePublicDNSAnswer(t)

	if _, err := newSSRFHTTPClient().Get(server.URL); err == nil {
		t.Fatal("want the TLS connection to a loopback address to be refused")
	} else if !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("err = %v, want the dial-time refusal", err)
	}
}

// Clearing the proxy is what makes the hook see the address the request ends
// up at, but it must not happen silently: the transport has no proxy, and the
// variable that was ignored is named for the warning.
func TestSSRFTransportIgnoresTheEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("http_proxy", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")

	if got := ssrfProxyVariable(); got != "HTTP_PROXY" {
		t.Fatalf("ssrfProxyVariable() = %q, want HTTP_PROXY", got)
	}
	transport := newSSRFTransport()
	if transport.Proxy != nil {
		t.Fatal("want the SSRF transport to carry no proxy, so the dialed address is the one validated")
	}
	if transport.DialContext == nil {
		t.Fatal("want the SSRF transport to dial through the checked dialer")
	}
}

// With no proxy configured there is nothing to warn about.
func TestSSRFProxyVariableIsEmptyWithoutAProxy(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		t.Setenv(name, "")
	}
	if got := ssrfProxyVariable(); got != "" {
		t.Fatalf("ssrfProxyVariable() = %q, want empty", got)
	}
}

// The warning has to reach the logger the service actually uses: zap.L() is
// never wired by InitLogger, so a message sent there is lost.
func TestSSRFProxyBypassWarningReachesTheServiceLogger(t *testing.T) {
	var buf strings.Builder
	encoder := zapcore.NewJSONEncoder(zapcore.EncoderConfig{MessageKey: "msg", LevelKey: "level", EncodeLevel: zapcore.LowercaseLevelEncoder})
	logger := zap.New(zapcore.NewCore(encoder, zapcore.AddSync(&buf), zapcore.DebugLevel))

	previous := Logger
	Logger = logger
	t.Cleanup(func() { Logger = previous })

	logSSRFProxyBypass("HTTPS_PROXY")

	got := buf.String()
	if !strings.Contains(got, "the configured proxy is not used") {
		t.Fatalf("logged %q, want the proxy-bypass warning", got)
	}
	if !strings.Contains(got, "HTTPS_PROXY") {
		t.Fatalf("logged %q, want the ignored variable named", got)
	}
}
