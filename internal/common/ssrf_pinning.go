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
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
)

// PinTable binds validated (hostname, resolvedIP) pairs established by
// AssertURLSafe so the wrapped Transport's DialContext can dial the
// validated IP without resolving the hostname again — closing the
// DNS-rebinding TOCTOU window between AssertURLSafe and the TCP
// connect that strictSSRFTransport.RoundTrip hands the request to.
//
// Without the pin the wrapped *http.Transport runs LookupHost a second
// time inside DialContext, and a hostname whose ownership the caller
// controls (a BaseURL field on a user-configured model driver) can
// return a public IP for the validation lookup and a private IP for
// the dial, defeating the SSRF guard that the strict transport
// exists to enforce.
type PinTable struct {
	mu   sync.RWMutex
	pins map[string][]string
}

// NewPinTable returns an empty PinTable.
func NewPinTable() *PinTable {
	return &PinTable{pins: map[string][]string{}}
}

func normalizePinHostname(hostname string) string {
	if ascii, err := idna.Lookup.ToASCII(hostname); err == nil {
		return strings.ToLower(ascii)
	}
	return strings.ToLower(hostname)
}

// Pin records that hostname resolved to resolvedIP during the
// latest AssertURLSafe call. Later dials for the same hostname
// dial resolvedIP instead of re-resolving.
func (p *PinTable) Pin(hostname, resolvedIP string) {
	p.PinAll(hostname, []string{resolvedIP})
}

// PinAll records every address that passed validation for hostname, in
// resolution order. Later dials for the hostname try them in that order and
// never resolve the name again, so a hostname with several validated
// addresses keeps its fallback without reopening the DNS-rebinding window.
func (p *PinTable) PinAll(hostname string, resolvedIPs []string) {
	if hostname == "" {
		return
	}
	kept := make([]string, 0, len(resolvedIPs))
	for _, ip := range resolvedIPs {
		if ip != "" {
			kept = append(kept, ip)
		}
	}
	if len(kept) == 0 {
		return
	}
	p.mu.Lock()
	p.pins[normalizePinHostname(hostname)] = kept
	p.mu.Unlock()
}

// Lookup returns the pinned resolvedIP for hostname, if any.
// Hostnames use the same IDNA normalization as the HTTP transport.
func (p *PinTable) Lookup(hostname string) (string, bool) {
	ips := p.LookupAll(hostname)
	if len(ips) == 0 {
		return "", false
	}
	return ips[0], true
}

// LookupAll returns every pinned address for hostname in resolution order.
func (p *PinTable) LookupAll(hostname string) []string {
	if hostname == "" {
		return nil
	}
	p.mu.RLock()
	ips, ok := p.pins[normalizePinHostname(hostname)]
	p.mu.RUnlock()
	if !ok {
		return nil
	}
	out := make([]string, len(ips))
	copy(out, ips)
	return out
}

// WrapDialContext returns a DialContext that dials the pinned IP
// for any hostname that has a Pin entry, and delegates to inner
// for hosts that have not been pinned. inner is the transport's
// own DialContext (typically http.DefaultTransport's).
//
// The wrapper also falls back to inner when the requested addr
// already carries an IP literal — the SSRF guard validates
// hostnames, not literal IPs that the transport would dial
// directly without a lookup.
func (p *PinTable) WrapDialContext(inner func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if inner == nil {
		inner = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			return nil, splitErr
		}
		// No re-resolution for IP literals.
		if net.ParseIP(host) != nil {
			return inner(ctx, network, addr)
		}
		if ips := p.LookupAll(host); len(ips) > 0 {
			// Try the validated addresses under one shared budget: a hostname whose
			// first address refuses or stalls can still be served by the next one,
			// without a second lookup and without ever dialing an address that
			// failed validation.
			return dialValidatedAddresses(ctx, inner, network, ips, port)
		}
		return inner(ctx, network, addr)
	}
}

