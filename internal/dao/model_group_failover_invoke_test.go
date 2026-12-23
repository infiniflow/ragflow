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

package dao

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/testutil"
)

const failoverUnitGroupID = "88b17c7a88b17c7a88b17c7a88b17c7a"

// Model-group persistence is edition behavior: only the enterprise build
// owns the group tables and a real MarkGroupMemberInactive. The shared
// orchestration tests below drive InvokeWithGroupFailover through edition
// hooks — the community build leaves them as no-ops (its flip is a stub
// reporting false, which is exactly the false-flip branch), and the
// ee-tagged dao tests override them to seed and inspect the real group
// membership rows.
var (
	failoverUnitPrepareGroup = func(_ *testing.T, _ *gorm.DB, _ []string) {}
	failoverUnitMemberActive = func(_ *testing.T, _ *gorm.DB, _ string) bool { return true }
)

// setupFailoverUnitTestDB opens an in-memory database with the shared
// tenant-model table. Group-table seeding happens inside
// failoverUnitPrepareGroup via setupFailoverUnitMembers.
func setupFailoverUnitTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err = db.AutoMigrate(&entity.TenantModel{}); err != nil {
		t.Fatalf("failed to migrate tenant model table: %v", err)
	}
	return db
}

func setupFailoverUnitMembers(t *testing.T, db *gorm.DB, members ...string) {
	t.Helper()
	failoverUnitPrepareGroup(t, db, members)
}

// TestInvokeWithGroupFailoverServesDistinctMemberAfterFailure verifies the
// cascade identity contract: two members may share one model name, but the
// retry consumes a distinct member ID — the same-named duplicate serves the
// next attempt. Which physical membership rows the flip retires is edition
// behavior and is covered by the ee-tagged dao tests.
func TestInvokeWithGroupFailoverServesDistinctMemberAfterFailure(t *testing.T) {
	db := setupFailoverUnitTestDB(t)
	setupFailoverUnitMembers(t, db, "member-a", "member-b")
	ctx := context.Background()

	var calls []string
	resolve := func(context.Context) (string, error) { return "member-a", nil }
	reresolve := func(context.Context) (string, error) { return "member-b", nil }
	invoke := func(_ context.Context, modelID string) error {
		calls = append(calls, modelID)
		if modelID == "member-a" {
			return errors.New("member-a is down")
		}
		return nil
	}

	err := InvokeWithGroupFailover(ctx, db, "tenant-1", entity.ModelTypeChat,
		"gp-"+failoverUnitGroupID, resolve, reresolve, invoke,
		func(s string) string { return s }, nil)
	if err != nil {
		t.Fatalf("failover error = %v, want nil (member-b serves the retry)", err)
	}
	if strings.Join(calls, ",") != "member-a,member-b" {
		t.Fatalf("calls = %v, want [member-a member-b]", calls)
	}
}

// TestInvokeWithGroupFailoverContinuesAfterFalseFlip verifies the concurrent
// failover contract: a flip reporting false with a nil error (the member was
// already retired by another worker, so no active membership matches) is not
// exhaustion — the loop re-resolves and serves on the next member, and no
// other member is touched.
func TestInvokeWithGroupFailoverContinuesAfterFalseFlip(t *testing.T) {
	db := setupFailoverUnitTestDB(t)
	setupFailoverUnitMembers(t, db, "member-a", "member-b")
	ctx := context.Background()

	var calls []string
	resolve := func(context.Context) (string, error) { return "member-gone", nil }
	reresolve := func(context.Context) (string, error) { return "member-b", nil }
	invoke := func(_ context.Context, modelID string) error {
		calls = append(calls, modelID)
		if modelID == "member-gone" {
			return errors.New("member-gone is down")
		}
		return nil
	}

	err := InvokeWithGroupFailover(ctx, db, "tenant-1", entity.ModelTypeChat,
		"gp-"+failoverUnitGroupID, resolve, reresolve, invoke,
		func(s string) string { return s }, nil)
	if err != nil {
		t.Fatalf("failover error = %v, want nil (the false flip must not stop the cascade)", err)
	}
	if strings.Join(calls, ",") != "member-gone,member-b" {
		t.Fatalf("calls = %v, want [member-gone member-b]", calls)
	}
	// Nothing was falsely retired: both seeded members stay active.
	for _, id := range []string{"member-a", "member-b"} {
		if !failoverUnitMemberActive(t, db, id) {
			t.Fatalf("%s is no longer active (a false flip must not touch other members)", id)
		}
	}
}

