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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/testutil"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"gorm.io/gorm"
)

func TestSoMarkInstanceAuthStatus(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Create(&entity.TenantModelProvider{ID: "provider-somark", UserID: "user-1", TenantID: "user-1", ProviderName: "SoMark"}).Error; err != nil {
		t.Fatal(err)
	}
	oxr := `{"base_url":"https://free-oxr.somark.cn/api/v1"}`
	for name, tc := range map[string]struct{ key, extra, want string }{
		"key":            {"sk-1", `{"base_url":"https://somark.cn/api/v1"}`, SoMarkAuthByAPIKey},
		"private":        {"", `{"base_url":"http://10.0.0.5/api/v1"}`, SoMarkAuthNone},
		"oxr":            {"", oxr, SoMarkAuthOXR},
		"oxr, global":    {"", `{"base_url":"https://free-oxr.somark.ai/api/v1"}`, SoMarkAuthOXR},
		"oxr, old key":   {"sk-1", oxr, SoMarkAuthOXR},
		"oxr, old login": {common.SoMarkSessionPrefix + "s1", oxr, SoMarkAuthOXR},
	} {
		t.Run(name, func(t *testing.T) {
			instance := &entity.TenantModelInstance{ID: "instance-somark", ProviderID: "provider-somark", InstanceName: "docs", APIKey: tc.key, Status: "active", Extra: tc.extra}
			if err := db.Create(instance).Error; err != nil {
				t.Fatal(err)
			}
			defer db.Delete(instance)
			status, _, err := NewModelProviderService().SoMarkInstanceAuthStatus(serviceTestContext(t, "user-1", "user-1"), "SoMark", "docs")
			if err != nil || status.Method != tc.want {
				t.Fatalf("status, err = %+v, %v, want %s", status, err, tc.want)
			}
		})
	}
}

// soMarkSignInDB is a database with one SoMark instance "docs". It is shared
// between connections, as renewals run at the same time.
func soMarkSignInDB(t *testing.T, apiKey string) *gorm.DB {
	t.Helper()
	db := testutil.OpenTestSQLite(t)
	if err := db.AutoMigrate(&entity.User{}, &entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "provider-somark", UserID: "user-1", TenantID: "user-1", ProviderName: "SoMark"},
		&entity.TenantModelInstance{ID: "i1", ProviderID: "provider-somark", InstanceName: "docs", APIKey: apiKey, Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func soMarkTestSession(site string, expires time.Time) common.SoMarkSession {
	return common.SoMarkSession{
		ID: "s1", InstanceID: "i1", ClientID: "c", AuthOrigin: site, APIBase: site + "/api/v1",
		AccessToken: "at1", RefreshToken: "rt1", ProjectName: "Demo",
		AccessExpiresAt: expires.Unix(), SessionExpiresAt: time.Now().Add(time.Hour).Unix(),
	}
}

func storedSoMarkInstance(t *testing.T, db *gorm.DB) *entity.TenantModelInstance {
	t.Helper()
	var instance entity.TenantModelInstance
	if err := db.Take(&instance, "id = ?", "i1").Error; err != nil {
		t.Fatal(err)
	}
	return &instance
}

func storedSoMarkKey(t *testing.T, db *gorm.DB) string {
	t.Helper()
	return storedSoMarkInstance(t, db).APIKey
}

func checkSoMarkRenewalStored(t *testing.T, db *gorm.DB) {
	t.Helper()
	if stored, ok := common.ParseSoMarkSession(storedSoMarkKey(t, db)); !ok || stored.RefreshToken != "rt2" || stored.ProjectName != "Demo" {
		t.Fatalf("stored = %+v, want the new refresh token", stored)
	}
}

// soMarkRenewalSite is a sign-in service that renews every session. before runs
// ahead of each answer.
func soMarkRenewalSite(t *testing.T, before func()) string {
	t.Helper()
	t.Setenv(common.EnvAllowAnyHost, "1") // it listens on loopback
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		before()
		_, _ = w.Write([]byte(`{"code":0,"data":{"access_token":"at2","refresh_token":"rt2","expires_in":900}}`))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// expiredSoMarkSignIn stores a session whose access token is over.
func expiredSoMarkSignIn(t *testing.T, onRenewal func()) (db *gorm.DB, credential, requestURL string) {
	t.Helper()
	site := soMarkRenewalSite(t, onRenewal)
	credential = soMarkTestSession(site, time.Now()).Credential()
	return soMarkSignInDB(t, credential), credential, site + "/api/v1/parse/async"
}

func TestSoMarkSessionToken(t *testing.T) {
	var renewals atomic.Int32
	site := soMarkRenewalSite(t, func() { renewals.Add(1) })
	requestURL := site + "/api/v1/parse/async"
	ctx := context.Background()
	credential := soMarkTestSession(site, time.Now().Add(10*time.Minute)).Credential()
	db := soMarkSignInDB(t, credential)

	token, err := soMarkSessionToken(ctx, credential, requestURL)
	if err != nil || token != "at1" || renewals.Load() != 0 {
		t.Fatalf("fresh: token = %q, renewals = %d, err = %v", token, renewals.Load(), err)
	}

	// A refresh token works once: concurrent callers must share one renewal.
	credential = soMarkTestSession(site, time.Now()).Credential()
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "i1").Update("api_key", credential).Error; err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if token, err := soMarkSessionToken(ctx, credential, requestURL); err != nil || token != "at2" {
				t.Errorf("renewed: token = %q, err = %v", token, err)
			}
		})
	}
	group.Wait()
	if renewals.Load() != 1 {
		t.Fatalf("renewals = %d, want 1", renewals.Load())
	}
	checkSoMarkRenewalStored(t, db)

	other := soMarkTestSession(site, time.Now())
	other.ID = "guessed"
	missing := soMarkTestSession(site, time.Now())
	missing.InstanceID = "i2"
	for name, tc := range map[string]struct{ credential, url string }{
		"another site":              {credential, "https://evil.example/api/v1/parse/async"},
		"an instance id is no pass": {other.Credential(), requestURL},
		"missing instance":          {missing.Credential(), requestURL},
	} {
		if token, err := soMarkSessionToken(ctx, tc.credential, tc.url); token != "" || !errors.Is(err, common.ErrSoMarkSignInAgain) {
			t.Errorf("%s: token = %q, err = %v", name, token, err)
		}
	}
}

