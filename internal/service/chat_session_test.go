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
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/service/historycodec"

	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// Fake implementations
// ---------------------------------------------------------------------------

type fakeSessionStore struct {
	mu            sync.Mutex
	sessions      map[string]*entity.ChatSession
	dialogs       map[string]*entity.Chat
	dialogExists  map[string]bool  // key: tenantID|chatID
	chatACLs      map[string]int32 // key: userID|chatID
	getByIDErr    error
	createErr     error
	updateByIDErr error
	getDialogErr  error
	scopeCalls    int
	filteredRefs  []permission.ResourceRef
	// record calls
	createCalled []*entity.ChatSession
	updateCalled []struct {
		id      string
		updates map[string]interface{}
	}
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{
		sessions:     make(map[string]*entity.ChatSession),
		dialogs:      make(map[string]*entity.Chat),
		dialogExists: make(map[string]bool),
		chatACLs:     make(map[string]int32),
	}
}

func (f *fakeSessionStore) GetByID(ctx context.Context, db *gorm.DB, id string, options ...historycodec.ConversationHistoryOptions) (*entity.ChatSession, error) {
	if f.getByIDErr != nil {
		return nil, f.getByIDErr
	}
	s, ok := f.sessions[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	clone := *s
	return &clone, nil
}

func (f *fakeSessionStore) GetBySessionIDAndChatID(ctx context.Context, db *gorm.DB, sessionID, chatID string, options ...historycodec.ConversationHistoryOptions) (*entity.ChatSession, error) {
	s, err := f.GetByID(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	if s.DialogID != chatID {
		return nil, gorm.ErrRecordNotFound
	}
	return s, nil
}

func (f *fakeSessionStore) Create(ctx context.Context, db *gorm.DB, conv *entity.ChatSession) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	clone := *conv
	f.sessions[conv.ID] = &clone
	f.createCalled = append(f.createCalled, conv)
	return nil
}

func (f *fakeSessionStore) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updateByIDErr != nil {
		return f.updateByIDErr
	}
	s, ok := f.sessions[id]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	if history, ok := updates["history_update"].(ConversationHistoryUpdate); ok {
		messages := parseMessages(s.Message)
		if history.DeleteMessageID != "" {
			for i, message := range messages {
				if stringValue(message["id"]) != history.DeleteMessageID {
					continue
				}
				end := i + 1
				if end < len(messages) && stringValue(messages[end]["role"]) == "assistant" && stringValue(messages[end]["id"]) == history.DeleteMessageID {
					end++
				}
				messages = append(messages[:i], messages[end:]...)
				break
			}
		} else if history.FeedbackMessageID != "" {
			for _, message := range messages {
				if stringValue(message["id"]) == history.FeedbackMessageID && stringValue(message["role"]) == "assistant" {
					message["thumbup"] = history.Feedback["thumb_up"]
					if feedback, ok := history.Feedback["feedback"]; ok {
						if feedback == nil {
							delete(message, "feedback")
						} else {
							message["feedback"] = feedback
						}
					}
				}
			}
		} else if history.Message != nil {
			messages = append(messages, history.Message)
		}
		updates["message"], _ = json.Marshal(messages)
		delete(updates, "history_update")
	}
	f.updateCalled = append(f.updateCalled, struct {
		id      string
		updates map[string]interface{}
	}{id, updates})
	for k, v := range updates {
		switch k {
		case "name":
			if str, ok := v.(string); ok {
				s.Name = &str
			}
		case "message":
			if raw, ok := v.([]byte); ok {
				s.Message = append(json.RawMessage(nil), raw...)
			}
		}
	}
	return nil
}

func (f *fakeSessionStore) DeleteByID(ctx context.Context, db *gorm.DB, id string) error {
	delete(f.sessions, id)
	return nil
}

func (f *fakeSessionStore) ListByResourceIDs(_ context.Context, _ *gorm.DB, chatID string, sessionIDs []string, sessionID, name, sessionUserID string, _ []dao.OrderTerm, _, pageSize int, _ ...historycodec.ConversationHistoryOptions) ([]*entity.ChatSession, int64, error) {
	allowedIDs := make(map[string]struct{}, len(sessionIDs))
	for _, id := range sessionIDs {
		allowedIDs[id] = struct{}{}
	}
	var result []*entity.ChatSession
	for _, s := range f.sessions {
		if s.DialogID != chatID {
			continue
		}
		if _, ok := allowedIDs[s.ID]; sessionIDs != nil && !ok {
			continue
		}
		if sessionID != "" && s.ID != sessionID {
			continue
		}
		if sessionUserID != "" && (s.UserID == nil || *s.UserID != sessionUserID) {
			continue
		}
		if name != "" {
			var sessionName string
			if s.Name != nil {
				sessionName = *s.Name
			}
			if sessionName != name {
				continue
			}
		}
		result = append(result, s)
	}
	total := int64(len(result))
	if pageSize == 0 {
		result = []*entity.ChatSession{}
	}
	return result, total, nil
}

func (f *fakeSessionStore) GetDialogByID(ctx context.Context, db *gorm.DB, chatID string) (*entity.Chat, error) {
	if f.getDialogErr != nil {
		return nil, f.getDialogErr
	}
	d, ok := f.dialogs[chatID]
	if !ok {
		return nil, errors.New("dialog not found")
	}
	return d, nil
}

func (f *fakeSessionStore) CheckResource(ctx context.Context, ref permission.ResourceRef, operation permission.Operation) error {
	userID := permission.UserIDFromContext(ctx)
	chatID := ref.ID
	var session *entity.ChatSession
	if ref.Kind == permission.ResourceKindChatSession {
		var exists bool
		session, exists = f.sessions[ref.ID]
		if !exists {
			return permission.ErrResourceNotFound
		}
		chatID = session.DialogID
	} else if ref.Kind != permission.ResourceKindChat {
		return permission.ErrResourceNotFound
	}

	ownerIDs := make([]string, 0, 1)
	for key := range f.dialogExists {
		ownerID, id, ok := strings.Cut(key, "|")
		if ok && id == chatID {
			ownerIDs = append(ownerIDs, ownerID)
		}
	}
	if len(ownerIDs) == 0 {
		return permission.ErrResourceNotFound
	}

	member := false
	owner := false
	for _, ownerID := range ownerIDs {
		if ownerID == userID {
			owner = true
			member = true
			break
		}
		member = true // The fixture's dialogExists entry represents tenant visibility.
	}
	if !member {
		return permission.ErrPermissionDenied
	}

	if ref.Kind == permission.ResourceKindChat {
		if (operation == permission.OperationUpdate || operation == permission.OperationDelete) && !owner {
			return permission.ErrPermissionDenied
		}
		return nil
	}

	if operation == permission.OperationRead {
		return nil
	}
	if owner || (session.UserID != nil && *session.UserID == userID) {
		return nil
	}
	return permission.ErrPermissionDenied
}

func (f *fakeSessionStore) CheckFeature(context.Context, permission.Feature, permission.Action) error {
	return nil
}

func (f *fakeSessionStore) CheckTenant(ctx context.Context, tenantID string, requirement permission.TenantRequirement) error {
	if requirement == permission.TenantOwner && permission.UserIDFromContext(ctx) == tenantID {
		return nil
	}
	return permission.ErrPermissionDenied
}

func (f *fakeSessionStore) CheckResourcePermission(ctx context.Context, ref permission.ResourceRef, required int32) error {
	if ref.Kind == permission.ResourceKindChat {
		if granted, ok := f.chatACLs[permission.UserIDFromContext(ctx)+"|"+ref.ID]; ok {
			var implies int32
			switch required {
			case permission.ResourcePermissionRead:
				implies = permission.ResourcePermissionRead | permission.ResourcePermissionWrite | permission.ResourcePermissionManage | permission.ResourcePermissionOwner
			case permission.ResourcePermissionWrite:
				implies = permission.ResourcePermissionWrite | permission.ResourcePermissionManage | permission.ResourcePermissionOwner
			case permission.ResourcePermissionManage:
				implies = permission.ResourcePermissionManage | permission.ResourcePermissionOwner
			case permission.ResourcePermissionOwner:
				implies = permission.ResourcePermissionOwner
			default:
				return permission.ErrInvalidPermission
			}
			if granted&implies != 0 {
				return nil
			}
			return permission.ErrPermissionDenied
		}
	}
	operation := permission.OperationRead
	switch required {
	case permission.ResourcePermissionRead:
		operation = permission.OperationRead
	case permission.ResourcePermissionWrite:
		operation = permission.OperationUpdate
	case permission.ResourcePermissionManage:
		operation = permission.OperationDelete
	default:
		return permission.ErrInvalidPermission
	}
	return f.CheckResource(ctx, ref, operation)
}

func (f *fakeSessionStore) Scope(ctx context.Context, query permission.ScopeQuery) (permission.Scope, error) {
	f.scopeCalls++
	if query.Kind != permission.ResourceKindChatSession || query.Parent.Kind != permission.ResourceKindChat {
		return permission.Scope{}, permission.ErrInvalidPermission
	}
	if query.Entry != nil {
		if err := f.CheckResource(ctx, *query.Entry, query.EntryOp); err != nil {
			return permission.Scope{}, err
		}
	}
	ids := make([]string, 0)
	for _, session := range f.sessions {
		if session.DialogID != query.Parent.ID {
			continue
		}
		if err := f.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: session.ID}, query.Operation); err != nil {
			if errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrResourceNotFound) {
				continue
			}
			return permission.Scope{}, err
		}
		ids = append(ids, session.ID)
	}
	scope := permission.Scope{Kind: query.Kind, Parent: query.Parent, Operation: query.Operation}
	if len(ids) == 0 {
		scope.Mode = permission.ScopeNone
		return scope, nil
	}
	scope.Mode = permission.ScopeIDs
	scope.ResourceIDs = ids
	return scope, nil
}

func (f *fakeSessionStore) FilterResources(ctx context.Context, refs []permission.ResourceRef, operation permission.Operation) ([]permission.ResourceRef, error) {
	f.filteredRefs = append(f.filteredRefs, refs...)
	var accessible []permission.ResourceRef
	for _, ref := range refs {
		if err := f.CheckResource(ctx, ref, operation); err != nil {
			if errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrResourceNotFound) {
				continue
			}
			return nil, err
		}
		accessible = append(accessible, ref)
	}
	return accessible, nil
}

// ---------------------------------------------------------------------------

type fakePipeline struct {
	chat       *entity.Chat
	resultChan <-chan AsyncChatResult
	err        error
	userID     string
	messages   []map[string]interface{}
	kwargs     map[string]interface{}
}

