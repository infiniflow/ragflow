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
	"fmt"
	"net"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

// Pinned addresses travel in the request's dial context rather than in a table
// held by the client. AssertURLSafeAddresses resolves a hostname once; the
// strict transport puts that result on the request it validated, and the dial
// that serves the request reads it back. Go carries request context values
// through to the dial, so the shared transport and its connection pool are
// reused unchanged and the client keeps no per-hostname state between requests:
// a long-running server that validates many distinct hosts does not accumulate
// them after their connections are gone.
type pinnedAddresses struct {
	hostname  string
	addresses []string
	// deadline is the request's own deadline, when it has one. The dial context
	// net/http hands to DialContext does not carry it, so the scheduler needs it
	// to divide the budget it really has across the addresses it still has to try.
	deadline time.Time
}

type pinnedAddressesKey struct{}

func normalizePinHostname(hostname string) string {
	if ascii, err := idna.Lookup.ToASCII(hostname); err == nil {
		return strings.ToLower(ascii)
	}
	return strings.ToLower(hostname)
}

// withPinnedAddresses returns ctx carrying the addresses that passed validation
// for hostname.
func withPinnedAddresses(ctx context.Context, hostname string, addresses []string) context.Context {
	kept := make([]string, 0, len(addresses))
	for _, ip := range addresses {
		if ip != "" {
			kept = append(kept, ip)
		}
	}
	deadline, _ := ctx.Deadline()
	return context.WithValue(ctx, pinnedAddressesKey{}, pinnedAddresses{
		hostname:  normalizePinHostname(hostname),
		addresses: kept,
		deadline:  deadline,
	})
}

// pinnedAddressesFromContext returns the addresses this request was validated
// with.
func pinnedAddressesFromContext(ctx context.Context) (pinnedAddresses, bool) {
	pinned, ok := ctx.Value(pinnedAddressesKey{}).(pinnedAddresses)
	if !ok || len(pinned.addresses) == 0 {
		return pinnedAddresses{}, false
	}
	return pinned, true
}

// newPinnedDialContext returns a DialContext that only ever dials the addresses
// validation approved for this request. A dial that carries no pinned addresses,
// or whose hostname is not the hostname that was validated, is refused: falling
// back to a fresh lookup is exactly the DNS-rebinding window this transport
// exists to close.
func newPinnedDialContext(inner func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if inner == nil {
		inner = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			return nil, splitErr
		}
		pinned, ok := pinnedAddressesFromContext(ctx)
		if !ok {
			return nil, fmt.Errorf("refusing to dial %q: the request carries no validated addresses", addr)
		}
		if normalizePinHostname(host) != pinned.hostname {
			return nil, fmt.Errorf("refusing to dial %q: the validated addresses belong to %q", addr, pinned.hostname)
		}
		if !pinned.deadline.IsZero() {
			if own, ok := ctx.Deadline(); !ok || pinned.deadline.Before(own) {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, pinned.deadline)
				defer cancel()
			}
		}
		// One shared budget across the validated addresses: a hostname whose first
		// address refuses or stalls can still be served by the next one, without a
		// second lookup and without ever dialing an address that failed validation.
		return dialValidatedAddresses(ctx, inner, network, pinned.addresses, port)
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
	// strictMinimumDialTime is the least dial time one attempt is given while the
	// shared budget can still afford it, matching the standard dialer's
	// partialDeadline minimum. Without it a short request deadline split across a
	// long address list cancels an address that would have answered.
	strictMinimumDialTime = 2 * time.Second
)

