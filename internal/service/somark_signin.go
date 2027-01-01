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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func init() { common.SoMarkSessionToken = soMarkSessionToken }

const (
	// soMarkRenewBefore renews an access token this long before it expires, so a
	// request never leaves with a token about to lapse.
	soMarkRenewBefore = time.Minute
	// soMarkUnsavedTTL is how long the server keeps an approved sign-in for an
	// instance that is not saved yet.
	soMarkUnsavedTTL = time.Hour
	// soMarkClaimTTL outlasts soMarkPollLimit, so it only matters when the server
	// stops during a poll.
	soMarkClaimTTL = 2 * time.Minute
	// soMarkApprovedTTL is how long an approved flow is kept at least, for the
	// polls that repeat a failed step or a lost answer.
	soMarkApprovedTTL = 5 * time.Minute
)

// soMarkPollLimit bounds what a poll does while it holds a flow. It is a
// variable only so tests can shorten it.
var soMarkPollLimit = 90 * time.Second

// soMarkProvider is the name of the provider in llm_factories.
const soMarkProvider = "SoMark"

// soMarkStore is a variable only so tests can use a store of their own.
var soMarkStore = kvrocks.Get

// soMarkRenewLocks holds a chan struct{} per instance, which serializes its
// renewals in this process; the row lock does it across processes. A refresh
// token works once, and using it twice revokes the session.
var soMarkRenewLocks sync.Map

func soMarkTokenFresh(session *common.SoMarkSession) bool {
	return time.Now().Add(soMarkRenewBefore).Unix() < session.AccessExpiresAt
}

// soMarkSessionToken returns a usable access token for a request to requestURL.
// The credential may be older than the one the instance stores by now, as a
// parse keeps the one it started with: the stored session counts.
func soMarkSessionToken(ctx context.Context, credential, requestURL string) (string, error) {
	held, saved := common.ParseSoMarkSession(credential)
	if !saved {
		return unsavedSoMarkToken(ctx, credential, requestURL)
	}
	session, err := storedSoMarkSession(dao.DB.WithContext(ctx), held)
	if err == nil {
		err = soMarkCheckOrigin(session, requestURL)
	}
	if err != nil {
		return "", err
	}
	if soMarkTokenFresh(session) {
		return session.AccessToken, nil
	}
	return renewSoMarkToken(ctx, held, requestURL)
}

// unsavedSoMarkToken is soMarkSessionToken for a sign-in that has no instance yet.
func unsavedSoMarkToken(ctx context.Context, credential, requestURL string) (string, error) {
	session, err := unsavedSoMarkSession(ctx, credential)
	if err != nil {
		return "", err
	}
	if err := soMarkCheckOrigin(session, requestURL); err != nil {
		return "", err
	}
	if !soMarkTokenFresh(session) {
		return "", common.ErrSoMarkSignInAgain
	}
	return session.AccessToken, nil
}

// renewSoMarkToken renews the session that held names, one caller at a time.
func renewSoMarkToken(ctx context.Context, held *common.SoMarkSession, requestURL string) (string, error) {
	lock, _ := soMarkRenewLocks.LoadOrStore(held.InstanceID, make(chan struct{}, 1))
	turn := lock.(chan struct{})
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// The old refresh token is spent once SoMark answers, so from then on a caller
	// that stops waiting must not keep the new one from being stored.
	detached := context.WithoutCancel(ctx)
	var session *common.SoMarkSession
	err := dao.DB.WithContext(detached).Transaction(func(tx *gorm.DB) (err error) {
		// While this caller waited, the user may have signed in to another site,
		// or another caller may have renewed.
		if session, err = storedSoMarkSession(tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}), held); err != nil {
			return err
		}
		if err = soMarkCheckOrigin(session, requestURL); err != nil || soMarkTokenFresh(session) {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if session, err = rotateSoMarkSession(detached, session); err != nil {
			return err
		}
		return dao.NewTenantModelInstanceDAO().UpdateByID(detached, tx, held.InstanceID, map[string]interface{}{"api_key": session.Credential()})
	})
	if err != nil {
		return "", err
	}
	return session.AccessToken, nil
}