func (f *fakePipeline) AsyncChat(ctx context.Context, chat *entity.Chat, messages []map[string]interface{}, stream bool, kwargs map[string]interface{}) (<-chan AsyncChatResult, error) {
	f.userID = permission.UserIDFromContext(ctx)
	f.messages = messages
	f.chat = chat
	f.kwargs = kwargs
	return f.resultChan, f.err
}

func makeResultChan(results ...AsyncChatResult) <-chan AsyncChatResult {
	ch := make(chan AsyncChatResult, len(results))
	for _, r := range results {
		ch <- r
	}
	close(ch)
	return ch
}

func TestChatCompletionsPersistsAnswerDetailsForHistory(t *testing.T) {
	for _, mode := range []struct {
		name          string
		stream        bool
		legacy        bool
		agentic       bool
		includePrompt *bool
	}{
		{name: "non-stream"},
		{name: "stream", stream: true},
		{name: "legacy stream", stream: true, legacy: true},
		{name: "non-stream without prompt", includePrompt: new(false)},
		{name: "stream without prompt", stream: true, includePrompt: new(false)},
		{name: "legacy stream without prompt", stream: true, legacy: true, includePrompt: new(false)},
		{name: "explicit prompt", includePrompt: new(true)},
		{name: "explicit stream prompt", stream: true, includePrompt: new(true)},
		{name: "agentic non-stream", agentic: true},
		{name: "agentic stream", stream: true, agentic: true},
		{name: "agentic legacy stream", stream: true, legacy: true, agentic: true},
	} {
		for _, withCost := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/cost=%t", mode.name, withCost), func(t *testing.T) {
				store := newFakeSessionStore()
				store.sessions["session-1"] = &entity.ChatSession{
					ID: "session-1", DialogID: "chat-1", UserID: strPtr("user-1"),
					Message: json.RawMessage(`[{"role":"assistant","content":"Welcome"},{"role":"user","content":"old question","id":"old"},{"role":"assistant","content":"old answer","id":"old","prompt":"old prompt","usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3},"elapsed_ms":123,"reference":{"chunks":[{"id":"old-chunk"}]}}]`),
				}
				store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1", TenantID: "user-1", LLMID: "chat@factory"}
				store.dialogExists["user-1|chat-1"] = true
				final := AsyncChatResult{Answer: "new answer", Prompt: "system prompt", Reference: map[string]interface{}{"chunks": []interface{}{map[string]interface{}{"id": "new-chunk"}}}, Final: true}
				if mode.agentic {
					final.Answer = "<think>agent reasoning</think>new answer"
					final.Prompt = ""
					final.AnswerIsAuthoritative = true
				}
				if withCost {
					final.Usage = &TurnUsage{PromptTokens: 896, CompletionTokens: 71, TotalTokens: 967}
					final.ElapsedMs = 4168.774506
				}
				pipeline := &fakePipeline{resultChan: makeResultChan(
					AsyncChatResult{Answer: "new answer", Prompt: "intermediate prompt", ElapsedMs: 1}, final,
				)}
				db := setupServiceTestDB(t)
				pushServiceDB(t, db)
				if err := db.AutoMigrate(&entity.Chat{}); err != nil {
					t.Fatal(err)
				}
				for _, chat := range store.dialogs {
					chat.Status = strPtr("1")
					if chat.LLMSetting == nil {
						chat.LLMSetting = entity.JSONMap{}
					}
					if chat.PromptConfig == nil {
						chat.PromptConfig = entity.JSONMap{}
					}
					if chat.KBIDs == nil {
						chat.KBIDs = entity.JSONSlice{}
					}
					if err := db.Create(chat).Error; err != nil {
						t.Fatal(err)
					}
					_ = serviceTestContext(t, "user-1", chat.TenantID)
				}
				svc := &ChatSessionService{chatSessionDAO: store, permissionChecker: store, pipeline: pipeline}
				streamChan := make(chan string, 8)
				ctx := permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context()))
				if mode.includePrompt != nil {
					ctx = WithTurnOptions(ctx, TurnOptions{IncludePrompt: mode.includePrompt})
				}
				result, err := svc.ChatCompletions(ctx, "chat-1", "session-1", nil, "new question", nil, "", nil, nil, mode.legacy, mode.stream, streamChan)
				if err != nil {
					t.Fatal(err)
				}
				if mode.stream {
					if len(streamChan) != 3 {
						t.Fatalf("expected a delta, final answer and terminator, got %d events", len(streamChan))
					}
					for _, prompt := range []string{"", final.Prompt} {
						var event struct{ Data map[string]any }
						if err := json.Unmarshal([]byte(strings.TrimPrefix(<-streamChan, "data:")), &event); err != nil {
							t.Fatal(err)
						}
						assertCompletionPrompt(t, event.Data, mode.includePrompt, prompt)
					}
					var end struct{ Data bool }
					if err := json.Unmarshal([]byte(strings.TrimPrefix(<-streamChan, "data:")), &end); err != nil || !end.Data {
						t.Fatalf("invalid stream terminator: %v, %v", end, err)
					}
				} else {
					assertCompletionPrompt(t, result, mode.includePrompt, final.Prompt)
				}
				if len(pipeline.messages) != 3 || pipeline.messages[1]["content"] != "old answer" {
					t.Fatalf("unexpected LLM history: %v", pipeline.messages)
				}
				for _, message := range pipeline.messages {
					for _, key := range []string{"prompt", "usage", "elapsed_ms", "reference"} {
						if _, ok := message[key]; ok {
							t.Fatalf("LLM history contains %s: %v", key, message)
						}
					}
				}
				payload, code, err := svc.GetSession(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "chat-1", "session-1", historycodec.ConversationHistoryOptions{IncludeReference: true, IncludePrompt: true})
				if err != nil || code != common.CodeSuccess {
					t.Fatalf("GetSession: code=%v err=%v", code, err)
				}
				if payload.Messages[2]["prompt"] != "old prompt" {
					t.Fatalf("old answer details changed: %v", payload.Messages[2])
				}
				answer := payload.Messages[len(payload.Messages)-1]
				if answer["content"] != final.Answer {
					t.Fatalf("missing stored answer details: %v", answer)
				}
				ref, ok := answer["reference"].(map[string]interface{})
				if !ok || len(ref["chunks"].([]FormattedChunk)) != 1 || ref["chunks"].([]FormattedChunk)[0].ID != "new-chunk" {
					t.Fatalf("missing stored reference: %v", answer)
				}
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				var data map[string]interface{}
				if err := json.Unmarshal(body, &data); err != nil {
					t.Fatal(err)
				}
				if _, ok := data["reference"]; ok {
					t.Fatalf("session contains a reference array: %s", body)
				}
				if mode.agentic {
					if _, ok := answer["prompt"]; ok {
						t.Fatalf("agentic answer stored a prompt: %v", answer)
					}
				} else if answer["prompt"] != final.Prompt {
					t.Fatalf("missing stored prompt: %v", answer)
				}
				if withCost {
					usage, ok := answer["usage"].(map[string]interface{})
					if !ok || usage["prompt_tokens"] != float64(896) || usage["completion_tokens"] != float64(71) || usage["total_tokens"] != float64(967) || answer["elapsed_ms"] != final.ElapsedMs {
						t.Fatalf("unexpected stored cost: %v", answer)
					}
				} else {
					for _, key := range []string{"usage", "elapsed_ms"} {
						if _, ok := answer[key]; ok {
							t.Fatalf("stored intermediate %s: %v", key, answer)
						}
					}
				}
			})
		}
	}
}

func assertCompletionPrompt(t *testing.T, data map[string]any, include *bool, want string) {
	t.Helper()
	got, present := data["prompt"]
	wantPrompt := include == nil || *include
	if data == nil || present != wantPrompt || (present && got != want) {
		t.Fatalf("prompt present=%t, value=%v, want present=%t, value=%q when present", present, got, wantPrompt, want)
	}
}

func TestNormalizeCompletionMessagesExcludesAnswerDetails(t *testing.T) {
	messages := []map[string]interface{}{
		{"role": "assistant", "content": "answer", "prompt": "system prompt", "usage": map[string]int{"total_tokens": 3}, "elapsed_ms": 123.0, "reference": map[string]interface{}{"chunks": []interface{}{}}},
		{"role": "user", "content": "question", "id": "turn-1"},
	}
	svc := &ChatSessionService{}
	got, _, err := svc.normalizeCompletionMessages(messages, "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[0], map[string]interface{}{"role": "assistant", "content": "answer"}) {
		t.Fatalf("unexpected LLM message: %v", got[0])
	}
	if messages[0]["prompt"] != "system prompt" {
		t.Fatal("normalization mutated supplied history")
	}
}

type fakeChatModelConfigResolver struct {
	tenantID string
	llmID    string
	err      error
}

func (f *fakeChatModelConfigResolver) ResolveInfo(ctx context.Context, _ entity.ModelType, modelRef string) (*modelModule.ModelInfo, error) {
	f.tenantID = permission.TenantIDFromContext(ctx)
	f.llmID = modelRef
	if f.err != nil {
		return nil, f.err
	}
	return &modelModule.ModelInfo{ID: "resolved-model-id", Name: "resolved-model"}, nil
}

func (f *fakeChatModelConfigResolver) ResolveDefaultInfo(ctx context.Context, _ entity.ModelType) (*modelModule.ModelInfo, error) {
	f.tenantID = permission.TenantIDFromContext(ctx)
	if f.err != nil {
		return nil, f.err
	}
	return &modelModule.ModelInfo{ID: "resolved-model-id", Name: "resolved-model"}, nil
}

func (f *fakeChatModelConfigResolver) DefaultModelReference(context.Context, entity.ModelType) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "resolved-model-id", nil
}

func (f *fakeChatModelConfigResolver) ResolveModelType(_ context.Context, modelRef string) ([]entity.ModelType, error) {
	return []entity.ModelType{entity.ModelTypeChat}, nil
}

type feedbackContextKey struct{}

type fakeFeedbackDocEngine struct {
	engine.DocEngine
	adjustCalls []struct {
		ctx       context.Context
		indexName string
		chunkID   string
		kbID      string
		delta     float64
		minWeight float64
		maxWeight float64
	}
}

func (f *fakeFeedbackDocEngine) GetType() string { return "elasticsearch" }

