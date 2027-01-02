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

package permission

import (
	"context"
	"testing"
)

func TestTokenScopeContextAndMatching(t *testing.T) {
	if _, ok := TokenScopeFromContext(context.Background()); ok {
		t.Fatal("expected no token scope on plain context")
	}
	if _, ok := TokenScopeFromContext(WithTokenScope(context.Background(), TokenScope{ResourceID: "   "})); ok {
		t.Fatal("expected blank ResourceID to leave context unscoped")
	}

	agentCtx := WithTokenScope(context.Background(), TokenScope{ResourceID: " agent-a ", Source: " Agent "})
	scope, ok := TokenScopeFromContext(agentCtx)
	if !ok {
		t.Fatal("expected token scope on context")
	}
	if scope.ResourceID != "agent-a" || scope.Source != "Agent" {
		t.Fatalf("scope = %+v, want ResourceID=agent-a Source=Agent", scope)
	}
	if !scope.AllowsResource(ResourceKindCanvas, "agent-a") {
		t.Fatal("agent-scoped token should allow its bound canvas")
	}
	if scope.AllowsResource(ResourceKindCanvas, "agent-b") {
		t.Fatal("agent-scoped token must deny another canvas")
	}
	if scope.AllowsResource(ResourceKindChat, "agent-a") {
		t.Fatal("agent-scoped token must deny chat access even with matching ID")
	}
	if scope.AllowsResource(ResourceKindSearchApp, "agent-a") {
		t.Fatal("agent-scoped token must deny search app access even with matching ID")
	}

	dialogScope := TokenScope{ResourceID: "chat-a", Source: "dialog"}
	if !dialogScope.AllowsResource(ResourceKindChat, "chat-a") {
		t.Fatal("dialog-scoped token should allow its bound chat")
	}
	if dialogScope.AllowsResource(ResourceKindChat, "chat-b") {
		t.Fatal("dialog-scoped token must deny another chat")
	}
	if dialogScope.AllowsResource(ResourceKindCanvas, "chat-a") {
		t.Fatal("dialog-scoped token must deny canvas access")
	}

	searchScope := TokenScope{ResourceID: "search-a", Source: "search"}
	if !searchScope.AllowsResource(ResourceKindSearchApp, "search-a") {
		t.Fatal("search-scoped token should allow its bound search app")
	}
	if searchScope.AllowsResource(ResourceKindSearchApp, "search-b") {
		t.Fatal("search-scoped token must deny another search app")
	}

	untypedScope := TokenScope{ResourceID: "res-1"}
	if !untypedScope.AllowsResource(ResourceKindChat, "res-1") || !untypedScope.AllowsResource(ResourceKindCanvas, "res-1") {
		t.Fatal("source-unspecified bound token should match its bound resource ID")
	}
	if untypedScope.AllowsResource(ResourceKindCanvas, "res-2") {
		t.Fatal("source-unspecified bound token must deny other resource IDs")
	}

	unknownSource := TokenScope{ResourceID: "res-1", Source: "unexpected"}
	if unknownSource.AllowsResource(ResourceKindCanvas, "res-1") {
		t.Fatal("unrecognized source should fail closed")
	}
}