// soMarkRotation is a renewed session and the refresh token it was renewed with.
// It is kept in the cache in case the instance cannot be updated: Spent works
// only once, so the next renewal has to go on from Session.
type soMarkRotation struct {
	Spent   string               `json:"spent"`
	Session common.SoMarkSession `json:"session"`
}

func soMarkRotationKey(sessionID string) string { return "somark_signin_rotation:" + sessionID }

// rotateSoMarkSession returns stored with new tokens.
func rotateSoMarkSession(ctx context.Context, stored *common.SoMarkSession) (*common.SoMarkSession, error) {
	store, key := soMarkStore(), soMarkRotationKey(stored.ID)
	next := *stored
	var kept soMarkRotation
	if store != nil && store.GetObj(ctx, key, &kept) && kept.Spent == stored.RefreshToken {
		next = kept.Session
		if soMarkTokenFresh(&next) {
			return &next, nil
		}
	}
	renewed, err := common.SoMarkRefresh(ctx, common.SoMarkHTTPClient(), next.AuthOrigin, next.ClientID, next.RefreshToken)
	if err != nil {
		return nil, err
	}
	next.AccessToken, next.RefreshToken = renewed.AccessToken, renewed.RefreshToken
	next.AccessExpiresAt = renewed.AccessExpiresAt.Unix()
	if store != nil {
		store.SetObj(ctx, key, soMarkRotation{Spent: stored.RefreshToken, Session: next},
			max(time.Until(time.Unix(next.SessionExpiresAt, 0)), time.Hour))
	}
	return &next, nil
}

// storedSoMarkSession reads the session that the instance of held stores now.
func storedSoMarkSession(db *gorm.DB, held *common.SoMarkSession) (*common.SoMarkSession, error) {
	var instance entity.TenantModelInstance
	if err := db.Take(&instance, "id = ?", held.InstanceID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.ErrSoMarkSignInAgain
		}
		return nil, fmt.Errorf("SoMark sign-in: %w", err)
	}
	session, ok := common.ParseSoMarkSession(string(instance.APIKey))
	if !ok || session.ID != held.ID {
		return nil, common.ErrSoMarkSignInAgain
	}
	return session, nil
}

func soMarkCheckOrigin(session *common.SoMarkSession, requestURL string) error {
	if !common.SoMarkSameOrigin(requestURL, session.APIBase) {
		return fmt.Errorf("%w: it belongs to %s, so set that as the Base URL", common.ErrSoMarkSignInAgain, session.APIBase)
	}
	return nil
}

// soMarkUnsaved is an approved sign-in whose instance is not saved yet.
type soMarkUnsaved struct {
	UserID  string               `json:"user_id"`
	Session common.SoMarkSession `json:"session"`
}

func soMarkUnsavedKey(sessionID string) string { return "somark_signin_session:" + sessionID }

// unsavedSoMarkSession returns the sign-in a credential from the settings page
// names, for the user who made it.
func unsavedSoMarkSession(ctx context.Context, credential string) (*common.SoMarkSession, error) {
	var unsaved soMarkUnsaved
	store := soMarkStore()
	if store == nil || !store.GetObj(ctx, soMarkUnsavedKey(strings.TrimPrefix(credential, common.SoMarkSessionPrefix)), &unsaved) ||
		unsaved.UserID != strings.TrimSpace(permission.UserIDFromContext(ctx)) {
		return nil, common.ErrSoMarkSignInAgain
	}
	return &unsaved.Session, nil
}