func (f *fakeFeedbackDocEngine) AdjustChunkPagerank(ctx context.Context, indexName, chunkID, kbID string, delta, minWeight, maxWeight float64) error {
	f.adjustCalls = append(f.adjustCalls, struct {
		ctx       context.Context
		indexName string
		chunkID   string
		kbID      string
		delta     float64
		minWeight float64
		maxWeight float64
	}{ctx: ctx, indexName: indexName, chunkID: chunkID, kbID: kbID, delta: delta, minWeight: minWeight, maxWeight: maxWeight})
	return nil
}

type fakeInfinityFeedbackDocEngine struct {
	fakeFeedbackDocEngine
	getChunkCalled bool
}

func (f *fakeInfinityFeedbackDocEngine) GetType() string { return string(engine.EngineInfinity) }

func (f *fakeInfinityFeedbackDocEngine) GetChunk(ctx context.Context, indexName, chunkID string, datasetIDs []string) (interface{}, error) {
	f.getChunkCalled = true
	return nil, errors.New("fallback should not be used")
}

type fakeFallbackFeedbackDocEngine struct {
	engine.DocEngine
	chunks      map[string]map[string]interface{}
	updateCalls []struct {
		ctx       context.Context
		condition map[string]interface{}
		newValue  map[string]interface{}
		indexName string
		kbID      string
	}
}

func (f *fakeFallbackFeedbackDocEngine) GetType() string { return "elasticsearch" }

func (f *fakeFallbackFeedbackDocEngine) GetChunk(ctx context.Context, indexName, chunkID string, datasetIDs []string) (interface{}, error) {
	chunk, ok := f.chunks[chunkID]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return chunk, nil
}

func (f *fakeFallbackFeedbackDocEngine) UpdateChunks(ctx context.Context, condition map[string]interface{}, newValue map[string]interface{}, indexName string, kbID string) error {
	f.updateCalls = append(f.updateCalls, struct {
		ctx       context.Context
		condition map[string]interface{}
		newValue  map[string]interface{}
		indexName string
		kbID      string
	}{ctx: ctx, condition: condition, newValue: newValue, indexName: indexName, kbID: kbID})
	return nil
}

func requireFloatClose(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("got %v want %v", got, want)
	}
}

// ===================================================================
// ListChatSessions tests
// ===================================================================

func TestListChatSessions_Success(t *testing.T) {
	db := setupChatListTestDB(t)
	if err := db.AutoMigrate(&entity.ChatSession{}); err != nil {
		t.Fatalf("failed to migrate sessions: %v", err)
	}
	store := newFakeSessionStore()
	createdAt := int64(1000)
	for i := 0; i < 41; i++ {
		session := &entity.ChatSession{ID: fmt.Sprintf("session-%02d", i), DialogID: "chat-1", BaseModel: entity.BaseModel{CreateTime: &createdAt}}
		store.sessions[session.ID] = session
		if err := db.Create(session).Error; err != nil {
			t.Fatalf("failed to create session: %v", err)
		}
	}
	if err := db.Create(&entity.ChatSession{ID: "other-chat-session", DialogID: "chat-2"}).Error; err != nil {
		t.Fatalf("failed to create other chat session: %v", err)
	}
	store.dialogExists["tenant-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    NewChatSessionHistoryStore(),
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := permission.WithIdentity(t.Context(), "tenant-1", "tenant-1")
	terms := []dao.OrderTerm{{Column: "create_time", Desc: true}}
	resp, err := svc.ListChatSessions(ctx, "chat-1", "", "", "", terms, 1, 30, historycodec.ConversationHistoryOptions{NoHistory: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Total != 41 || len(resp.Sessions) != 30 || len(store.filteredRefs) != 30 || store.scopeCalls != 0 {
		t.Fatalf("expected total=41 and 30 sessions checked without a full scope scan, got total=%d sessions=%d checked=%d scope=%d", resp.Total, len(resp.Sessions), len(store.filteredRefs), store.scopeCalls)
	}
	for i, session := range resp.Sessions {
		if want := fmt.Sprintf("session-%02d", 40-i); session.ID != want || store.filteredRefs[i].ID != want {
			t.Fatalf("session %d: got %s, checked %s, want %s", i, session.ID, store.filteredRefs[i].ID, want)
		}
	}
	for page, wantCount := range map[int]int{4: 10, 5: 1, 6: 0} {
		resp, err := svc.ListChatSessions(ctx, "chat-1", "", "", "", terms, page, 10, historycodec.ConversationHistoryOptions{NoHistory: true})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if resp.Total != 41 || len(resp.Sessions) != wantCount {
			t.Fatalf("page %d: got total=%d and %d sessions, want total=41 and %d sessions", page, resp.Total, len(resp.Sessions), wantCount)
		}
	}
	resp, err = svc.ListChatSessions(ctx, "chat-1", "", "", "", terms, 1, 0, historycodec.ConversationHistoryOptions{NoHistory: true})
	if err != nil || resp.Total != 41 || len(resp.Sessions) != 0 {
		t.Fatalf("zero page size: got response=%+v err=%v, want total=41 and no sessions", resp, err)
	}
	resp, err = svc.ListChatSessions(ctx, "chat-1", "session-01", "", "", terms, 1, 30, historycodec.ConversationHistoryOptions{NoHistory: true})
	if err != nil || resp.Total != 1 || len(resp.Sessions) != 1 {
		t.Fatalf("ID filter: got response=%+v err=%v, want total=1 and one session", resp, err)
	}
}

func TestListChatSessions_NotOwner(t *testing.T) {
	store := newFakeSessionStore()

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	_, err := svc.ListChatSessions(ctx, "chat-1", "", "", "", []dao.OrderTerm{{Column: "create_time", Desc: true}}, 1, 30)
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("got %v", err)
	}
}

// ===================================================================
// GetSession / UpdateSession tests
// ===================================================================

func TestGetSession_Success(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		Name:     strPtr("session"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"hello","reference":{"chunks":[{"chunk_id":"chunk-1","content_with_weight":"hello","doc_id":"doc-1","docnm_kwd":"Doc 1","kb_id":"kb-1"}]}}]`),
		UserID:   strPtr("user-1"),
	}
	icon := "avatar.png"
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1", Icon: &icon}
	store.dialogExists["user-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	resp, code, err := svc.GetSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1", historycodec.ConversationHistoryOptions{IncludeReference: true, IncludePrompt: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("unexpected code: %v", code)
	}
	if resp.ChatID != "chat-1" {
		t.Fatalf("chat_id=%q", resp.ChatID)
	}
	if resp.Avatar == nil || *resp.Avatar != "avatar.png" {
		t.Fatalf("avatar=%v", resp.Avatar)
	}
	if len(resp.Messages) != 1 || resp.Messages[0]["content"] != "hello" {
		t.Fatalf("messages=%#v", resp.Messages)
	}
	firstRef, ok := resp.Messages[0]["reference"].(map[string]interface{})
	if !ok {
		t.Fatalf("answer reference type=%T", resp.Messages[0]["reference"])
	}
	chunks, ok := firstRef["chunks"].([]FormattedChunk)
	if !ok {
		t.Fatalf("chunks type=%T", firstRef["chunks"])
	}
	if len(chunks) != 1 || chunks[0].ID != "chunk-1" {
		t.Fatalf("chunks=%#v", chunks)
	}
}

func TestGetSession_NotOwner(t *testing.T) {
	store := newFakeSessionStore()
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	_, code, err := svc.GetSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1")
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeNotFound {
		t.Fatalf("code=%v", code)
	}
}

func TestGetSession_WrongChat(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{ID: "session-1", DialogID: "chat-2"}
	store.dialogExists["user-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	_, code, err := svc.GetSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1")
	if err == nil || err.Error() != "session does not belong to this chat" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeDataError {
		t.Fatalf("code=%v", code)
	}
}

func TestUpdateSession_Success(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		Name:     strPtr("old"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"hello"}]`),
		Source:   entity.ChatSessionSourceChatChannel,
	}
	store.dialogExists["user-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	longName := "  " + strings.Repeat("x", 260) + "  "
	ctx := t.Context()
	resp, code, err := svc.UpdateSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1", map[string]interface{}{
		"name":    longName,
		"user_id": "spoof",
		"chat_id": "spoof-chat",
		"source":  entity.ChatSessionSourceNormal,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if resp.Name == nil || len(*resp.Name) != 255 {
		t.Fatalf("name=%v", resp.Name)
	}
	if len(store.updateCalled) != 1 {
		t.Fatalf("update calls=%d", len(store.updateCalled))
	}
	if _, ok := store.updateCalled[0].updates["user_id"]; ok {
		t.Fatalf("unexpected user_id update: %#v", store.updateCalled[0].updates)
	}
	if _, ok := store.updateCalled[0].updates["chat_id"]; ok {
		t.Fatalf("unexpected chat_id update: %#v", store.updateCalled[0].updates)
	}
	if _, ok := store.updateCalled[0].updates["source"]; ok {
		t.Fatalf("unexpected source update: %#v", store.updateCalled[0].updates)
	}
	if resp.Source != entity.ChatSessionSourceChatChannel {
		t.Fatalf("source=%q, want %q", resp.Source, entity.ChatSessionSourceChatChannel)
	}
	if !reflect.DeepEqual(resp.Messages, []map[string]interface{}{{"role": "assistant", "content": "hello"}}) {
		t.Fatalf("messages=%#v", resp.Messages)
	}
}

func TestUpdateSession_ValidationErrors(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{ID: "session-1", DialogID: "chat-1"}
	store.dialogExists["user-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	cases := []struct {
		name    string
		req     map[string]interface{}
		message string
		code    common.ErrorCode
	}{
		// Empty body is now a valid no-op per the contract.
		{name: "message", req: map[string]interface{}{"message": []interface{}{}}, message: "`messages` cannot be changed", code: common.CodeDataError},
		{name: "messages", req: map[string]interface{}{"messages": []interface{}{}}, message: "`messages` cannot be changed", code: common.CodeDataError},
		{name: "reference", req: map[string]interface{}{"reference": []interface{}{}}, message: "`reference` cannot be changed", code: common.CodeDataError},
		{name: "empty name", req: map[string]interface{}{"name": "   "}, message: "`name` can not be empty", code: common.CodeDataError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			_, code, err := svc.UpdateSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1", tc.req)
			if err == nil || err.Error() != tc.message {
				t.Fatalf("err=%v", err)
			}
			if code != tc.code {
				t.Fatalf("code=%v", code)
			}
		})
	}
}

