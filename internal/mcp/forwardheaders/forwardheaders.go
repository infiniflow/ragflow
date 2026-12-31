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

// Package forwardheaders carries allowlisted inbound HTTP headers from an agent
// request to the outbound MCP requests the same run makes.
//
// The deployment decides which names travel by setting MCP_FORWARD_HEADERS.
// Nothing is forwarded by default, and headers that describe the inbound
// connection or carry RAGFlow API credentials are always dropped so a caller
// cannot leak or override its own token through a forwarded header.
//
// Values are copied verbatim and are never checked against the authenticated
// caller. Enable this only where a trusted gateway sets the headers, and treat
// what arrives as caller-supplied context rather than as proof of identity.
package forwardheaders

import (
	"context"
	"net/http"
	"strings"
)

// contextKey is the private key type used to store forwarded headers on a
// context. It is a struct so no other package can collide with it.
type contextKey struct{}

// blocked lists headers that are never forwarded, even when the deployment
// names them. They either carry credentials scoped to the RAGFlow API caller or
// describe a single connection hop, so forwarding them would either leak a
// secret or lie about the outbound request. Names use Go's canonical spelling,
// so `TE` is `Te`. MCP credentials belong in the MCP server's own header
// configuration.
var blocked = map[string]struct{}{
	// Credentials scoped to the RAGFlow API caller.
	"Authorization":       {},
	"Cookie":              {},
	"Proxy-Authorization": {},
	"Proxy-Authenticate":  {},

	// Fields that describe the inbound connection or negotiate its response.
	// Accept decides the media type of the reply, and the MCP client depends on
	// its own negotiation for both transports, so a caller must not set it.
	"Accept":            {},
	"Accept-Encoding":   {},
	"Connection":        {},
	"Content-Length":    {},
	"Content-Type":      {},
	"Host":              {},
	"Keep-Alive":        {},
	"Proxy-Connection":  {},
	"Te":                {},
	"Trailer":           {},
	"Transfer-Encoding": {},
	"Upgrade":           {},
}

// Allowlist is the set of header names a run may forward. It is built once at
// startup from MCP_FORWARD_HEADERS and is safe for concurrent reads.
type Allowlist struct {
	names map[string]struct{}
}

// NewAllowlist builds an allowlist from configured header names. Entries may be
// comma separated and surrounding whitespace is ignored. Names are stored in
// Go's canonical spelling, so lookups and conflict detection are case
// insensitive as HTTP requires, and a forbidden name is dropped rather than
// forwarded.
func NewAllowlist(names []string) *Allowlist {
	allowlist := &Allowlist{}
	for _, entry := range names {
		for _, name := range strings.Split(entry, ",") {
			canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
			if canonical == "" {
				continue
			}
			if _, denied := blocked[canonical]; denied {
				continue
			}
			if allowlist.names == nil {
				allowlist.names = make(map[string]struct{}, len(names))
			}
			allowlist.names[canonical] = struct{}{}
		}
	}
	return allowlist
}

// Empty reports whether the allowlist forwards nothing.
func (a *Allowlist) Empty() bool {
	return a == nil || len(a.names) == 0
}

// Collect returns the allowlisted headers present in h. It returns nil when the
// allowlist is empty or none of its names appear, so callers can skip the
// context round trip entirely. Fields nominated by the inbound Connection header
// are skipped: they describe the hop that arrived, not the request being sent.
func (a *Allowlist) Collect(h http.Header) map[string]string {
	if a.Empty() {
		return nil
	}
	scoped := connectionScopedFields(h)
	collected := make(map[string]string, len(a.names))
	for name := range a.names {
		if _, nominated := scoped[strings.ToLower(name)]; nominated {
			continue
		}
		if value := h.Get(name); value != "" {
			collected[name] = value
		}
	}
	if len(collected) == 0 {
		return nil
	}
	return collected
}

// connectionScopedFields returns the lower-case names nominated by the inbound
// Connection header, which may repeat and may list several comma separated
// names.
func connectionScopedFields(h http.Header) map[string]struct{} {
	values := h.Values("Connection")
	if len(values) == 0 {
		return nil
	}
	scoped := make(map[string]struct{}, len(values))
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
				scoped[name] = struct{}{}
			}
		}
	}
	return scoped
}

// With returns a copy of ctx carrying headers. A nil ctx or an empty header set
// returns ctx unchanged.
func With(ctx context.Context, headers map[string]string) context.Context {
	if ctx == nil || len(headers) == 0 {
		return ctx
	}
	stored := make(map[string]string, len(headers))
	for name, value := range headers {
		if value == "" {
			continue
		}
		stored[name] = value
	}
	if len(stored) == 0 {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, stored)
}

// From returns the headers stored on ctx, or nil when there are none or the
// context was detached.
func From(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	headers, _ := ctx.Value(contextKey{}).(map[string]string)
	return headers
}

// detached marks a context whose headers must not be forwarded.
type detached struct{}

// Detach returns ctx carrying a marker that stops forwarding. A call site whose
// destination comes from the caller rather than from stored configuration uses
// it so request-scoped identity never follows an address the caller chose.
func Detach(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	return context.WithValue(ctx, contextKey{}, detached{})
}

// Merge copies forwarded headers into dst, skipping every name dst already
// defines so an explicitly configured MCP header always wins. The comparison
// ignores case because a configured name keeps the spelling the operator typed
// while a forwarded name is canonical. A nil dst is allocated; the returned map
// is always the one to send.
func Merge(dst, forwarded map[string]string) map[string]string {
	if len(forwarded) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(forwarded))
	}
	for name, value := range forwarded {
		if definesHeader(dst, name) {
			continue
		}
		dst[name] = value
	}
	return dst
}

// definesHeader reports whether headers already defines name, ignoring case.
func definesHeader(headers map[string]string, name string) bool {
	for existing := range headers {
		if strings.EqualFold(existing, name) {
			return true
		}
	}
	return false
}