// claimSoMarkSession turns the credential the settings page got for a sign-in
// into the one to store with the new instance. settle is to be called with
// whether the instance was stored. Any other API key is returned as it is.
//
// Only a SoMark instance gets a sign-in, and only for the site that issued it:
// any other driver or address would send the tokens elsewhere.
func claimSoMarkSession(ctx context.Context, providerName, apiKey, baseURL, instanceID string) (credential string, settle func(stored bool), err error) {
	if !strings.HasPrefix(apiKey, common.SoMarkSessionPrefix) {
		return apiKey, func(bool) {}, nil
	}
	if !strings.EqualFold(providerName, soMarkProvider) {
		return "", nil, errors.New("a SoMark sign-in works for SoMark instances only")
	}
	session, err := unsavedSoMarkSession(ctx, apiKey)
	if err != nil {
		return "", nil, err
	}
	if baseURL != "" {
		if err := soMarkCheckOrigin(session, baseURL); err != nil {
			return "", nil, err
		}
	}
	store, key := soMarkStore(), soMarkUnsavedKey(session.ID)
	claim := key + ":claimed"
	// Two instances with one refresh token would revoke the sign-in.
	if claimed, err := store.SetNX(ctx, claim, instanceID, soMarkUnsavedTTL); err != nil || !claimed {
		return "", nil, common.ErrSoMarkSignInAgain
	}
	settle = func(stored bool) {
		ctx := context.WithoutCancel(ctx)
		if stored {
			store.Delete(ctx, key)
		} else {
			store.Delete(ctx, claim)
		}
	}
	// The page knows the old id; the new one never leaves the server.
	session.ID, session.InstanceID = common.GenerateUUID(), instanceID
	return session.Credential(), settle, nil
}

// SoMark sign-in states, as the settings page sees them.
const (
	SoMarkSignInPending  = "pending"
	SoMarkSignInApproved = "approved"
	SoMarkSignInDenied   = "denied"
	SoMarkSignInExpired  = "expired"
)

// StartSoMarkSignInRequest starts a sign-in. With ProviderName and
// InstanceName the sign-in is stored on that saved instance once approved;
// without them the caller gets a credential to save with a new instance.
type StartSoMarkSignInRequest struct {
	Site         string `json:"site"`
	PageOrigin   string `json:"page_origin"`
	ProviderName string `json:"provider_name"`
	InstanceName string `json:"instance_name"`
}

// StartSoMarkSignInResponse says which page to open.
type StartSoMarkSignInResponse struct {
	FlowID           string `json:"flow_id"`
	AuthorizationURL string `json:"authorization_url"`
	VerificationCode string `json:"verification_code"`
	ExpiresIn        int    `json:"expires_in"`
	Interval         int    `json:"interval"`
}

// SoMarkSignInResult is the state of a sign-in. Credential stands in for the
// API key of a new instance; it names a session and holds no token. A saved
// instance needs none, as the server has stored the sign-in on it.
type SoMarkSignInResult struct {
	Status      string `json:"status"`
	Credential  string `json:"credential,omitempty"`
	BaseURL     string `json:"base_url,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
}

type soMarkFlow struct {
	UserID     string            `json:"user_id"`
	Site       common.SoMarkSite `json:"site"`
	DeviceCode string            `json:"device_code"`
	// InstanceID is the saved instance the sign-in is for, if any. Its name may
	// change or move to another instance before the user has decided.
	InstanceID string `json:"instance_id,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
	// Authentication is the soMarkAuthentication of the instance at the start. If
	// it changes meanwhile, the user has chosen something newer than this sign-in.
	Authentication string `json:"authentication,omitempty"`
	ExpiresAt      int64  `json:"expires_at"`
	// Session is an approved sign-in that is not in its place yet.
	Session *common.SoMarkSession `json:"session,omitempty"`
	Result  *SoMarkSignInResult   `json:"result,omitempty"`
}

func soMarkFlowKey(flowID string) string { return "somark_signin_flow:" + flowID }

// StartSoMarkSignIn asks SoMark for an approval page for the current user.
func (m *ModelProviderService) StartSoMarkSignIn(ctx context.Context, req *StartSoMarkSignInRequest) (*StartSoMarkSignInResponse, common.ErrorCode, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return nil, common.CodeUnauthorized, permission.ErrUnauthenticated
	}
	flow := soMarkFlow{UserID: userID}
	if req.InstanceName != "" {
		instance, code, err := m.soMarkInstance(ctx, req.ProviderName, req.InstanceName)
		if err != nil {
			return nil, code, err
		}
		flow.InstanceID, flow.ProviderID = instance.ID, instance.ProviderID
		flow.Authentication = soMarkAuthentication(instance)
	}
	site, err := common.SoMarkSiteFor(req.Site)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	store := soMarkStore()
	if store == nil {
		return nil, common.CodeServerError, fmt.Errorf("not connected Redis client on the server")
	}

	flowID := common.GenerateUUID()
	approval, err := common.SoMarkStartSignIn(ctx, common.SoMarkHTTPClient(), site, common.SoMarkCallbackURL(req.PageOrigin), flowID)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	flow.Site, flow.DeviceCode = site, approval.DeviceCode
	flow.ExpiresAt = time.Now().Add(approval.ExpiresIn).Unix()
	if !store.SetObj(ctx, soMarkFlowKey(flowID), flow, approval.ExpiresIn) {
		return nil, common.CodeServerError, fmt.Errorf("failed to start the SoMark sign-in")
	}
	return &StartSoMarkSignInResponse{
		FlowID:           flowID,
		AuthorizationURL: approval.PageURL,
		VerificationCode: approval.VerificationCode,
		ExpiresIn:        int(approval.ExpiresIn / time.Second),
		Interval:         int(approval.Interval / time.Second),
	}, common.CodeSuccess, nil
}