func TestUpdateSession_NotFound(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogExists["user-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	_, code, err := svc.UpdateSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "missing", map[string]interface{}{"name": "renamed"})
	if err == nil || err.Error() != "Session not found!" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeDataError {
		t.Fatalf("code=%v", code)
	}
}

// ===================================================================
// Session message delete / feedback tests
// ===================================================================

func TestDeleteSessionMessage_RemovesMessagePairAndReference(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1"}
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"Welcome!"},{"role":"user","content":"first","id":"msg-1"},{"role":"assistant","content":"answer 1","id":"msg-1","reference":{"chunks":[{"id":"chunk-1","kb_id":"kb-1"}]}},{"role":"user","content":"second","id":"msg-2"},{"role":"assistant","content":"answer 2","id":"msg-2","reference":{"chunks":[{"id":"chunk-2","kb_id":"kb-2"}]}}]`),
	}
	store.dialogExists["tenant-1|chat-1"] = true
	store.chatACLs["user-1|chat-1"] = permission.ResourcePermissionWrite

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	resp, code, err := svc.DeleteSessionMessage(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1", "msg-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if len(resp.Messages) != 3 {
		t.Fatalf("messages=%#v", resp.Messages)
	}
	if resp.Messages[1]["id"] != "msg-2" || resp.Messages[2]["id"] != "msg-2" {
		t.Fatalf("remaining pair=%#v", resp.Messages)
	}
	if _, ok := resp.Messages[2]["reference"]; ok {
		t.Fatalf("delete response contains reference: %#v", resp.Messages[2])
	}
	resp, code, err = svc.GetSession(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "chat-1", "session-1", historycodec.ConversationHistoryOptions{IncludeReference: true})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("GetSession: code=%v err=%v", code, err)
	}
	ref, ok := resp.Messages[2]["reference"].(map[string]interface{})
	if !ok {
		t.Fatalf("reference type=%T", resp.Messages[2]["reference"])
	}
	chunks, ok := ref["chunks"].([]FormattedChunk)
	if !ok || len(chunks) != 1 || chunks[0].ID != "chunk-2" {
		t.Fatalf("remaining chunks=%#v", ref["chunks"])
	}
}

func TestUpdateMessageFeedback_AppliesChunkFeedbackWithResolvedTenantAndContext(t *testing.T) {
	t.Setenv("CHUNK_FEEDBACK_ENABLED", "true")
	t.Setenv("CHUNK_FEEDBACK_WEIGHTING", "uniform")

	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"Welcome!"},{"role":"user","content":"question","id":"msg-1"},{"role":"assistant","content":"answer","id":"msg-1","feedback":"old","reference":{"chunks":[{"id":"chunk-1","kb_id":"kb-1","similarity":0.9}]}}]`),
	}
	store.dialogExists["tenant-owner|chat-1"] = true
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1", TenantID: "tenant-owner"}
	docEngine := &fakeFeedbackDocEngine{}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
		docEngine:         docEngine,
	}
	ctx := context.WithValue(permission.WithIdentity(t.Context(), "user-1", "tenant-owner"), feedbackContextKey{}, "request-context")

	resp, code, err := svc.UpdateMessageFeedback(ctx, "chat-1", "session-1", "msg-1", map[string]interface{}{
		"thumbup": true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if len(docEngine.adjustCalls) != 1 {
		t.Fatalf("adjust calls=%d", len(docEngine.adjustCalls))
	}
	call := docEngine.adjustCalls[0]
	if call.indexName != "ragflow_tenant-owner" || call.chunkID != "chunk-1" || call.kbID != "kb-1" {
		t.Fatalf("call=%#v", call)
	}
	if call.delta != 1 || call.minWeight != 0 || call.maxWeight != 100 {
		t.Fatalf("weights=%#v", call)
	}
	if got := call.ctx.Value(feedbackContextKey{}); got != "request-context" {
		t.Fatalf("context value=%v", got)
	}
	assistant := resp.Messages[2]
	if assistant["thumbup"] != true {
		t.Fatalf("assistant=%#v", assistant)
	}
	if _, ok := assistant["feedback"]; ok {
		t.Fatalf("positive feedback should remove text feedback: %#v", assistant)
	}
}

func TestUpdateMessageFeedback_ToggleUsesResolvedTenantForUndoAndApply(t *testing.T) {
	t.Setenv("CHUNK_FEEDBACK_ENABLED", "true")
	t.Setenv("CHUNK_FEEDBACK_WEIGHTING", "uniform")

	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"Welcome!"},{"role":"user","content":"question","id":"msg-1"},{"role":"assistant","content":"answer","id":"msg-1","thumbup":true,"reference":{"chunks":[{"chunk_id":"chunk-1","dataset_id":"kb-1"}]}}]`),
	}
	store.dialogExists["tenant-owner|chat-1"] = true
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1", TenantID: "tenant-owner"}
	docEngine := &fakeFeedbackDocEngine{}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
		docEngine:         docEngine,
	}

	resp, code, err := svc.UpdateMessageFeedback(permission.WithIdentity(t.Context(), "user-1", "tenant-owner"), "chat-1", "session-1", "msg-1", map[string]interface{}{
		"thumbup":  false,
		"feedback": "not useful",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if len(docEngine.adjustCalls) != 2 {
		t.Fatalf("adjust calls=%d", len(docEngine.adjustCalls))
	}
	for _, call := range docEngine.adjustCalls {
		if call.indexName != "ragflow_tenant-owner" || call.delta != -1 {
			t.Fatalf("call=%#v", call)
		}
	}
	assistant := resp.Messages[2]
	if assistant["thumbup"] != false || assistant["feedback"] != "not useful" {
		t.Fatalf("assistant=%#v", assistant)
	}
}

func TestApplyChunkFeedback_DisabledDoesNotTouchEngine(t *testing.T) {
	t.Setenv("CHUNK_FEEDBACK_ENABLED", "false")
	docEngine := &fakeFeedbackDocEngine{}
	svc := &ChatSessionService{docEngine: docEngine}

	result, err := svc.applyChunkFeedback(t.Context(), "tenant-1", map[string]interface{}{
		"chunks": []interface{}{map[string]interface{}{"id": "chunk-1", "kb_id": "kb-1"}},
	}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result["disabled"] != true {
		t.Fatalf("result=%#v", result)
	}
	if len(docEngine.adjustCalls) != 0 {
		t.Fatalf("adjust calls=%d", len(docEngine.adjustCalls))
	}
}

func TestApplyChunkFeedback_UniformSplitsOneVoteAcrossChunks(t *testing.T) {
	t.Setenv("CHUNK_FEEDBACK_ENABLED", "true")
	t.Setenv("CHUNK_FEEDBACK_WEIGHTING", "uniform")

	docEngine := &fakeFeedbackDocEngine{}
	svc := &ChatSessionService{docEngine: docEngine}

	result, err := svc.applyChunkFeedback(t.Context(), "tenant-1", map[string]interface{}{
		"chunks": []interface{}{
			map[string]interface{}{"id": "chunk-1", "kb_id": "kb-1"},
			map[string]interface{}{"id": "chunk-2", "kb_id": "kb-1"},
		},
	}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result["success_count"] != 2 {
		t.Fatalf("result=%#v", result)
	}
	if len(docEngine.adjustCalls) != 2 {
		t.Fatalf("adjust calls=%d", len(docEngine.adjustCalls))
	}
	requireFloatClose(t, docEngine.adjustCalls[0].delta, 0.5)
	requireFloatClose(t, docEngine.adjustCalls[1].delta, 0.5)
	requireFloatClose(t, docEngine.adjustCalls[0].delta+docEngine.adjustCalls[1].delta, 1)
}

func TestApplyChunkFeedback_RelevanceDistributesOneVoteBySignals(t *testing.T) {
	t.Setenv("CHUNK_FEEDBACK_ENABLED", "true")
	t.Setenv("CHUNK_FEEDBACK_WEIGHTING", "relevance")

	docEngine := &fakeFeedbackDocEngine{}
	svc := &ChatSessionService{docEngine: docEngine}

	result, err := svc.applyChunkFeedback(t.Context(), "tenant-1", map[string]interface{}{
		"chunks": []interface{}{
			map[string]interface{}{"id": "chunk-1", "kb_id": "kb-1", "similarity": 2.0},
			map[string]interface{}{"id": "chunk-2", "kb_id": "kb-1", "vector_similarity": 1.0},
			map[string]interface{}{"id": "chunk-3", "kb_id": "kb-1"},
		},
	}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result["success_count"] != 3 {
		t.Fatalf("result=%#v", result)
	}
	if len(docEngine.adjustCalls) != 3 {
		t.Fatalf("adjust calls=%d", len(docEngine.adjustCalls))
	}
	requireFloatClose(t, docEngine.adjustCalls[0].delta, -0.5)
	requireFloatClose(t, docEngine.adjustCalls[1].delta, -0.25)
	requireFloatClose(t, docEngine.adjustCalls[2].delta, -0.25)
	requireFloatClose(t, docEngine.adjustCalls[0].delta+docEngine.adjustCalls[1].delta+docEngine.adjustCalls[2].delta, -1)
}

func TestUpdateChunkWeight_InfinityUsesAtomicAdjuster(t *testing.T) {
	docEngine := &fakeInfinityFeedbackDocEngine{}
	svc := &ChatSessionService{docEngine: docEngine}

	if ok := svc.updateChunkWeight(t.Context(), "tenant-1", "chunk-1", "kb-1", 0.25); !ok {
		t.Fatal("expected updateChunkWeight to succeed")
	}
	if docEngine.getChunkCalled {
		t.Fatal("expected Infinity adjuster path, got GetChunk fallback")
	}
	if len(docEngine.adjustCalls) != 1 {
		t.Fatalf("adjust calls=%d", len(docEngine.adjustCalls))
	}
	call := docEngine.adjustCalls[0]
	if call.indexName != "ragflow_tenant-1" || call.chunkID != "chunk-1" || call.kbID != "kb-1" {
		t.Fatalf("call=%#v", call)
	}
	requireFloatClose(t, call.delta, 0.25)
}

func TestApplyChunkFeedback_FallbackClampsAndRemovesPagerank(t *testing.T) {
	t.Setenv("CHUNK_FEEDBACK_ENABLED", "true")
	t.Setenv("CHUNK_FEEDBACK_WEIGHTING", "uniform")

	docEngine := &fakeFallbackFeedbackDocEngine{
		chunks: map[string]map[string]interface{}{
			"chunk-1": {common.PAGERANK_FLD: 0},
		},
	}
	svc := &ChatSessionService{docEngine: docEngine}

	result, err := svc.applyChunkFeedback(t.Context(), "tenant-1", map[string]interface{}{
		"chunks": []interface{}{map[string]interface{}{"id": "chunk-1", "kb_id": "kb-1"}},
	}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result["success_count"] != 1 {
		t.Fatalf("result=%#v", result)
	}
	if len(docEngine.updateCalls) != 1 {
		t.Fatalf("update calls=%d", len(docEngine.updateCalls))
	}
	call := docEngine.updateCalls[0]
	if call.indexName != "ragflow_tenant-1" || call.kbID != "kb-1" {
		t.Fatalf("call=%#v", call)
	}
	if call.condition["id"] != "chunk-1" || call.newValue["remove"] != common.PAGERANK_FLD {
		t.Fatalf("call=%#v", call)
	}
}

// ===================================================================
// Completion tests
// ===================================================================

func TestChatCompletions_AppendOnly(t *testing.T) {
	store := newFakeSessionStore()
	session := &entity.ChatSession{
		ID: "session-1", DialogID: "dialog-1",
		Message: json.RawMessage(`[{"role":"assistant","content":"Welcome!"}]`),
	}
	store.dialogExists["user-1|dialog-1"] = true
	store.sessions["session-1"] = session
	store.dialogs["dialog-1"] = &entity.Chat{
		ID: "dialog-1", TenantID: "user-1", LLMID: "chat@factory",
		LLMSetting: entity.JSONMap{},
	}

	pipeline := &fakePipeline{
		resultChan: makeResultChan(
			AsyncChatResult{Answer: "Hello", Reference: map[string]interface{}{"chunks": []interface{}{}}},
			// The real pipeline's final result carries the complete answer,
			// not a trailing delta.
			AsyncChatResult{Answer: "Hello world", Final: true, Reference: map[string]interface{}{"chunks": []interface{}{}}},
		),
	}

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatal(err)
	}
	for _, chat := range store.dialogs {
		chat.Status = strPtr("1")
		if chat.LLMSetting == nil {
			chat.LLMSetting = entity.JSONMap{}
		}
		if chat.PromptConfig == nil {
			chat.PromptConfig = entity.JSONMap{}
		}
		if chat.KBIDs == nil {
			chat.KBIDs = entity.JSONSlice{}
		}
		if err := db.Create(chat).Error; err != nil {
			t.Fatal(err)
		}
		_ = serviceTestContext(t, "user-1", chat.TenantID)
	}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          pipeline,
	}

	ctx := t.Context()
	result, err := svc.ChatCompletions(permission.WithIdentity(ctx, "user-1", permission.TenantIDFromContext(ctx)), "dialog-1", "session-1", []map[string]interface{}{
		{"role": "user", "content": "ignored client history"},
		{"id": "msg-1", "role": "user", "content": "hi"},
	}, "", nil, "", nil, nil, false, false, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ans, _ := result["answer"].(string)
	if ans != "Hello world" {
		t.Fatalf("expected answer 'Hello world', got %q", ans)
	}
	if pipeline.userID != "user-1" {
		t.Fatalf("pipeline userID = %q, want user-1", pipeline.userID)
	}

	got := parseMessages(store.sessions["session-1"].Message)
	if len(got) != 3 {
		t.Fatalf("stored messages=%#v", got)
	}
	if got[0]["role"] != "assistant" || got[0]["content"] != "Welcome!" {
		t.Fatalf("stored prologue=%#v", got[0])
	}
	if got[1]["role"] != "user" || got[1]["content"] != "hi" {
		t.Fatalf("stored user message=%#v", got[1])
	}
	if got[2]["role"] != "assistant" || got[2]["content"] != "Hello world" || got[2]["id"] != "msg-1" {
		t.Fatalf("stored assistant message=%#v", got[2])
	}
	if len(store.updateCalled) != 2 {
		t.Fatalf("want separate question and answer writes, got %d", len(store.updateCalled))
	}
	pending := parseMessages(store.updateCalled[0].updates["message"].([]byte))
	if len(pending) != 2 || pending[1]["role"] != "user" || pending[1]["created_at"] != got[1]["created_at"] {
		t.Fatalf("first write must contain only the prologue and timestamped question: %#v", pending)
	}
	if got[2]["created_at"].(float64) < got[1]["created_at"].(float64) {
		t.Fatalf("answer timestamp precedes question: %#v", got)
	}

	t.Run("non-storing model tests", func(t *testing.T) {
		stored := store.sessions["session-1"]
		storedMessages := string(stored.Message)
		payload := []map[string]interface{}{
			{"role": "system", "content": "client system prompt"},
			{"role": "user", "content": "earlier question"},
			{"role": "assistant", "content": "earlier answer"},
			{"id": "test-question", "role": "user", "content": "latest question"},
		}
		var wg sync.WaitGroup
		for _, sessionID := range []string{"", "session-1"} {
			for _, stream := range []bool{false, true} {
				for _, legacy := range []bool{false, true} {
					wg.Add(1)
					go func() {
						defer wg.Done()
						ref := map[string]interface{}{"chunks": []interface{}{"test chunk"}}
						pipeline := &fakePipeline{resultChan: makeResultChan(
							AsyncChatResult{Answer: "test answer", Reference: ref},
							AsyncChatResult{Answer: "test answer", Reference: ref, Final: true},
						)}
						svc := &ChatSessionService{chatSessionDAO: store, permissionChecker: store, pipeline: pipeline}
						streamChan := make(chan string, 8)
						result, err := svc.ChatCompletions(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "dialog-1", sessionID, payload, "must not replace payload", nil, "", nil, map[string]interface{}{"store_history_messages": false}, legacy, stream, streamChan)
						if err != nil {
							t.Errorf("completion failed: %v", err)
							return
						}
						if !reflect.DeepEqual(pipeline.messages, payload) {
							t.Errorf("full payload not passed: %#v", pipeline.messages)
						}
						if !stream && (result["answer"] != "test answer" || !reflect.DeepEqual(result["reference"], ref)) {
							t.Errorf("unexpected result: %#v", result)
						}
						if stream {
							foundReference := false
							for len(streamChan) > 0 {
								foundReference = strings.Contains(<-streamChan, "test chunk") || foundReference
							}
							if !foundReference {
								t.Error("stream lost reference")
							}
						}
					}()
				}
			}
		}
		wg.Wait()
		stored = store.sessions["session-1"]
		if len(store.updateCalled) != 2 || len(store.createCalled) != 0 || string(stored.Message) != storedMessages {
			t.Fatal("model tests changed stored history or created a session")
		}
		if _, err := svc.ChatCompletions(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "dialog-1", "", nil, "question without messages", nil, "", nil, map[string]interface{}{"store_history_messages": false}, false, false, nil); err == nil {
			t.Fatal("non-storing completion must require messages")
		}
	})
}

func TestChatCompletionsPassesRequestUserIDToPipeline(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "dialog-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"Welcome!"}]`),
	}
	store.dialogs["dialog-1"] = &entity.Chat{
		ID:         "dialog-1",
		TenantID:   "tenant-owner",
		LLMID:      "chat@factory",
		LLMSetting: entity.JSONMap{},
		PromptConfig: entity.JSONMap{
			"parameters": []interface{}{},
		},
	}
	store.dialogExists["tenant-owner|dialog-1"] = true

	pipeline := &fakePipeline{
		resultChan: makeResultChan(
			AsyncChatResult{Answer: "ok", Final: true, Reference: map[string]interface{}{"chunks": []interface{}{}}},
		),
	}

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatal(err)
	}
	for _, chat := range store.dialogs {
		chat.Status = strPtr("1")
		if chat.LLMSetting == nil {
			chat.LLMSetting = entity.JSONMap{}
		}
		if chat.PromptConfig == nil {
			chat.PromptConfig = entity.JSONMap{}
		}
		if chat.KBIDs == nil {
			chat.KBIDs = entity.JSONSlice{}
		}
		if err := db.Create(chat).Error; err != nil {
			t.Fatal(err)
		}
		_ = serviceTestContext(t, "user-1", chat.TenantID)
	}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          pipeline,
	}

	_, err := svc.ChatCompletions(permission.WithIdentity(t.Context(),
		"user-1", permission.TenantIDFromContext(t.Context())),
		"dialog-1",
		"session-1",
		[]map[string]interface{}{{"role": "user", "content": "hi"}},
		"",
		nil,
		"",
		nil,
		nil,
		false,
		false,
		nil,
	)
	if err != nil {
		t.Fatalf("ChatCompletions failed: %v", err)
	}
	if pipeline.userID != "user-1" {
		t.Fatalf("pipeline userID = %q, want request user user-1", pipeline.userID)
	}
	if pipeline.userID == store.dialogs["dialog-1"].TenantID {
		t.Fatalf("pipeline used dialog tenant %q instead of request user", pipeline.userID)
	}
}