// The old refresh token is spent once SoMark has answered, so the new one is
// stored even when the caller has stopped waiting.
func TestSoMarkRenewalOutlivesCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	db, credential, requestURL := expiredSoMarkSignIn(t, cancel)
	if _, err := soMarkSessionToken(ctx, credential, requestURL); err != nil {
		t.Fatalf("renew: %v", err)
	}
	checkSoMarkRenewalStored(t, db)
}

// afterRead calls do right after query number nth of db.
func afterRead(t *testing.T, db *gorm.DB, nth int, do func(*gorm.DB)) {
	t.Helper()
	reads := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:after_read", func(tx *gorm.DB) {
		if reads++; reads == nth {
			do(tx)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// While another server renews the sign-in, a caller waits for the row. That wait
// ends with the caller too, and it does not start a renewal of its own.
func TestSoMarkRenewalSkipsCallerCancelledAtTheRow(t *testing.T) {
	db, credential, requestURL := expiredSoMarkSignIn(t, func() { t.Error("a renewal was started") })
	ctx, cancel := context.WithCancel(context.Background())
	afterRead(t, db, 2, func(tx *gorm.DB) { // the locked read
		cancel()
		if tx.Statement.Context.Err() == nil {
			t.Error("the wait for the row does not end with the caller")
		}
	})
	if _, err := soMarkSessionToken(ctx, credential, requestURL); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if stored := storedSoMarkKey(t, db); stored != credential {
		t.Fatalf("api_key = %q, want the session as it was", stored)
	}
}

// A caller that gave up must not start a renewal once its turn comes.
func TestSoMarkRenewalSkipsCancelledCaller(t *testing.T) {
	var renewals atomic.Int32
	db, credential, requestURL := expiredSoMarkSignIn(t, func() { renewals.Add(1) })

	turn := make(chan struct{}, 1)
	turn <- struct{}{} // another renewal is running
	soMarkRenewLocks.Store("i1", turn)
	t.Cleanup(func() { soMarkRenewLocks.Delete("i1") })
	ctx, cancel := context.WithCancel(context.Background())
	// It gives up after it has read the expired session, while it waits.
	afterRead(t, db, 1, func(*gorm.DB) { cancel() })
	done := make(chan error, 1)
	go func() {
		_, err := soMarkSessionToken(ctx, credential, requestURL)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || renewals.Load() != 0 {
			t.Fatalf("err = %v, renewals = %d", err, renewals.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for its turn")
	}
}

// The user signs in to another site while a renewal waits for its turn: the
// token of the new site must not go to the old one.
func TestSoMarkRenewalChecksSiteAgain(t *testing.T) {
	db, credential, requestURL := expiredSoMarkSignIn(t, func() {})
	moved := soMarkTestSession("https://somark.ai", time.Now().Add(time.Hour))
	reads := 0
	if err := db.Callback().Query().Before("gorm:query").Register("test:move_site", func(tx *gorm.DB) {
		if reads++; reads == 2 { // the locked read
			_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE tenant_model_instance SET api_key = ? WHERE id = ?", moved.Credential(), "i1").Error)
		}
	}); err != nil {
		t.Fatal(err)
	}
	token, err := soMarkSessionToken(context.Background(), credential, requestURL)
	if token != "" || !errors.Is(err, common.ErrSoMarkSignInAgain) || reads < 2 {
		t.Fatalf("token = %q, err = %v, reads = %d", token, err, reads)
	}
}

func TestAlterSoMarkSignIn(t *testing.T) {
	signedIn := soMarkTestSession("https://somark.cn", time.Now()).Credential()
	for name, tc := range map[string]struct{ apiKey, baseURL, want string }{
		"change to an API key":          {`"sk-1"`, "https://somark.cn/api/v1", "sk-1"},
		"change to the OXR Free API":    {`""`, "https://free-oxr.somark.cn/api/v1", ""},
		"save without a new credential": {`""`, "https://somark.cn/api/v1", signedIn},
	} {
		t.Run(name, func(t *testing.T) {
			db := soMarkSignInDB(t, signedIn)
			if _, err := NewModelProviderService().AlterProviderInstance(serviceTestContext(t, "user-1", "user-1"), "SoMark", "docs", "docs",
				json.RawMessage(tc.apiKey), false, tc.baseURL, "", nil); err != nil {
				t.Fatal(err)
			}
			if got := storedSoMarkKey(t, db); got != tc.want {
				t.Fatalf("api_key = %q, want %q", got, tc.want)
			}
		})
	}
}

// A sign-in works at one site only, so a save from a page that still shows
// another one must not separate the two.
func TestAlterKeepsSoMarkSignInAtItsSite(t *testing.T) {
	signedIn := soMarkTestSession("https://somark.cn", time.Now()).Credential()
	db := soMarkSignInDB(t, signedIn)
	code, err := NewModelProviderService().AlterProviderInstance(serviceTestContext(t, "user-1", "user-1"), "SoMark", "docs", "papers",
		json.RawMessage(`""`), false, "https://somark.ai/api/v1", "", nil)
	if err == nil || code != common.CodeBadRequest || !strings.Contains(err.Error(), "https://somark.cn/api/v1") {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if got := storedSoMarkKey(t, db); got != signedIn {
		t.Fatalf("api_key = %q, want the sign-in", got)
	}
}

// A credential has to name the id of a stored session to use it. A user who sets
// that id would keep the use of later sign-ins after losing access.
func TestAlterRefusesSubmittedSoMarkSession(t *testing.T) {
	db := soMarkSignInDB(t, "sk-1")
	for name, credential := range map[string]string{
		"a whole session":        soMarkTestSession("https://somark.cn", time.Now()).Credential(),
		"a sign-in of the page":  common.SoMarkSessionPrefix + "s1",
		"for another key format": common.SoMarkSessionPrefix + `{"id":"s1"}`,
	} {
		submitted, err := json.Marshal(credential)
		if err != nil {
			t.Fatal(err)
		}
		code, err := NewModelProviderService().AlterProviderInstance(serviceTestContext(t, "user-1", "user-1"), "SoMark", "docs", "docs",
			submitted, false, "https://somark.cn/api/v1", "", nil)
		if got := storedSoMarkKey(t, db); err == nil || code != common.CodeBadRequest || got != "sk-1" {
			t.Errorf("%s: code = %d, err = %v, api_key = %q", name, code, err, got)
		}
	}
}

// Saving the card must not put back tokens that were renewed meanwhile.
func TestAlterKeepsRenewedSoMarkSession(t *testing.T) {
	db := soMarkSignInDB(t, soMarkTestSession("https://somark.cn", time.Now()).Credential())
	renewed := soMarkTestSession("https://somark.cn", time.Now().Add(time.Hour))
	renewed.RefreshToken = "rt2"
	done := false
	if err := db.Callback().Update().Before("gorm:update").Register("test:renew_first", func(tx *gorm.DB) {
		if !done && tx.Statement.Table == "tenant_model_instance" {
			done = true
			_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE tenant_model_instance SET api_key = ? WHERE id = ?", renewed.Credential(), "i1").Error)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewModelProviderService().AlterProviderInstance(serviceTestContext(t, "user-1", "user-1"), "SoMark", "docs", "papers",
		json.RawMessage(`""`), false, "https://somark.cn/api/v1", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := storedSoMarkKey(t, db); !done || got != renewed.Credential() {
		t.Fatalf("api_key = %q, want the renewed session", got)
	}
}

// The user signs in while a save of the card is on its way: the sign-in stays,
// together with its address.
func TestAlterKeepsSoMarkSignInStoredMeanwhile(t *testing.T) {
	signedIn := soMarkTestSession("https://somark.ai", time.Now().Add(time.Hour)).Credential()
	for name, tc := range map[string]struct {
		baseURL string
		code    common.ErrorCode
		want    string
	}{
		"without an address": {"", common.CodeSuccess, signedIn},
		// The refusal also undoes what beforeNextLock did.
		"with the address of another site": {"https://somark.cn/api/v1", common.CodeBadRequest, "sk-1"},
	} {
		t.Run(name, func(t *testing.T) {
			db := soMarkSignInDB(t, "sk-1")
			beforeNextLock(t, db, func(tx *gorm.DB) error {
				return tx.Exec("UPDATE tenant_model_instance SET api_key = ?, extra = ? WHERE id = ?", signedIn, `{"base_url":"https://somark.ai/api/v1"}`, "i1").Error
			})
			if code, err := NewModelProviderService().AlterProviderInstance(serviceTestContext(t, "user-1", "user-1"), "SoMark", "docs", "papers",
				json.RawMessage(`""`), false, tc.baseURL, "", nil); code != tc.code {
				t.Fatalf("code = %d, err = %v, want %d", code, err, tc.code)
			}
			instance := storedSoMarkInstance(t, db)
			if instance.APIKey != tc.want {
				t.Fatalf("api_key = %q, want %q", instance.APIKey, tc.want)
			}
			if tc.want == signedIn && soMarkBaseURL(instance) != "https://somark.ai/api/v1" {
				t.Fatalf("the sign-in lost its address: %s", instance.Extra)
			}
		})
	}
}

// beforeNextLock runs change right before the next query that locks its rows,
// in the transaction of that query.
func beforeNextLock(t *testing.T, db *gorm.DB, change func(tx *gorm.DB) error) {
	t.Helper()
	done := false
	if err := db.Callback().Query().Before("gorm:query").Register("test:before_lock", func(tx *gorm.DB) {
		if _, locks := tx.Statement.Clauses["FOR"]; locks && !done {
			done = true
			_ = tx.AddError(change(tx.Session(&gorm.Session{NewDB: true})))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !done {
			t.Error("no row was locked")
		}
	})
}

// failNextInstanceUpdate makes the next update of an instance fail.
func failNextInstanceUpdate(t *testing.T, db *gorm.DB) {
	t.Helper()
	failed := false
	if err := db.Callback().Update().Before("gorm:update").Register("test:fail_once", func(tx *gorm.DB) {
		if !failed && tx.Statement.Table == "tenant_model_instance" {
			failed = true
			_ = tx.AddError(errors.New("the database is away"))
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func useSoMarkCache(t *testing.T) (*miniredis.Miniredis, *kvrocks.Client) {
	t.Helper()
	cache := miniredis.RunT(t)
	port, err := strconv.Atoi(cache.Port())
	if err != nil {
		t.Fatal(err)
	}
	store, err := kvrocks.Dial(t.Context(), config.KvrocksConfig{Host: cache.Host(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	original := soMarkStore
	soMarkStore = func() *kvrocks.Client { return store }
	t.Cleanup(func() { soMarkStore = original })
	return cache, store
}

// The new refresh token outlives a database that is away: the old one cannot be
// used again.
func TestSoMarkRenewalSurvivesFailedUpdate(t *testing.T) {
	useSoMarkCache(t)
	var renewals atomic.Int32
	db, credential, requestURL := expiredSoMarkSignIn(t, func() { renewals.Add(1) })
	failNextInstanceUpdate(t, db)
	if _, err := soMarkSessionToken(t.Context(), credential, requestURL); err == nil || errors.Is(err, common.ErrSoMarkSignInAgain) {
		t.Fatalf("err = %v, want one that is worth a retry", err)
	}
	if token, err := soMarkSessionToken(t.Context(), credential, requestURL); err != nil || token != "at2" || renewals.Load() != 1 {
		t.Fatalf("token = %q, err = %v after %d renewals", token, err, renewals.Load())
	}
	checkSoMarkRenewalStored(t, db)
}

// soMarkSignIns is a service with an instance "docs" that holds an API key, and
// a SoMark where the user approves each sign-in after the first poll. The code
// of a sign-in works once.
type soMarkSignIns struct {
	*ModelProviderService
	db    *gorm.DB
	cache *miniredis.Miniredis
	store *kvrocks.Client
	ctx   context.Context
	site  string
	// polls counts the redemptions that SoMark was asked for.
	polls atomic.Int32
	// onAsked runs before SoMark looks at a request for tokens, onApproval before
	// it hands them out.
	onAsked, onApproval func()
}

func newSoMarkSignIns(t *testing.T) *soMarkSignIns {
	t.Helper()
	f := &soMarkSignIns{ModelProviderService: NewModelProviderService(), onAsked: func() {}, onApproval: func() {}}
	f.cache, f.store = useSoMarkCache(t)
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)
	f.site = server.URL
	t.Setenv(common.EnvAllowAnyHost, "1") // it listens on loopback
	t.Setenv(common.EnvSOMarkAuthOrigin, f.site)
	t.Setenv(common.EnvSOMarkAPIBaseURL, f.site+"/api/v1")
	f.db = soMarkSignInDB(t, "sk-1")
	f.ctx = serviceTestContext(t, "user-1", "user-1")
	return f
}

// soMarkFlowToken is the access token of a sign-in. It is long, to see that it
// fits in api_key. The repeated letters are outside hex, so a generated session
// id cannot look like a leaked token.
func soMarkFlowToken(deviceCode string) string { return strings.Repeat("z", 700) + deviceCode }

func (f *soMarkSignIns) serve(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, data map[string]any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
	}
	if !strings.HasSuffix(r.URL.Path, "/token") {
		answer(http.StatusOK, map[string]any{"device_code": common.GenerateUUID(), "verification_uri": f.site + "/authorize",
			"verification_code": "AB-12", "expires_in": 600, "interval": 5})
		return
	}
	f.onAsked()
	f.polls.Add(1)
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	asked, _ := f.cache.Incr("test:asked:"+body.DeviceCode, 1)
	switch asked {
	case 1:
		answer(http.StatusOK, map[string]any{"status": "pending"})
	case 2:
		f.onApproval()
		answer(http.StatusOK, map[string]any{"access_token": soMarkFlowToken(body.DeviceCode), "refresh_token": strings.Repeat("x", 100) + body.DeviceCode,
			"expires_in": 900, "base_url": f.site + "/api/v1", "project": map[string]string{"name": "演示项目"}})
	default:
		answer(http.StatusGone, nil)
	}
}

// start starts a sign-in, for a saved instance if named, and polls it once.
func (f *soMarkSignIns) start(t *testing.T, instance string) (flowID string) {
	t.Helper()
	started, _, err := f.StartSoMarkSignIn(f.ctx, &StartSoMarkSignInRequest{ProviderName: "SoMark", InstanceName: instance})
	if err != nil {
		t.Fatal(err)
	}
	f.poll(t, f.ctx, started.FlowID, SoMarkSignInPending)
	return started.FlowID
}

func (f *soMarkSignIns) poll(t *testing.T, ctx context.Context, flowID, want string) *SoMarkSignInResult {
	t.Helper()
	result, _, err := f.PollSoMarkSignIn(ctx, flowID)
	if err != nil || result.Status != want {
		t.Fatalf("poll = %+v, %v, want %s", result, err, want)
	}
	if answer, _ := json.Marshal(result); strings.Contains(string(answer), "zzzz") || strings.Contains(string(answer), "xxxx") {
		t.Fatalf("the answer to the page holds a token: %s", answer)
	}
	return result
}

// failingPoll polls and returns the code of the error.
func (f *soMarkSignIns) failingPoll(t *testing.T, flowID string) common.ErrorCode {
	t.Helper()
	result, code, err := f.PollSoMarkSignIn(f.ctx, flowID)
	if err == nil {
		t.Fatalf("poll = %+v, want an error", result)
	}
	return code
}

// signIn returns the credential of an approved sign-in without an instance.
func (f *soMarkSignIns) signIn(t *testing.T) (credential string) {
	t.Helper()
	return f.poll(t, f.ctx, f.start(t, ""), SoMarkSignInApproved).Credential
}

func (f *soMarkSignIns) stored(t *testing.T, name string) *entity.TenantModelInstance {
	t.Helper()
	var instance entity.TenantModelInstance
	if err := f.db.Take(&instance, "instance_name = ?", name).Error; err != nil {
		t.Fatal(err)
	}
	return &instance
}

// token returns the access token that credential gives.
func (f *soMarkSignIns) token(t *testing.T, credential string) string {
	t.Helper()
	token, err := soMarkSessionToken(f.ctx, credential, f.site+"/api/v1/parse/async")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestSoMarkSignInApproval(t *testing.T) {
	f := newSoMarkSignIns(t)
	other := serviceTestContext(t, "user-2", "user-1")
	flowID := f.start(t, "")
	f.poll(t, other, flowID, SoMarkSignInExpired)
	credential := f.poll(t, f.ctx, flowID, SoMarkSignInApproved).Credential
	if again := f.poll(t, f.ctx, flowID, SoMarkSignInApproved).Credential; again != credential || f.polls.Load() != 2 {
		t.Fatalf("asked again: %q after %d polls, want %q", again, f.polls.Load(), credential)
	}

	// The connection can be checked before the instance is saved, by this user.
	if token := f.token(t, credential); !strings.HasPrefix(token, "zzzz") {
		t.Fatalf("token = %q", token)
	}
	if _, err := soMarkSessionToken(other, credential, f.site+"/api/v1/parse/async"); !errors.Is(err, common.ErrSoMarkSignInAgain) {
		t.Fatalf("another user: err = %v", err)
	}
}

func TestSoMarkSignInSavedWithInstance(t *testing.T) {
	f := newSoMarkSignIns(t)
	credential := f.signIn(t)
	baseURL := f.site + "/api/v1"
	// A failed save keeps the sign-in.
	if _, err := f.CreateProviderInstance(f.ctx, "SoMark", "docs", credential, baseURL, "", nil); err == nil {
		t.Fatal("a second instance named docs was created")
	}
	if _, err := f.CreateProviderInstance(f.ctx, "SoMark", "new", credential, baseURL, "", nil); err != nil {
		t.Fatal(err)
	}
	stored := f.stored(t, "new").APIKey
	if strings.Contains(stored, strings.TrimPrefix(credential, common.SoMarkSessionPrefix)) {
		t.Fatal("the stored session has the id that the page knows")
	}
	if length := utf8.RuneCountInString(stored); length > 4096/2 {
		t.Fatalf("the credential takes %d of the 4096 characters of api_key", length)
	}
	if token := f.token(t, stored); !strings.HasPrefix(token, "zzzz") {
		t.Fatalf("token = %q", token)
	}
	if status, _, err := f.SoMarkInstanceAuthStatus(f.ctx, "SoMark", "new"); err != nil || status.Method != SoMarkAuthBySignIn || status.ProjectName != "演示项目" || status.ExpiresAt == 0 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if _, err := f.CreateProviderInstance(f.ctx, "SoMark", "second", credential, baseURL, "", nil); !errors.Is(err, common.ErrSoMarkSignInAgain) {
		t.Fatalf("a sign-in serves one instance: err = %v", err)
	}
}

// Two instances with one refresh token would revoke the sign-in, so only one of
// several saves at once gets it.
func TestSoMarkSignInIsClaimedOnce(t *testing.T) {
	f := newSoMarkSignIns(t)
	credential := f.signIn(t)
	var saves sync.WaitGroup
	var claimed atomic.Int32
	for range 4 {
		saves.Go(func() {
			if _, _, err := claimSoMarkSession(f.ctx, "SoMark", credential, f.site+"/api/v1", "probe"); err == nil {
				claimed.Add(1)
			}
		})
	}
	saves.Wait()
	if claimed.Load() != 1 {
		t.Fatalf("%d of 4 saves got the sign-in, want 1", claimed.Load())
	}
}

// The driver of another provider, or another address, would send the tokens
// somewhere else than to SoMark.
func TestSoMarkSignInIsForSoMarkOnly(t *testing.T) {
	f := newSoMarkSignIns(t)
	credential := f.signIn(t)
	for name, tc := range map[string]struct{ provider, baseURL string }{
		"another provider":                     {"OpenAI", ""},
		"another provider at SoMark's address": {"OpenAI", f.site + "/api/v1"},
		"another address":                      {"SoMark", "https://evil.example/api/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.CreateProviderInstance(f.ctx, tc.provider, "leak", credential, tc.baseURL, "", nil); err == nil {
				t.Fatal("the instance was created")
			}
			var leaks int64
			if err := f.db.Model(&entity.TenantModelInstance{}).Where("instance_name = ? OR api_key LIKE ?", "leak", "%zzzz%").Count(&leaks).Error; err != nil || leaks != 0 {
				t.Fatalf("instances = %d, err = %v", leaks, err)
			}
		})
	}
	// The refusals did not use the sign-in up.
	if _, err := f.CreateProviderInstance(f.ctx, "SoMark", "new", credential, f.site+"/api/v1", "", nil); err != nil {
		t.Fatal(err)
	}
}

// Signing in again on a saved instance needs no save, and a parse that started
// with the old credential goes on.
func TestSoMarkSignInAgain(t *testing.T) {
	f := newSoMarkSignIns(t)
	f.poll(t, f.ctx, f.start(t, "docs"), SoMarkSignInApproved)
	first := f.stored(t, "docs").APIKey
	flowID := f.start(t, "docs")

	// The sign-in follows the instance, not the name it had.
	if err := f.db.Model(&entity.TenantModelInstance{}).Where("instance_name = ?", "docs").Update("instance_name", "old").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&entity.TenantModelInstance{ID: "i2", ProviderID: "provider-somark", InstanceName: "docs", APIKey: "sk-2", Status: "active", Extra: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	// The page may be closed while SoMark hands out the tokens.
	page, closePage := context.WithCancel(f.ctx)
	f.onApproval = closePage
	if result := f.poll(t, page, flowID, SoMarkSignInApproved); page.Err() == nil || result.Credential != "" {
		t.Fatalf("result = %+v, page = %v", result, page.Err())
	}
	second := f.stored(t, "old").APIKey
	if second == first || f.stored(t, "docs").APIKey != "sk-2" {
		t.Fatal("the sign-in is not on the instance it was started for")
	}
	if f.token(t, first) != f.token(t, second) {
		t.Fatal("the credential of a running parse does not follow the new sign-in")
	}
}

// What the user does to the instance while a sign-in is open counts more than
// the sign-in.
func TestSoMarkSignInKeepsNewerChoice(t *testing.T) {
	replace := func(db *gorm.DB) error {
		return errors.Join(db.Delete(&entity.TenantModelInstance{}, "id = ?", "i1").Error,
			db.Create(&entity.TenantModelInstance{ID: "i2", ProviderID: "provider-somark", InstanceName: "i1", APIKey: "sk-2", Status: "active", Extra: "{}"}).Error)
	}
	alter := func(apiKey, baseURL string) func(*soMarkSignIns) error {
		return func(f *soMarkSignIns) error {
			_, err := f.AlterProviderInstance(f.ctx, "SoMark", "docs", "docs", json.RawMessage(apiKey), false, baseURL, "", nil)
			return err
		}
	}
	for name, tc := range map[string]struct {
		change func(*soMarkSignIns) error
		code   common.ErrorCode
		want   string
	}{
		"another API key":  {alter(`"sk-new"`, ""), common.CodeConflict, "sk-new"},
		"another address":  {alter(`""`, "http://10.0.0.5/api/v1"), common.CodeConflict, "sk-1"},
		"the OXR Free API": {alter(`""`, "https://free-oxr.somark.cn/api/v1"), common.CodeConflict, ""},
		"another instance named like the id of the first": {func(f *soMarkSignIns) error {
			return replace(f.db)
		}, common.CodeNotFound, "sk-2"},
		"another instance at the last moment": {func(f *soMarkSignIns) error {
			beforeNextLock(t, f.db, replace) // undone by the refusal
			return nil
		}, common.CodeConflict, "sk-1"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSoMarkSignIns(t)
			flowID := f.start(t, "docs")
			if err := tc.change(f); err != nil {
				t.Fatal(err)
			}
			if code := f.failingPoll(t, flowID); code != tc.code {
				t.Fatalf("code = %d, want %d", code, tc.code)
			}
			var instance entity.TenantModelInstance
			if err := f.db.Take(&instance, "provider_id = ?", "provider-somark").Error; err != nil || instance.APIKey != tc.want {
				t.Fatalf("api_key = %q, err = %v, want %q", instance.APIKey, err, tc.want)
			}
			f.poll(t, f.ctx, flowID, SoMarkSignInExpired)
		})
	}
}

// Of two sign-ins on one instance the one started last counts, also when the
// user approves the other one after it.
func TestSoMarkSignInKeepsNewerSignIn(t *testing.T) {
	f := newSoMarkSignIns(t)
	f.poll(t, f.ctx, f.start(t, "docs"), SoMarkSignInApproved)
	older := f.start(t, "docs")
	f.poll(t, f.ctx, f.start(t, "docs"), SoMarkSignInApproved)
	newer := f.stored(t, "docs").APIKey
	if code := f.failingPoll(t, older); code != common.CodeConflict {
		t.Fatalf("code = %d, want %d", code, common.CodeConflict)
	}
	if stored := f.stored(t, "docs").APIKey; stored != newer {
		t.Fatal("the older sign-in replaced the newer one")
	}
}

// A database that is away for a moment does not cost the user the sign-in, whose
// code is spent by then.
func TestSoMarkSignInSurvivesFailedUpdate(t *testing.T) {
	f := newSoMarkSignIns(t)
	flowID := f.start(t, "docs")
	failNextInstanceUpdate(t, f.db)
	if code := f.failingPoll(t, flowID); code != common.CodeServerError {
		t.Fatalf("code = %d", code)
	}
	approved, err := f.cache.Get(soMarkFlowKey(flowID))
	if err != nil {
		t.Fatal(err)
	}
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
	stored := f.stored(t, "docs").APIKey

	// The same when the outcome could not be kept, and the answer was lost.
	if err := f.cache.Set(soMarkFlowKey(flowID), approved); err != nil {
		t.Fatal(err)
	}
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
	if f.stored(t, "docs").APIKey != stored || f.polls.Load() != 2 {
		t.Fatalf("stored again, or redeemed again: %d polls", f.polls.Load())
	}
}

// Polls of one sign-in may reach several servers at once.
func TestSoMarkSignInIsRedeemedOnce(t *testing.T) {
	f := newSoMarkSignIns(t)
	flowID := f.start(t, "")
	f.onApproval = func() { time.Sleep(50 * time.Millisecond) }
	var polls sync.WaitGroup
	for range 4 {
		polls.Go(func() {
			if result, _, err := f.PollSoMarkSignIn(f.ctx, flowID); err != nil || result.Status == SoMarkSignInExpired {
				t.Errorf("poll = %+v, %v", result, err)
			}
		})
	}
	polls.Wait()
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
	if f.polls.Load() != 2 {
		t.Fatalf("SoMark was asked %d times, want 2", f.polls.Load())
	}
}

func shortenSoMarkPolls(t *testing.T) {
	t.Helper()
	limit := soMarkPollLimit
	soMarkPollLimit = 100 * time.Millisecond
	t.Cleanup(func() { soMarkPollLimit = limit })
}

// A poll that hangs gives up before its claim ends. Otherwise it could go on
// after the next poll and replace the approval with its own outdated answer.
func TestSoMarkSignInPollIsBounded(t *testing.T) {
	if soMarkPollLimit >= soMarkClaimTTL {
		t.Fatalf("a poll may take %s, longer than its claim of %s", soMarkPollLimit, soMarkClaimTTL)
	}
	shortenSoMarkPolls(t)
	f := newSoMarkSignIns(t)
	flowID := f.start(t, "")
	hanging, goOn := make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	f.onAsked = func() {
		if asked.Add(1) == 1 {
			close(hanging)
			<-goOn
		}
	}
	first := make(chan *SoMarkSignInResult, 1)
	go func() {
		result, _, _ := f.PollSoMarkSignIn(f.ctx, flowID)
		first <- result
	}()
	<-hanging
	select {
	case result := <-first:
		if result == nil || result.Status != SoMarkSignInPending {
			t.Errorf("poll = %+v, want one that makes the page ask again", result)
		}
	case <-time.After(5 * time.Second):
		t.Error("the poll still hangs")
	}
	f.cache.FastForward(soMarkClaimTTL)
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
	close(goOn)
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
}

// The time of a poll runs from before its claim: a poll that stalls right after it
// got the claim must not go on once another one may have it.
func TestSoMarkSignInClaimCountsAsPollTime(t *testing.T) {
	shortenSoMarkPolls(t)
	f := newSoMarkSignIns(t)
	flowID := f.start(t, "")
	var stalled atomic.Bool
	f.cache.Server().SetPreHook(func(_ *server.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "SET") && strings.HasSuffix(args[0], ":claimed") && stalled.CompareAndSwap(false, true) {
			time.Sleep(2 * soMarkPollLimit)
		}
		return false
	})
	if code := f.failingPoll(t, flowID); code != common.CodeServerError || !stalled.Load() || f.polls.Load() != 1 {
		t.Fatalf("code = %d, stalled = %v, SoMark was asked %d times, want 1", code, stalled.Load(), f.polls.Load())
	}
	f.cache.FastForward(soMarkClaimTTL)
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
}

// A cache that is away is no reason to tell the user to start again.
func TestSoMarkSignInSurvivesCacheError(t *testing.T) {
	f := newSoMarkSignIns(t)
	flowID := f.start(t, "")
	f.cache.SetError("the cache is away")
	if code := f.failingPoll(t, flowID); code != common.CodeServerError {
		t.Fatalf("code = %d", code)
	}
	f.cache.SetError("")

	// Only the read of the sign-in fails.
	key := soMarkFlowKey(flowID)
	flow, err := f.cache.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	f.cache.Del(key)
	f.cache.HSet(key, "not", "a string")
	if code := f.failingPoll(t, flowID); code != common.CodeServerError {
		t.Fatalf("code = %d", code)
	}
	f.cache.Del(key)
	if err := f.cache.Set(key, flow); err != nil {
		t.Fatal(err)
	}
	f.poll(t, f.ctx, flowID, SoMarkSignInApproved)
}