// PollSoMarkSignIn reports whether the user has decided, and on approval stores
// the session.
func (m *ModelProviderService) PollSoMarkSignIn(ctx context.Context, flowID string) (*SoMarkSignInResult, common.ErrorCode, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return nil, common.CodeUnauthorized, permission.ErrUnauthenticated
	}
	store := soMarkStore()
	if store == nil {
		return nil, common.CodeServerError, fmt.Errorf("not connected Redis client on the server")
	}

	// A page that is closed meanwhile must not keep the sign-in from being stored.
	// The time starts before the claim does, so that it is over first.
	detached := context.WithoutCancel(ctx)
	ctx, cancel := context.WithTimeout(detached, soMarkPollLimit)
	defer cancel()

	// An approval can be redeemed once, so one poll at a time does it, on
	// whichever server it arrives. The page asks again after "pending".
	claim, owner := soMarkFlowKey(flowID)+":claimed", common.GenerateUUID()
	claimed, err := store.SetNX(ctx, claim, owner, soMarkClaimTTL)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if !claimed {
		return &SoMarkSignInResult{Status: SoMarkSignInPending}, common.CodeSuccess, nil
	}
	defer func() { _, _ = store.DeleteIfEqual(detached, claim, owner) }()

	raw, err := store.Get(ctx, soMarkFlowKey(flowID))
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("SoMark sign-in: %w", err)
	}
	var flow soMarkFlow
	if raw == "" || json.Unmarshal([]byte(raw), &flow) != nil || flow.UserID != userID {
		return &SoMarkSignInResult{Status: SoMarkSignInExpired}, common.CodeSuccess, nil
	}
	if flow.Result == nil {
		if code, err := m.advanceSoMarkFlow(ctx, store, flowID, &flow); err != nil {
			return nil, code, err
		}
	}
	if flow.Result == nil {
		return &SoMarkSignInResult{Status: SoMarkSignInPending}, common.CodeSuccess, nil
	}
	return flow.Result, common.CodeSuccess, nil
}

// advanceSoMarkFlow redeems the approval, if there is one, and puts the sign-in
// in its place. The flow is kept after each step: when a later one fails, the
// next poll goes on from there and does not redeem the spent code again.
func (m *ModelProviderService) advanceSoMarkFlow(ctx context.Context, store *kvrocks.Client, flowID string, flow *soMarkFlow) (common.ErrorCode, error) {
	keep := func() {
		store.SetObj(ctx, soMarkFlowKey(flowID), flow, max(time.Until(time.Unix(flow.ExpiresAt, 0)), soMarkApprovedTTL))
	}
	if flow.Session == nil {
		tokens, err := common.SoMarkRedeem(ctx, common.SoMarkHTTPClient(), flow.Site, flow.DeviceCode)
		switch {
		case errors.Is(err, common.ErrSoMarkPending):
			return common.CodeSuccess, nil
		case errors.Is(err, common.ErrSoMarkDenied):
			flow.Result = &SoMarkSignInResult{Status: SoMarkSignInDenied}
		case errors.Is(err, common.ErrSoMarkExpired):
			flow.Result = &SoMarkSignInResult{Status: SoMarkSignInExpired}
		case err != nil:
			return common.CodeServerError, err
		default:
			flow.Session = newSoMarkSession(flow, tokens)
		}
		keep()
	}
	if flow.Session == nil {
		return common.CodeSuccess, nil
	}
	result, code, err := m.placeSoMarkSession(ctx, store, flow)
	if err != nil {
		if code != common.CodeServerError {
			// Asking again would not change this answer.
			store.Delete(ctx, soMarkFlowKey(flowID))
		}
		return code, err
	}
	flow.Session, flow.Result = nil, result
	keep()
	return common.CodeSuccess, nil
}