func TestChatCompletionsStreamFinalCarriesDecoratedReference(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "dialog-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[{"role":"assistant","content":"Welcome!"}]`),
	}
	store.dialogs["dialog-1"] = &entity.Chat{
		ID:         "dialog-1",
		TenantID:   "tenant-owner",
		LLMID:      "chat@factory",
		LLMSetting: entity.JSONMap{},
		PromptConfig: entity.JSONMap{
			"parameters": []interface{}{},
		},
	}
	store.dialogExists["tenant-owner|dialog-1"] = true

	finalReference := map[string]interface{}{
		"chunks": []map[string]interface{}{
			{
				"id":            "chunk-1",
				"content":       "Marigold is a depth-estimation model.",
				"document_id":   "doc-1",
				"document_name": "paper.pdf",
			},
		},
		"doc_aggs": []interface{}{
			map[string]interface{}{"doc_id": "doc-1", "doc_name": "paper.pdf", "count": 1},
		},
		"total": 1,
	}
	pipeline := &fakePipeline{
		resultChan: makeResultChan(
			AsyncChatResult{StartToThink: true, Reference: map[string]interface{}{"chunks": []interface{}{}}, Final: false},
			AsyncChatResult{Reasoning: "checking sources", Reference: map[string]interface{}{"chunks": []interface{}{}}, Final: false},
			AsyncChatResult{EndToThink: true, Reference: map[string]interface{}{"chunks": []interface{}{}}, Final: false},
			AsyncChatResult{Answer: "Marigold is a depth-estimation model.", Reference: map[string]interface{}{"chunks": []interface{}{}}, Final: false},
			AsyncChatResult{
				Answer:    "Marigold is a depth-estimation model. [ID:0]",
				Reference: finalReference,
				Prompt:    "### Query: what is marigold",
				CreatedAt: 123,
				Final:     true,
			},
		),
	}

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatal(err)
	}
	for _, chat := range store.dialogs {
		chat.Status = strPtr("1")
		if chat.LLMSetting == nil {
			chat.LLMSetting = entity.JSONMap{}
		}
		if chat.PromptConfig == nil {
			chat.PromptConfig = entity.JSONMap{}
		}
		if chat.KBIDs == nil {
			chat.KBIDs = entity.JSONSlice{}
		}
		if err := db.Create(chat).Error; err != nil {
			t.Fatal(err)
		}
		_ = serviceTestContext(t, "user-1", chat.TenantID)
	}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          pipeline,
	}

	streamChan := make(chan string, 8)
	_, err := svc.ChatCompletions(permission.WithIdentity(t.Context(),
		"user-1", permission.TenantIDFromContext(t.Context())),
		"dialog-1",
		"session-1",
		[]map[string]interface{}{{"role": "user", "content": "what is marigold"}},
		"",
		nil,
		"",
		nil,
		nil,
		false,
		true,
		streamChan,
	)
	if err != nil {
		t.Fatalf("ChatCompletions failed: %v", err)
	}

	var finalData map[string]interface{}
	eventCount := len(streamChan)
	for i := 0; i < eventCount; i++ {
		event := <-streamChan
		payload := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(event), "data:"))
		var wrapper map[string]interface{}
		if err := json.Unmarshal([]byte(payload), &wrapper); err != nil {
			t.Fatalf("failed to parse SSE payload %q: %v", payload, err)
		}
		data, ok := wrapper["data"].(map[string]interface{})
		if !ok {
			continue
		}
		if final, _ := data["final"].(bool); final {
			finalData = data
			break
		}
	}
	if finalData == nil {
		t.Fatal("missing final SSE data")
	}
	if got := finalData["answer"]; got != "Marigold is a depth-estimation model. [ID:0]" {
		t.Fatalf("final answer = %v", got)
	}
	if got := finalData["prompt"]; got != "### Query: what is marigold" {
		t.Fatalf("final prompt = %v", got)
	}
	ref, ok := finalData["reference"].(map[string]interface{})
	if !ok {
		t.Fatalf("final reference = %#v", finalData["reference"])
	}
	chunks, ok := ref["chunks"].([]interface{})
	if !ok || len(chunks) != 1 {
		t.Fatalf("final reference chunks = %#v", ref["chunks"])
	}
	docAggs, ok := ref["doc_aggs"].([]interface{})
	if !ok || len(docAggs) != 1 {
		t.Fatalf("final reference doc_aggs = %#v", ref["doc_aggs"])
	}
	if got := ref["total"]; got != float64(1) {
		t.Fatalf("final reference total = %v", got)
	}
	stored := parseMessages(store.sessions["session-1"].Message)
	if got := stored[len(stored)-1]["content"]; got != "<think>checking sources</think>Marigold is a depth-estimation model." {
		t.Fatalf("stored assistant content = %q, want tagged reasoning and visible answer", got)
	}
}

