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
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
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
	lookup := LookupHost
	LookupHost = func(string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	t.Cleanup(func() { LookupHost = lookup })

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

// The standard dialer still walks the addresses a name resolves to: the server
// listens on IPv4 loopback only, and localhost resolves to ::1 first.
func TestSSRFClientKeepsMultiAddressDialing(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	port := strings.TrimPrefix(server.URL, "http://127.0.0.1:")
	response, err := GetSSRFHTTPClient().Get("http://localhost:" + port + "/")
	if err != nil {
		t.Fatalf("multi-address dial failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
	}
}

// The standard dialer walks the addresses a name resolves to. localhost
// resolves to ::1 first here while the listener is IPv4 only, so reaching it
// means the dialer moved on from the first address; the hook is the production
// one, wrapped only to record what it was asked about.
func TestSSRFDialerFallsBackToTheNextAddress(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	port := strings.TrimPrefix(server.URL, "http://127.0.0.1:")

	var attempted []string
	dialer := &net.Dialer{Control: func(network, address string, raw syscall.RawConn) error {
		attempted = append(attempted, address)
		return ssrfDialControl(network, address, raw)
	}}
	conn, err := dialer.Dial("tcp", "localhost:"+port)
	if err != nil {
		t.Fatalf("dial localhost:%s: %v (attempted %v)", port, err, attempted)
	}
	conn.Close()
	if len(attempted) < 2 {
		t.Fatalf("attempted %v, want the dialer to try more than one address before connecting", attempted)
	}
}