const (
	// strictDialBudget bounds every attempt for one connection, matching the
	// overall budget the standard dialer spends across resolved addresses.
	strictDialBudget = 30 * time.Second
	// strictFallbackDelay is how long the first address may stall before the
	// next validated address is started, matching the standard dialer's
	// dual-stack fallback delay.
	strictFallbackDelay = 300 * time.Millisecond
)

// dialValidatedAddresses connects to the first validated address that answers,
// spending one connection budget across all of them. The next address starts as
// soon as the current one fails, or after strictFallbackDelay if it has not
// answered yet, so a stalled address cannot consume the budget a healthy one
// needs. Every attempt is confined to the validated list.
func dialValidatedAddresses(ctx context.Context, inner func(context.Context, string, string) (net.Conn, error), network string, addresses []string, port string) (net.Conn, error) {
	if inner == nil {
		inner = (&net.Dialer{}).DialContext
	}
	deadline := time.Now().Add(strictDialBudget)
	if requestDeadline, ok := ctx.Deadline(); ok && requestDeadline.Before(deadline) {
		deadline = requestDeadline
	}
	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	// The race is decided once. Every attempt that loses it closes the connection
	// it opened, which is the ownership rule the standard dialer follows: a
	// connection this function does not hand back is not left to the garbage
	// collector. done is closed on return, and results is unbuffered, so a sender
	// either pairs with this loop or sees done and cleans up.
	done := make(chan struct{})
	defer close(done)

	type dialResult struct {
		conn net.Conn
		err  error
	}
	results := make(chan dialResult)

	started := make([]bool, len(addresses))
	start := func(index int) {
		started[index] = true
		address := addresses[index]
		go func() {
			conn, err := inner(dialCtx, network, net.JoinHostPort(address, port))
			if err == nil && conn == nil {
				err = errors.New("dialer returned no connection")
			}
			select {
			case <-done:
				if conn != nil {
					_ = conn.Close()
				}
			case results <- dialResult{conn: conn, err: err}:
			}
		}()
	}

	firstUnstarted := func() int {
		for i := range addresses {
			if !started[i] {
				return i
			}
		}
		return -1
	}
	// The standard dialer gives the other address family a chance after the
	// fallback delay rather than walking the list in order, so several stalled
	// addresses of one family cannot hold up a healthy address in the other.
	alternateFamily := func() int {
		if len(addresses) == 0 {
			return -1
		}
		preferredIsIPv4 := isIPv4Address(addresses[0])
		for i := range addresses {
			if !started[i] && isIPv4Address(addresses[i]) != preferredIsIPv4 {
				return i
			}
		}
		return -1
	}

	// Happy-eyeballs ordering: one address from each family starts immediately, so
	// a stalled preferred family cannot hold back the other, and the remaining
	// addresses are staggered after that.
	start(0)
	pending := 1
	if index := alternateFamily(); index >= 0 {
		start(index)
		pending++
	}
	var lastErr error
	fallback := time.NewTimer(strictFallbackDelay)
	defer fallback.Stop()
	for pending > 0 {
		select {
		case result := <-results:
			pending--
			if result.err == nil {
				return result.conn, nil
			}
			lastErr = result.err
			if index := firstUnstarted(); index >= 0 {
				start(index)
				pending++
			}
		case <-fallback.C:
			index := alternateFamily()
			if index < 0 {
				index = firstUnstarted()
			}
			if index >= 0 {
				start(index)
				pending++
			}
			fallback.Reset(strictFallbackDelay)
		case <-dialCtx.Done():
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, dialCtx.Err()
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("no validated address could be dialed")
}

// isIPv4Address reports whether a validated address is IPv4, so the fallback can
// offer the other address family the way the standard dialer does.
func isIPv4Address(address string) bool {
	ip := net.ParseIP(address)
	return ip != nil && ip.To4() != nil
}