func TestChatCompletionsModelIDOverrideUsesModelResolver(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "dialog-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[]`),
	}
	store.dialogs["dialog-1"] = &entity.Chat{
		ID:           "dialog-1",
		TenantID:     "tenant-owner",
		LLMID:        "old-model@default@Provider",
		LLMSetting:   entity.JSONMap{},
		PromptConfig: entity.JSONMap{"parameters": []interface{}{}},
	}
	store.dialogExists["tenant-owner|dialog-1"] = true

	pipeline := &fakePipeline{
		resultChan: makeResultChan(
			AsyncChatResult{Answer: "ok", Final: true, Reference: map[string]interface{}{"chunks": []interface{}{}}},
		),
	}
	resolver := &fakeChatModelConfigResolver{}
	modelID := "3d2d824e7e5d11f1a845455b140cef90"

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatal(err)
	}
	for _, chat := range store.dialogs {
		chat.Status = strPtr("1")
		if chat.LLMSetting == nil {
			chat.LLMSetting = entity.JSONMap{}
		}
		if chat.PromptConfig == nil {
			chat.PromptConfig = entity.JSONMap{}
		}
		if chat.KBIDs == nil {
			chat.KBIDs = entity.JSONSlice{}
		}
		if err := db.Create(chat).Error; err != nil {
			t.Fatal(err)
		}
		_ = serviceTestContext(t, "user-1", chat.TenantID)
	}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          pipeline,
		modelFactory:      resolver,
	}

	_, err := svc.ChatCompletions(permission.WithIdentity(t.Context(),
		"user-1", permission.TenantIDFromContext(t.Context())),
		"dialog-1",
		"session-1",
		[]map[string]interface{}{{"role": "user", "content": "hi"}},
		"",
		nil,
		modelID,
		nil,
		nil,
		false,
		false,
		nil,
	)
	if err != nil {
		t.Fatalf("ChatCompletions failed: %v", err)
	}
	if resolver.tenantID != "tenant-owner" || resolver.llmID != modelID {
		t.Fatalf("resolver got tenantID=%q llmID=%q, want tenant-owner/%s", resolver.tenantID, resolver.llmID, modelID)
	}
	if store.dialogs["dialog-1"].LLMID != modelID {
		t.Fatalf("dialog LLMID=%q, want model id %q", store.dialogs["dialog-1"].LLMID, modelID)
	}
}

// aliasModelResolver resolves each known reference to a tenant model row ID.
type aliasModelResolver struct {
	fakeChatModelConfigResolver
	ids          map[string]string
	defaultModel string
	lookups      int
}

func (r *aliasModelResolver) DefaultModelReference(context.Context, entity.ModelType) (string, error) {
	if r.defaultModel == "" {
		return "", errors.New("no default model")
	}
	return r.defaultModel, nil
}

func (r *aliasModelResolver) ResolveInfo(_ context.Context, _ entity.ModelType, ref string) (*modelModule.ModelInfo, error) {
	r.lookups++
	id, ok := r.ids[ref]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", ref)
	}
	return &modelModule.ModelInfo{ID: id}, nil
}

func TestOverrideDialogModelRepetitionPenalty(t *testing.T) {
	resolver := &aliasModelResolver{ids: map[string]string{"saved": "row-1", "row-1": "row-1", "other": "row-2"}}
	for ref, keeps := range map[string]bool{"saved": true, "row-1": true, "other": false, "unknown": false} {
		dialog := &entity.Chat{LLMID: "saved", LLMSetting: entity.JSONMap{"repetition_penalty": 1.15, "top_p": 0.5}}
		overrideDialogModel(t.Context(), resolver, dialog, ref)
		if _, ok := dialog.LLMSetting["repetition_penalty"]; ok != keeps {
			t.Errorf("%s: repetition penalty kept = %v, want %v", ref, ok, keeps)
		}
		if dialog.LLMID != ref || dialog.LLMSetting["top_p"] != 0.5 {
			t.Errorf("%s: dialog = %q %v", ref, dialog.LLMID, dialog.LLMSetting)
		}
	}
}

func TestOverrideDialogModelDefaultModelRepetitionPenalty(t *testing.T) {
	for _, tt := range []struct {
		name         string
		defaultModel string
		model        string
		keeps        bool
	}{
		{name: "names the default", defaultModel: "saved", model: "row-1", keeps: true},
		{name: "another model", defaultModel: "saved", model: "other"},
		{name: "no default configured", model: "row-1"},
	} {
		resolver := &aliasModelResolver{ids: map[string]string{"saved": "row-1", "row-1": "row-1", "other": "row-2"}, defaultModel: tt.defaultModel}
		dialog := &entity.Chat{LLMSetting: entity.JSONMap{"repetition_penalty": 1.15}}
		overrideDialogModel(t.Context(), resolver, dialog, tt.model)
		if _, ok := dialog.LLMSetting["repetition_penalty"]; ok != tt.keeps {
			t.Errorf("%s: repetition penalty kept = %v, want %v", tt.name, ok, tt.keeps)
		}
	}
}

func TestOverrideDialogModelSkipsLookupWithoutPenalty(t *testing.T) {
	resolver := &aliasModelResolver{}
	dialog := &entity.Chat{LLMID: "saved", LLMSetting: entity.JSONMap{"top_p": 0.5}}
	overrideDialogModel(t.Context(), resolver, dialog, "other")
	if resolver.lookups != 0 || dialog.LLMID != "other" {
		t.Fatalf("lookups = %d, model = %q", resolver.lookups, dialog.LLMID)
	}
}