// partialDialDeadline mirrors the standard dialer's per-attempt allocation: an
// equal share of what is left of the shared budget, raised to
// strictMinimumDialTime while the budget can still afford it, and never past the
// shared deadline.
func partialDialDeadline(now, deadline time.Time, queued int) time.Time {
	if queued < 1 {
		queued = 1
	}
	remaining := deadline.Sub(now)
	slice := remaining / time.Duration(queued)
	if slice < strictMinimumDialTime {
		if remaining < strictMinimumDialTime {
			slice = remaining
		} else {
			slice = strictMinimumDialTime
		}
	}
	return now.Add(slice)
}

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
	// connection this function does not hand back is not left open. done is closed
	// on return, and results is unbuffered, so a sender either pairs with this
	// loop or sees done and cleans up.
	done := make(chan struct{})
	defer close(done)

	type dialResult struct {
		index int
		conn  net.Conn
		err   error
	}
	results := make(chan dialResult)

	started := make([]bool, len(addresses))
	inFlight := [2]int{}
	// queuedInFamily counts the addresses at or after index that share its family.
	// Each family runs its own serial queue, so only the addresses behind this one
	// in that same queue can consume the budget after it: counting the other
	// family's addresses too would give a lone preferred-family address a slice it
	// never needed to share.
	queuedInFamily := func(index int) int {
		fam := familyIndex(addresses[index])
		queued := 0
		for i := index; i < len(addresses); i++ {
			if familyIndex(addresses[i]) == fam {
				queued++
			}
		}
		return queued
	}
	start := func(index int) {
		started[index] = true
		inFlight[familyIndex(addresses[index])]++
		address := addresses[index]
		// Each attempt gets a slice of what is left of the shared budget, so a
		// stalled address gives up its turn and frees its family's slot for the
		// next validated address instead of holding the whole budget. The slice is
		// derived from dialCtx, so it can never extend past the shared deadline.
		attemptCtx, cancelAttempt := context.WithDeadline(dialCtx, partialDialDeadline(time.Now(), deadline, queuedInFamily(index)))
		go func() {
			defer cancelAttempt()
			conn, err := inner(attemptCtx, network, net.JoinHostPort(address, port))
			if err == nil && conn == nil {
				err = errors.New("dialer returned no connection")
			}
			select {
			case <-done:
				if conn != nil {
					_ = conn.Close()
				}
			case results <- dialResult{index: index, conn: conn, err: err}:
			}
		}()
	}

	// nextInFamily returns the next unstarted address of family fam, but only
	// when that family has no attempt in flight: the standard dialer runs one
	// attempt at a time within a family, so stalled addresses cannot accumulate
	// pending sockets.
	nextInFamily := func(fam int) int {
		if inFlight[fam] > 0 {
			return -1
		}
		for i := range addresses {
			if !started[i] && familyIndex(addresses[i]) == fam {
				return i
			}
		}
		return -1
	}
	// nextAlternateFamily returns the next unstarted address of the family that
	// did not go first.
	nextAlternateFamily := func() int {
		if len(addresses) == 0 {
			return -1
		}
		return nextInFamily(1 - familyIndex(addresses[0]))
	}

	// The preferred family keeps its head start, as it does in the standard
	// dialer: the other family gets a turn only once the fallback delay expires
	// or the preferred family has failed, so a faster alternate connection cannot
	// win a connection the preferred address would have made within the grace
	// period and then fail the TLS handshake in its place.
	start(0)
	pending := 1
	var lastErr error
	fallback := time.NewTimer(strictFallbackDelay)
	defer fallback.Stop()
	for pending > 0 {
		select {
		case result := <-results:
			pending--
			fam := familyIndex(addresses[result.index])
			inFlight[fam]--
			if result.err == nil {
				return result.conn, nil
			}
			lastErr = result.err
			index := nextInFamily(fam)
			if index < 0 {
				index = nextAlternateFamily()
			}
			if index >= 0 {
				start(index)
				pending++
			}
		case <-fallback.C:
			// The fallback only ever starts the other family, and only while that
			// family has nothing pending: one pending socket per family is the
			// bound, and a stalled address inside a family frees its slot through
			// its own attempt deadline rather than by opening another socket.
			if index := nextAlternateFamily(); index >= 0 {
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

// familyIndex maps an address to 0 for IPv4 and 1 for IPv6, so the scheduler
// can treat the two address families separately.
func familyIndex(address string) int {
	if isIPv4Address(address) {
		return 0
	}
	return 1
}

func isIPv4Address(address string) bool {
	ip := net.ParseIP(address)
	return ip != nil && ip.To4() != nil
}