func newSoMarkSession(flow *soMarkFlow, tokens *common.SoMarkTokens) *common.SoMarkSession {
	return &common.SoMarkSession{
		ID:               common.GenerateUUID(),
		SignInID:         common.GenerateUUID(),
		InstanceID:       flow.InstanceID,
		ClientID:         common.SoMarkClientID(),
		AuthOrigin:       flow.Site.AuthOrigin,
		APIBase:          tokens.APIBase,
		AccessToken:      tokens.AccessToken,
		RefreshToken:     tokens.RefreshToken,
		ProjectName:      tokens.ProjectName,
		AccessExpiresAt:  tokens.AccessExpiresAt.Unix(),
		SessionExpiresAt: tokens.SessionExpiresAt.Unix(),
	}
}

// placeSoMarkSession puts an approved sign-in where it belongs: on the saved
// instance the flow was started for, or in the cache until there is one.
func (m *ModelProviderService) placeSoMarkSession(ctx context.Context, store *kvrocks.Client, flow *soMarkFlow) (*SoMarkSignInResult, common.ErrorCode, error) {
	session := *flow.Session
	result := &SoMarkSignInResult{Status: SoMarkSignInApproved, BaseURL: session.APIBase, ProjectName: session.ProjectName}
	if flow.InstanceID == "" {
		if !store.SetObj(ctx, soMarkUnsavedKey(session.ID), soMarkUnsaved{UserID: flow.UserID, Session: session}, soMarkUnsavedTTL) {
			return nil, common.CodeServerError, fmt.Errorf("failed to keep the SoMark sign-in")
		}
		result.Credential = common.SoMarkSessionPrefix + session.ID
		return result, common.CodeSuccess, nil
	}

	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx,
		permission.ResourceRef{Kind: permission.ResourceKindModelInstance, ID: flow.InstanceID}, permission.OperationUpdate); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}
	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return m.signInstanceIn(ctx, tx, flow, session)
	})
	if errors.Is(err, errSoMarkInstanceChanged) {
		return nil, common.CodeConflict, err
	}
	if err != nil {
		return nil, common.CodeServerError, err
	}
	return result, common.CodeSuccess, nil
}

var errSoMarkInstanceChanged = errors.New("the instance was changed after this SoMark sign-in started, so the sign-in was not saved; sign in again to use it")

// signInstanceIn stores session on the instance of flow, together with the
// address it belongs to. The row stays locked in between, so neither a save nor
// a renewal can mix with it.
func (m *ModelProviderService) signInstanceIn(ctx context.Context, tx *gorm.DB, flow *soMarkFlow, session common.SoMarkSession) error {
	var instance entity.TenantModelInstance
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&instance, "id = ? AND provider_id = ?", flow.InstanceID, flow.ProviderID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errSoMarkInstanceChanged
	}
	if err != nil {
		return err
	}
	if existing, ok := common.ParseSoMarkSession(string(instance.APIKey)); ok {
		if existing.SignInID == session.SignInID {
			return nil // an earlier poll stored it, and its answer was lost
		}
		// Signing in again keeps the session id, so a running parse goes on.
		session.ID = existing.ID
	}
	if soMarkAuthentication(&instance) != flow.Authentication {
		return errSoMarkInstanceChanged
	}
	extra := map[string]any{}
	if instance.Extra != "" {
		if err := json.Unmarshal([]byte(instance.Extra), &extra); err != nil {
			return err
		}
	}
	extra["base_url"] = session.APIBase
	encoded, err := json.Marshal(extra)
	if err != nil {
		return err
	}
	return m.modelInstanceDAO.UpdateByID(ctx, tx, instance.ID,
		map[string]interface{}{"api_key": session.Credential(), "extra": string(encoded)})
}