func TestChatCompletionsModelOverrideRepetitionPenalty(t *testing.T) {
	const savedModel = "saved-model@default@Provider"
	for _, tt := range []struct {
		name        string
		model       string
		config      map[string]any
		want        *float64
		usesDefault bool
	}{
		{name: "default model named explicitly inherits setting", model: "saved-row-id", want: new(1.15), usesDefault: true},
		{name: "same model inherits setting", model: savedModel, want: new(1.15)},
		{name: "neutral value overrides setting", model: savedModel, config: map[string]any{"repetition_penalty": 1.0}, want: new(1.0)},
		{name: "same model by row id inherits setting", model: "saved-row-id", want: new(1.15)},
		{name: "different model omits setting", model: "other-model@default@Provider"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeSessionStore()
			store.dialogs["dialog-1"] = &entity.Chat{
				ID:           "dialog-1",
				TenantID:     "tenant-owner",
				Status:       strPtr("1"),
				LLMID:        savedModel,
				LLMSetting:   entity.JSONMap{"repetition_penalty": 1.15},
				PromptConfig: entity.JSONMap{"parameters": []any{}},
				KBIDs:        entity.JSONSlice{},
			}
			if tt.usesDefault {
				store.dialogs["dialog-1"].LLMID = ""
			}
			store.dialogExists["tenant-owner|dialog-1"] = true
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			if err := db.AutoMigrate(&entity.Chat{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(store.dialogs["dialog-1"]).Error; err != nil {
				t.Fatal(err)
			}
			ctx := serviceTestContext(t, "tenant-owner", "tenant-owner")
			pipeline := &fakePipeline{resultChan: makeResultChan(AsyncChatResult{Answer: "ok", Final: true})}
			svc := &ChatSessionService{
				chatSessionDAO:    store,
				permissionChecker: store,
				pipeline:          pipeline,
				modelFactory: &aliasModelResolver{defaultModel: savedModel, ids: map[string]string{
					savedModel:                     "saved-row-id",
					"saved-row-id":                 "saved-row-id",
					"other-model@default@Provider": "other-row-id",
				}},
			}
			_, err := svc.ChatCompletions(ctx, "dialog-1", "", []map[string]any{{"role": "user", "content": "hi"}},
				"", nil, tt.model, tt.config, map[string]any{"store_history_messages": false}, false, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			// An inherited value must not become a request argument: those
			// identify the request when it is retried.
			if _, ok := pipeline.kwargs["repetition_penalty"]; ok != (tt.config != nil) {
				t.Fatalf("request arguments = %v", pipeline.kwargs)
			}
			got := BuildChatConfig(pipeline.chat, nil).RepetitionPenalty
			switch {
			case tt.want == nil && got != nil:
				t.Fatalf("repetition penalty = %v, want omitted", *got)
			case tt.want != nil && (got == nil || *got != *tt.want):
				t.Fatalf("repetition penalty = %v, want %v", got, *tt.want)
			}
		})
	}
}

func TestParseMessages_LegacyWrappedObject(t *testing.T) {
	got := parseMessages(json.RawMessage(`{"messages":[{"role":"assistant","content":"legacy"}]}`))
	if !reflect.DeepEqual(got, []map[string]interface{}{{"role": "assistant", "content": "legacy"}}) {
		t.Fatalf("messages=%#v", got)
	}
}

func TestBuildSessionPayload_EmptyCollectionsEncodeAsEmptyArrays(t *testing.T) {
	svc := &ChatSessionService{}
	payload := svc.buildSessionPayload(t.Context(), &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		Message:  nil,
		Source:   entity.ChatSessionSourceChatChannel,
	}, nil, false)

	if payload.Messages == nil {
		t.Fatal("messages is nil")
	}

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !strings.Contains(string(body), `"messages":[]`) {
		t.Fatalf("messages did not encode as empty array: %s", string(body))
	}
	if !strings.Contains(string(body), `"source":"chat_channel"`) {
		t.Fatalf("source did not encode as chat_channel: %s", string(body))
	}
	if strings.Contains(string(body), `"reference":`) {
		t.Fatalf("unexpected session reference: %s", string(body))
	}
}

func TestParseCollections_ReturnEmptySlicesForMissingOrNull(t *testing.T) {
	messageInputs := []json.RawMessage{
		nil,
		json.RawMessage(`null`),
		json.RawMessage(`{"messages":null}`),
	}
	for _, input := range messageInputs {
		got := parseMessages(input)
		if got == nil || len(got) != 0 {
			t.Fatalf("parseMessages(%s)=%#v", string(input), got)
		}
	}

}

func TestParseCollections_ReturnNilForMalformedData(t *testing.T) {
	messageInputs := []json.RawMessage{
		json.RawMessage(`not-json`),
		json.RawMessage(`{"unexpected":[]}`),
	}
	for _, input := range messageInputs {
		if got := parseMessages(input); got != nil {
			t.Fatalf("parseMessages(%s)=%#v, want nil", string(input), got)
		}
	}

}

// ===================================================================
// chunksFormat tests — verifies field normalization after the rewrite.
// ===================================================================

// TestChunksFormat_ContentPrefersContent pins Python's precedence in
// chunks_format: `get_value(chunk, "content", "content_with_weight")`
// (rag/prompts/generator.py:50) reads the display field FIRST and only falls
// back to the engine spelling. The two normally hold the same string, so the
// order is only observable when they differ.
func TestChunksFormat_ContentPrefersContent(t *testing.T) {
	svc := &ChatSessionService{}
	result := svc.chunksFormat(map[string]interface{}{
		"chunks": []map[string]interface{}{{
			"chunk_id":            "c1",
			"content":             "display text",
			"content_with_weight": "engine body",
		}},
	})
	if len(result) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(result))
	}
	if got := result[0]["content"]; got != "display text" {
		t.Fatalf("content=%v, want display text (Python reads content first)", got)
	}
}

func TestChunksFormat_NormalizesRawFieldNames(t *testing.T) {
	svc := &ChatSessionService{}
	ref := map[string]interface{}{
		"chunks": []map[string]interface{}{
			{
				"chunk_id":            "c1",
				"content_with_weight": "hello world",
				"content_ltks":        "hello world ltks",
				"doc_id":              "d1",
				"docnm_kwd":           "Document 1",
				"kb_id":               "kb1",
				"image_id":            "img1",
				"img_id":              "img2",
				"positions":           []int{0, 10},
				"position_int":        []int{1, 11},
				"doc_type_kwd":        "pdf",
				"similarity":          0.95,
				"vector_similarity":   0.9,
				"term_similarity":     0.85,
				"row_id":              "r1",
				"url":                 "http://example.com",
				"document_metadata":   map[string]interface{}{"author": "Alice"},
			},
		},
	}

	result := svc.chunksFormat(ref)
	if len(result) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(result))
	}
	c := result[0]

	if c["id"] != "c1" {
		t.Fatalf("id=%v", c["id"])
	}
	if c["content"] != "hello world" {
		t.Fatalf("content=%v", c["content"])
	}
	if c["document_id"] != "d1" {
		t.Fatalf("document_id=%v", c["document_id"])
	}
	if c["document_name"] != "Document 1" {
		t.Fatalf("document_name=%v", c["document_name"])
	}
	if c["dataset_id"] != "kb1" {
		t.Fatalf("dataset_id=%v", c["dataset_id"])
	}
	if c["image_id"] != "img1" {
		t.Fatalf("image_id=%v", c["image_id"])
	}
	if c["doc_type"] != "pdf" {
		t.Fatalf("doc_type=%v", c["doc_type"])
	}
	if c["similarity"] != 0.95 {
		t.Fatalf("similarity=%v", c["similarity"])
	}
	if c["url"] != "http://example.com" {
		t.Fatalf("url=%v", c["url"])
	}

	pos, ok := c["positions"].([]int)
	if !ok || len(pos) != 2 || pos[0] != 0 {
		t.Fatalf("positions=%v (%T)", c["positions"], c["positions"])
	}

	// Raw keys must be normalized away.
	if _, exists := c["content_with_weight"]; exists {
		t.Fatal("content_with_weight should not be present after normalization")
	}
	if _, exists := c["content_ltks"]; exists {
		t.Fatal("content_ltks should not be present after normalization")
	}
}

func TestChunksFormat_PreservesAlreadyNormalizedFields(t *testing.T) {
	svc := &ChatSessionService{}
	ref := map[string]interface{}{
		"chunks": []map[string]interface{}{
			{
				"id":            "c2",
				"content":       "already normalized",
				"document_id":   "d2",
				"document_name": "Doc 2",
			},
		},
	}

	result := svc.chunksFormat(ref)
	if len(result) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(result))
	}
	c := result[0]
	if c["id"] != "c2" {
		t.Fatalf("id=%v", c["id"])
	}
	if c["content"] != "already normalized" {
		t.Fatalf("content=%v", c["content"])
	}
}

func TestChunksFormat_EmptyReference(t *testing.T) {
	svc := &ChatSessionService{}

	if n := len(svc.chunksFormat(nil)); n != 0 {
		t.Fatalf("nil ref: expected 0, got %d", n)
	}
	if n := len(svc.chunksFormat(map[string]interface{}{})); n != 0 {
		t.Fatalf("empty ref: expected 0, got %d", n)
	}
	if n := len(svc.chunksFormat(map[string]interface{}{"chunks": nil})); n != 0 {
		t.Fatalf("nil chunks: expected 0, got %d", n)
	}
	if n := len(svc.chunksFormat(map[string]interface{}{"chunks": []map[string]interface{}{}})); n != 0 {
		t.Fatalf("empty chunks: expected 0, got %d", n)
	}
}

func TestChunksFormat_ChunksAsInterfaceSlice(t *testing.T) {
	svc := &ChatSessionService{}
	ref := map[string]interface{}{
		"chunks": []interface{}{
			map[string]interface{}{
				"chunk_id":            "c3",
				"content_with_weight": "from interface slice",
			},
		},
	}
	result := svc.chunksFormat(ref)
	if len(result) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(result))
	}
	if result[0]["id"] != "c3" {
		t.Fatalf("id=%v", result[0]["id"])
	}
	if result[0]["content"] != "from interface slice" {
		t.Fatalf("content=%v", result[0]["content"])
	}
}

func TestChunksFormat_IgnoresNonMapItems(t *testing.T) {
	svc := &ChatSessionService{}
	ref := map[string]interface{}{
		"chunks": []interface{}{
			"not a map",
			map[string]interface{}{
				"chunk_id":            "c4",
				"content_with_weight": "valid chunk",
			},
		},
	}
	result := svc.chunksFormat(ref)
	if len(result) != 1 {
		t.Fatalf("expected 1 chunk (non-maps skipped), got %d", len(result))
	}
	if result[0]["id"] != "c4" {
		t.Fatalf("id=%v", result[0]["id"])
	}
}

func TestChunksFormat_UnsupportedTypeReturnsEmpty(t *testing.T) {
	svc := &ChatSessionService{}
	ref := map[string]interface{}{"chunks": "not a slice"}
	result := svc.chunksFormat(ref)
	if len(result) != 0 {
		t.Fatalf("expected empty for string type, got %d", len(result))
	}
}

func drainResults(events []AsyncChatResult) <-chan AsyncChatResult {
	ch := make(chan AsyncChatResult, len(events))
	for _, e := range events {
		ch <- e
	}
	close(ch)
	return ch
}