// TestInvokeWithGroupFailoverBlankIdentityIsBounded verifies that a
// re-resolved target without a member identity (a fallback outside the
// group) is invoked once — it is a different endpoint — but a second
// identity-less target after the first failed stops the cascade instead of
// repeating it forever.
func TestInvokeWithGroupFailoverBlankIdentityIsBounded(t *testing.T) {
	db := setupFailoverUnitTestDB(t)
	setupFailoverUnitMembers(t, db, "member-a")
	ctx := context.Background()

	var calls []string
	resolve := func(context.Context) (string, error) { return "member-a", nil }
	reresolve := func(context.Context) (string, error) { return "", nil }
	invoke := func(_ context.Context, modelID string) error {
		calls = append(calls, modelID)
		return errors.New("target is down")
	}

	err := InvokeWithGroupFailover(ctx, db, "tenant-1", entity.ModelTypeChat,
		"gp-"+failoverUnitGroupID, resolve, reresolve, invoke,
		func(s string) string { return s }, nil)
	if err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("failover error = %v, want an exhaustion error joining the attempts", err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %v, want exactly [member-a ] (one blank-identity retry, then stop)", calls)
	}
	if !strings.Contains(err.Error(), "target is down") {
		t.Fatalf("exhaustion error %v does not wrap the member failure", err)
	}
}

// TestInvokeWithGroupFailoverStopsOnRepeatedMemberID verifies the
// no-advance guard: when re-resolution picks the member that just failed
// again, retrying would repeat a known failure forever, so the loop stops
// with an exhaustion error after exactly one invocation.
func TestInvokeWithGroupFailoverStopsOnRepeatedMemberID(t *testing.T) {
	db := setupFailoverUnitTestDB(t)
	setupFailoverUnitMembers(t, db, "member-a", "member-b")
	ctx := context.Background()

	var calls []string
	resolve := func(context.Context) (string, error) { return "member-a", nil }
	// Simulates a resolver that ignores member status (or lost the race
	// against the flip) and hands back the failed member again.
	reresolve := func(context.Context) (string, error) { return "member-a", nil }
	invoke := func(_ context.Context, modelID string) error {
		calls = append(calls, modelID)
		return errors.New("member-a is down")
	}

	err := InvokeWithGroupFailover(ctx, db, "tenant-1", entity.ModelTypeChat,
		"gp-"+failoverUnitGroupID, resolve, reresolve, invoke,
		func(s string) string { return s }, nil)
	if err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("failover error = %v, want an exhaustion error", err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %v, want exactly [member-a] (the repeated pick must not be invoked)", calls)
	}
	if !strings.Contains(err.Error(), "member-a is down") {
		t.Fatalf("exhaustion error %v does not wrap the member failure", err)
	}
}

// TestInvokeWithGroupFailoverFlipsMemberHealthStatuses pins the flip criterion
// on typed provider failures: 401/402/403 speak about the member (bad key,
// quota, forbidden) so another member may serve — they must flip and cascade;
// a 400 payload rejection would fail identically on any member and must not
// flip. The predicate mirrors the call sites' groupModelFailoverCanRetry.
func TestInvokeWithGroupFailoverFlipsMemberHealthStatuses(t *testing.T) {
	for _, tc := range []struct {
		status    int
		wantFlip  bool
		wantCalls string
	}{
		{http.StatusUnauthorized, true, "member-a,member-b"},
		{http.StatusPaymentRequired, true, "member-a,member-b"},
		{http.StatusForbidden, true, "member-a,member-b"},
		{http.StatusBadRequest, false, "member-a"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			db := setupFailoverUnitTestDB(t)
			setupFailoverUnitMembers(t, db, "member-a", "member-b")
			ctx := context.Background()

			var calls []string
			resolve := func(context.Context) (string, error) { return "member-a", nil }
			reresolve := func(context.Context) (string, error) { return "member-b", nil }
			invoke := func(_ context.Context, modelID string) error {
				calls = append(calls, modelID)
				if modelID == "member-a" {
					return &modelModule.APIStatusError{Status: tc.status, Body: "provider says no"}
				}
				return nil
			}
			canRetry := func(err error) bool {
				return err != nil && !modelModule.IsRequestRejected(err)
			}

			err := InvokeWithGroupFailover(ctx, db, "tenant-1", entity.ModelTypeChat,
				"gp-"+failoverUnitGroupID, resolve, reresolve, invoke,
				func(s string) string { return s }, canRetry)
			if tc.wantFlip {
				if err != nil {
					t.Fatalf("failover error = %v, want nil (member-b serves after the %d flip)", err, tc.status)
				}
			} else if err == nil {
				t.Fatalf("error = nil, want the %d rejection surfaced as-is", tc.status)
			}
			if strings.Join(calls, ",") != tc.wantCalls {
				t.Fatalf("calls = %v, want [%s]", calls, tc.wantCalls)
			}
		})
	}
}
