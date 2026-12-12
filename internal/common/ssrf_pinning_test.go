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
	"testing"
)

func TestPinnedAddressesFromContextMissReturnsFalse(t *testing.T) {
	if pinned, ok := pinnedAddressesFromContext(context.Background()); ok {
		t.Fatalf("expected miss, got %v", pinned.addresses)
	}
}

func TestPinnedAddressesFromContextRejectsEmptyList(t *testing.T) {
	ctx := withPinnedAddresses(context.Background(), "real.example", nil)
	if pinned, ok := pinnedAddressesFromContext(ctx); ok {
		t.Fatalf("a request with no validated addresses must not count as pinned, got %v", pinned.addresses)
	}
}

func TestPinnedAddressesDropEmptyEntries(t *testing.T) {
	ctx := withPinnedAddresses(context.Background(), "real.example", []string{"", "93.184.216.34", ""})
	pinned, ok := pinnedAddressesFromContext(ctx)
	if !ok {
		t.Fatal("expected pinned addresses")
	}
	if len(pinned.addresses) != 1 || pinned.addresses[0] != "93.184.216.34" {
		t.Fatalf("pinned addresses = %v, want [93.184.216.34]", pinned.addresses)
	}
}

func TestPinnedDialContextDialsValidatedAddress(t *testing.T) {
	rec := &recordingAddrDialer{}
	dial := newPinnedDialContext(rec.DialContext)
	ctx := withPinnedAddresses(context.Background(), "rebinding.example", []string{"93.184.216.34"})
	if _, err := dial(ctx, "tcp", "rebinding.example:80"); err == nil {
		t.Fatal("expected recording dialer to return its sentinel error")
	}
	if len(rec.addrs) != 1 || rec.addrs[0] != "93.184.216.34:80" {
		t.Fatalf("dialer saw %v; want [93.184.216.34:80] (the validated IP, not the rebinding hostname)", rec.addrs)
	}
}

// TestPinnedDialContextRejectsMissingPin pins the refusal that keeps the guard
// honest: a dial that carries no validated addresses must fail instead of
// resolving the hostname again, which is the DNS-rebinding window itself.
func TestPinnedDialContextRejectsMissingPin(t *testing.T) {
	rec := &recordingAddrDialer{}
	dial := newPinnedDialContext(rec.DialContext)
	if _, err := dial(context.Background(), "tcp", "unpinned.example:80"); err == nil {
		t.Fatal("a dial without validated addresses must be refused")
	}
	if len(rec.addrs) != 0 {
		t.Fatalf("dialer ran for an unpinned host: %v", rec.addrs)
	}
}

// TestPinnedDialContextRejectsMismatchedPin covers the other refusal: addresses
// validated for one hostname must never be spent on a different hostname.
func TestPinnedDialContextRejectsMismatchedPin(t *testing.T) {
	rec := &recordingAddrDialer{}
	dial := newPinnedDialContext(rec.DialContext)
	ctx := withPinnedAddresses(context.Background(), "validated.example", []string{"93.184.216.34"})
	if _, err := dial(ctx, "tcp", "other.example:80"); err == nil {
		t.Fatal("a dial for a hostname that was not validated must be refused")
	}
	if len(rec.addrs) != 0 {
		t.Fatalf("dialer ran with another hostname's addresses: %v", rec.addrs)
	}
}

func TestPinnedDialContextRejectsInvalidAddr(t *testing.T) {
	rec := &recordingAddrDialer{}
	dial := newPinnedDialContext(rec.DialContext)
	ctx := withPinnedAddresses(context.Background(), "real.example", []string{"93.184.216.34"})
	if _, err := dial(ctx, "tcp", "no-port"); err == nil {
		t.Fatal("expected split-host-port to fail")
	}
	if len(rec.addrs) != 0 {
		t.Fatalf("dialer must not run for malformed addr, got %v", rec.addrs)
	}
}