func collectTestAnswer(t *testing.T, results <-chan AsyncChatResult) map[string]any {
	t.Helper()
	writer := &completionWriter{ctx: t.Context()}
	svc := ChatSessionService{pipeline: &fakePipeline{resultChan: results}}
	answer, err := svc.runCompletion(writer, &entity.Chat{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestAccumulateNonStreamAnswer_MetadataFromFinalEventOnly(t *testing.T) {
	// Intermediate events carry conflicting metadata; the response must
	// reflect only the final event's values.
	ans := collectTestAnswer(t, drainResults([]AsyncChatResult{
		{Answer: "partial ", AudioBinary: "intermediate-audio", Prompt: "intermediate-prompt", CreatedAt: 111},
		{Answer: "answer", Final: true, AudioBinary: "final-audio", Prompt: "final-prompt", CreatedAt: 222},
	}))
	if ans["audio_binary"] != "final-audio" {
		t.Fatalf("audio_binary=%v, want final-audio", ans["audio_binary"])
	}
	if ans["prompt"] != "final-prompt" {
		t.Fatalf("prompt=%v, want final-prompt", ans["prompt"])
	}
	if ans["created_at"] != float64(222) {
		t.Fatalf("created_at=%v, want 222", ans["created_at"])
	}
	if ans["answer"] != "answer" {
		t.Fatalf("answer=%v, want final decorated answer", ans["answer"])
	}
}

func TestAccumulateNonStreamAnswer_FinalEventOmitsMetadata(t *testing.T) {
	// The final event omits metadata; it must be assigned as-is (nil/zero)
	// rather than leaking values from intermediate events.
	ans := collectTestAnswer(t, drainResults([]AsyncChatResult{
		{Answer: "partial ", AudioBinary: "intermediate-audio", Prompt: "intermediate-prompt", CreatedAt: 111},
		{Answer: "full answer", Final: true},
	}))
	if ans["audio_binary"] != nil {
		t.Fatalf("audio_binary=%v, want nil", ans["audio_binary"])
	}
	if ans["prompt"] != "" {
		t.Fatalf("prompt=%v, want empty", ans["prompt"])
	}
	if _, ok := ans["created_at"]; ok {
		t.Fatalf("created_at should be omitted, got %v", ans["created_at"])
	}
}

func TestAccumulateNonStreamAnswer_AccumulatesDeltasUntilFinal(t *testing.T) {
	ans := collectTestAnswer(t, drainResults([]AsyncChatResult{
		{Answer: "Hello, "},
		{Answer: "world"},
	}))
	if ans["answer"] != "Hello, world" {
		t.Fatalf("answer=%v, want accumulated deltas", ans["answer"])
	}
	if ans["final"] != true {
		t.Fatalf("final=%v, want true", ans["final"])
	}
	if ref, _ := ans["reference"].(map[string]interface{}); ref != nil {
		t.Fatalf("reference=%v, want nil", ref)
	}
}

// ===================================================================
// Shared-session readonly rule (team-shared chats): only the chat owner
// (the dialog tenant) or the session's creator may mutate a session.
// ===================================================================

func newSharedChatReadonlyService() (*ChatSessionService, *fakeSessionStore) {
	store := newFakeSessionStore()
	// The chat is owned by tenant-owner and team-shared: "user-1" joined
	// that tenant, so the permission checker allows reads.
	store.dialogExists["tenant-owner|chat-1"] = true
	// The session was created by the chat owner, not by user-1.
	owner := "tenant-owner"
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		Name:     &owner,
		UserID:   &owner,
		Message:  json.RawMessage(`[{"role":"assistant","content":"Welcome!"}]`),
	}
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}
	return svc, store
}

func TestUpdateSession_SharedSessionReadonlyForTeammate(t *testing.T) {
	svc, store := newSharedChatReadonlyService()

	_, code, err := svc.UpdateSession(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "chat-1", "session-1", map[string]interface{}{"name": "renamed"})
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeNotFound {
		t.Fatalf("code=%v", code)
	}
	if len(store.updateCalled) != 0 {
		t.Fatalf("update calls=%d, want 0", len(store.updateCalled))
	}
}

func TestUpdateSession_SessionCreatorCanRenameInSharedChat(t *testing.T) {
	svc, store := newSharedChatReadonlyService()
	// Re-attribute the session to the requester: a team member may still
	// rename sessions they created themselves on the shared chat.
	store.sessions["session-1"].UserID = strPtr("user-1")
	store.chatACLs["user-1|chat-1"] = permission.ResourcePermissionWrite

	resp, code, err := svc.UpdateSession(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "chat-1", "session-1", map[string]interface{}{"name": "renamed"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if resp.Name == nil || *resp.Name != "renamed" {
		t.Fatalf("name=%v", resp.Name)
	}
}

func TestUpdateSession_ChatOwnerCanRenameAnySession(t *testing.T) {
	svc, store := newSharedChatReadonlyService()
	// The dialog tenant itself may manage every session of its chat.
	store.dialogExists["tenant-owner|chat-1"] = true

	_, code, err := svc.UpdateSession(permission.WithIdentity(t.Context(), "tenant-owner", permission.TenantIDFromContext(t.Context())), "chat-1", "session-1", map[string]interface{}{"name": "renamed"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
}

func TestDeleteSessions_SharedSessionReadonlyForTeammate(t *testing.T) {
	svc, store := newSharedChatReadonlyService()

	resp, msg, code, err := svc.DeleteSessions(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "chat-1", map[string]interface{}{"ids": []interface{}{"session-1"}})
	if err == nil || !strings.Contains(err.Error(), "Resource not found") {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeDataError {
		t.Fatalf("code=%v", code)
	}
	// The all-failed branch carries the detail in the error, not the message.
	_ = msg
	if _, stillThere := store.sessions["session-1"]; !stillThere {
		t.Fatalf("shared session should not be deleted by a team member")
	}
	if resp != nil {
		t.Fatalf("resp=%v, want nil", resp)
	}
}

func TestDeleteSessionMessage_SharedSessionReadonlyForTeammate(t *testing.T) {
	svc, _ := newSharedChatReadonlyService()

	_, code, err := svc.DeleteSessionMessage(permission.WithIdentity(t.Context(), "user-1", permission.TenantIDFromContext(t.Context())), "chat-1", "session-1", "msg-1")
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeNotFound {
		t.Fatalf("code=%v", code)
	}
}

func TestUpdateMessageFeedback_SharedSessionReadonlyForTeammate(t *testing.T) {
	svc, _ := newSharedChatReadonlyService()

	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	_, code, err := svc.UpdateMessageFeedback(ctx, "chat-1", "session-1", "msg-1", map[string]interface{}{"thumbup": true})
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeNotFound {
		t.Fatalf("code=%v", code)
	}
}

func TestChatCompletions_CancelledNonStreamDoesNotPersistBlankTurn(t *testing.T) {
	store := newFakeSessionStore()
	store.sessions["session-1"] = &entity.ChatSession{
		ID:       "session-1",
		DialogID: "chat-1",
		UserID:   strPtr("user-1"),
		Message:  json.RawMessage(`[{"role":"user","content":"hello"}]`),
	}
	store.dialogs["chat-1"] = &entity.Chat{
		ID:           "chat-1",
		TenantID:     "user-1",
		LLMID:        "chat@factory",
		LLMSetting:   entity.JSONMap{},
		PromptConfig: entity.JSONMap{"parameters": []interface{}{}},
	}
	store.dialogExists["user-1|chat-1"] = true

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Pipeline returns an empty channel because context was cancelled
	ch := make(chan AsyncChatResult)
	close(ch)
	pipeline := &fakePipeline{resultChan: ch}

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          pipeline,
	}

	_, _ = svc.ChatCompletions(permission.WithIdentity(ctx,
		"user-1", permission.TenantIDFromContext(ctx)),
		"chat-1",
		"session-1",
		nil,
		"cancelled question",
		nil, "", nil, nil,
		false, false, nil,
	)

	messages := parseMessages(store.sessions["session-1"].Message)
	if len(messages) != 1 || messages[0]["content"] != "hello" {
		t.Fatalf("unexpected messages after cancellation: %v", messages)
	}
}

func TestDisplayTextKeepsStreamedReasoning(t *testing.T) {
	raw := "<think>hmm</think>\n\n答案"
	if got, want := displayText(raw, "答案 [ID:0]"), "<think>hmm</think>\n\n答案 [ID:0]"; got != want {
		t.Fatalf("displayText = %q, want %q", got, want)
	}
	// A final answer that already carries think tags is used verbatim.
	if got := displayText(raw, "<think>x</think>y"); got != "<think>x</think>y" {
		t.Fatalf("displayText = %q", got)
	}
	// An empty final answer leaves the streamed text.
	if got := displayText(raw, ""); got != raw {
		t.Fatalf("displayText = %q, want the raw text", got)
	}
}

func TestMessagesForDisplayPrefersPresentationCopy(t *testing.T) {
	msgs := []map[string]interface{}{
		{"role": "user", "content": "q"},
		{"role": "assistant", "content": "raw chunk_id: c1", "content_display": "答案 [ID:0]"},
	}
	got := messagesForDisplay(msgs)
	if got[1]["content"] != "答案 [ID:0]" {
		t.Fatalf("content = %v, want the presentation copy", got[1]["content"])
	}
	if _, ok := got[1]["content_display"]; ok {
		t.Fatal("content_display must not leak to the client")
	}
	if got[0]["content"] != "q" {
		t.Fatalf("a message without a copy must be unchanged: %v", got[0]["content"])
	}
}

// TestSSEMarshalChunkCarriesTurnAccounting pins that the STREAM serializer copies the
// turn's accounting. It builds a fixed struct, so a field the producer sets and this
// forgets never reaches the live client — token usage reached a non-streamed benchmark
// while the UI (which streams) never saw it.
func TestSSEMarshalChunkCarriesTurnAccounting(t *testing.T) {
	ans := map[string]interface{}{
		"answer":           "hi",
		"final":            true,
		"usage":            &TurnUsage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12, LLMCalls: 3},
		"elapsed_seconds":  float64(4.5),
		"tool_call_counts": map[string]int{"search_bm25_chunks": 2},
		"retrieved_docids": []string{"d1"},
		"deep_read_chunks": 7,
		"compactions":      1,
	}
	var wrapper struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal([]byte(sseMarshalChunk(ans, "chat-1")), &wrapper); err != nil {
		t.Fatalf("chunk is not JSON: %v", err)
	}
	d := wrapper.Data
	if d["usage"] == nil {
		t.Error("stream chunk lost usage")
	}
	if got, _ := d["elapsed_seconds"].(float64); got != 4.5 {
		t.Errorf("elapsed_seconds = %v, want 4.5", d["elapsed_seconds"])
	}
	if d["tool_call_counts"] == nil || d["retrieved_docids"] == nil {
		t.Errorf("stream chunk lost retrieval accounting: %v", d)
	}
	if got, _ := d["deep_read_chunks"].(float64); got != 7 {
		t.Errorf("deep_read_chunks = %v, want 7", d["deep_read_chunks"])
	}
	// Mode 8's context-compaction count rides the final chunk too; the fixed struct
	// drops any field not copied here.
	if got, _ := d["compactions"].(float64); got != 1 {
		t.Errorf("compactions = %v, want 1", d["compactions"])
	}
	if got, _ := d["final"].(bool); !got {
		t.Error("final flag lost")
	}

	// A plain delta must not grow an empty accounting block.
	var plain struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal([]byte(sseMarshalChunk(map[string]interface{}{"answer": "x"}, "")), &plain); err != nil {
		t.Fatalf("chunk is not JSON: %v", err)
	}
	for _, k := range []string{"usage", "elapsed_seconds", "tool_call_counts", "rounds"} {
		if _, present := plain.Data[k]; present {
			t.Errorf("a plain delta grew %q: %v", k, plain.Data)
		}
	}
}