// soMarkAuthentication identifies the credential and address of an instance. A
// renewal leaves it as it is, and it does not reveal the credential.
func soMarkAuthentication(instance *entity.TenantModelInstance) string {
	credential := string(instance.APIKey)
	if session, ok := common.ParseSoMarkSession(credential); ok {
		credential = session.SignInID
	}
	sum := sha256.Sum256([]byte(credential + "\n" + soMarkBaseURL(instance)))
	return hex.EncodeToString(sum[:])
}

// soMarkBaseURL is the address saved with an instance.
func soMarkBaseURL(instance *entity.TenantModelInstance) string {
	var extra struct {
		BaseURL string `json:"base_url"`
	}
	_ = json.Unmarshal([]byte(instance.Extra), &extra)
	return extra.BaseURL
}

// soMarkCredentialFor returns the credential to save with baseURL on an instance
// that is about to hold credential.
func soMarkCredentialFor(providerName, baseURL, credential string) (string, error) {
	if !strings.EqualFold(providerName, soMarkProvider) || baseURL == "" {
		return credential, nil
	}
	if common.SoMarkIsOXR(baseURL) {
		// The OXR Free API takes no credential, so none is kept for it.
		return "", nil
	}
	if session, ok := common.ParseSoMarkSession(credential); ok {
		return credential, soMarkCheckOrigin(session, baseURL)
	}
	return credential, nil
}

// How a saved SoMark instance is authenticated.
const (
	SoMarkAuthBySignIn = "sign_in"
	SoMarkAuthByAPIKey = "api_key"
	SoMarkAuthNone     = "none"
	// SoMarkAuthOXR is the OXR Free API, which takes no credential.
	SoMarkAuthOXR = "oxr"
)

// SoMarkAuthStatus tells the settings page how a saved instance is
// authenticated; the stored credential itself is only ever shown masked.
type SoMarkAuthStatus struct {
	Method      string `json:"method"`
	ProjectName string `json:"project_name,omitempty"`
	BaseURL     string `json:"base_url,omitempty"`
	// ExpiresAt is when the sign-in ends, in Unix seconds; 0 once it is over.
	ExpiresAt int64 `json:"expires_at,omitempty"`
}

// SoMarkInstanceAuthStatus reports how a saved instance is authenticated.
func (m *ModelProviderService) SoMarkInstanceAuthStatus(ctx context.Context, providerName, instanceName string) (*SoMarkAuthStatus, common.ErrorCode, error) {
	instance, code, err := m.soMarkInstance(ctx, providerName, instanceName)
	if err != nil {
		return nil, code, err
	}
	// The address decides first: a credential saved with this one is never sent.
	if oxr := common.SoMarkOXRBaseURL(soMarkBaseURL(instance)); oxr != "" {
		return &SoMarkAuthStatus{Method: SoMarkAuthOXR, BaseURL: oxr}, common.CodeSuccess, nil
	}
	if !strings.HasPrefix(string(instance.APIKey), common.SoMarkSessionPrefix) {
		method := SoMarkAuthByAPIKey
		if instance.APIKey == "" {
			method = SoMarkAuthNone
		}
		return &SoMarkAuthStatus{Method: method}, common.CodeSuccess, nil
	}
	status := &SoMarkAuthStatus{Method: SoMarkAuthBySignIn}
	session, ok := common.ParseSoMarkSession(string(instance.APIKey))
	if !ok {
		return status, common.CodeSuccess, nil
	}
	status.ProjectName, status.BaseURL = session.ProjectName, session.APIBase
	if session.SessionExpiresAt > time.Now().Unix() {
		status.ExpiresAt = session.SessionExpiresAt
	}
	return status, common.CodeSuccess, nil
}

// soMarkInstance returns a saved SoMark instance the current user may change.
func (m *ModelProviderService) soMarkInstance(ctx context.Context, providerName, instanceName string) (*entity.TenantModelInstance, common.ErrorCode, error) {
	provider, instance, code, err := m.resolveAuthorizedInstance(ctx, providerName, instanceName, permission.OperationUpdate)
	if err != nil {
		return nil, code, err
	}
	if !strings.EqualFold(provider.ProviderName, soMarkProvider) {
		return nil, common.CodeArgumentError, fmt.Errorf("instance %q is not a SoMark instance", instanceName)
	}
	return instance, common.CodeSuccess, nil
}
