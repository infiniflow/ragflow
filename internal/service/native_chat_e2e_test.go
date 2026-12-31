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

//go:build e2e

package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/migration"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/server"
	"ragflow/internal/server/bootstrap"
	"ragflow/internal/service"
	"ragflow/internal/service/historycodec"
	"ragflow/internal/service/nlp"
	"ragflow/internal/testutil"
	"ragflow/internal/tokenizer"
)

var extraCorpusCases []func(*testing.T, func(*testing.T, int, bool))

func TestNativeChatCorpus(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "turn-test")
	uri, tei := os.Getenv("RAGFLOW_INFINITY_URI"), os.Getenv("TEI_BASE_URL")
	base, model, key := os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_MODEL"), os.Getenv("OPENAI_API_KEY")
	if uri == "" || tei == "" || base == "" || model == "" || key == "" {
		t.Skip("requires Infinity, TEI and a chat completions model")
	}
	const embedding = "BAAI/bge-small-en-v1.5"
	t.Setenv("DOC_ENGINE", "infinity")
	t.Setenv("TEI_MODEL", embedding)
	t.Setenv("COMPOSE_PROFILES", "tei-cpu")
	configPath := filepath.Join(t.TempDir(), "service_conf.yaml")
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf("infinity:\n  uri: %q\n  db_name: native_chat_test\n", uri)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := server.Init(configPath); err != nil {
		t.Fatal(err)
	}
	server.GetConfig().ForceDocEngineType("infinity")
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
		t.Fatal(err)
	}
	defer tokenizer.Close()
	if err := tokenizer.InitCL100KEncoder(); err != nil {
		t.Fatal(err)
	}
	if err := nlp.InitQueryBuilderFromTokenizer(os.Getenv("RAGFLOW_DICT_PATH")); err != nil {
		t.Fatal(err)
	}
	if err := models.InitProviderManager(filepath.Join("..", "..", "conf", "models")); err != nil {
		t.Fatal(err)
	}
	owner := common.GenerateToken()
	ctx, cancel := context.WithTimeout(permission.WithIdentity(t.Context(), owner, owner), 4*time.Minute)
	defer cancel()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	previous := dao.DB
	dao.DB = db
	defer func() { dao.DB = previous }()
	if err := migration.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := engine.InitDocEngine(ctx); err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	bootstrap.InitializeRetrievalServices(service.NewMetadataService(), nil, service.NewModelFactory())
	status := "1"
	const kb = "nativechat"
	const doc = "contract"
	const title = "contract.txt"
	name := title
	extra, _ := json.Marshal(map[string]string{"base_url": base})
	for _, row := range []any{
		&entity.Tenant{ID: owner}, &entity.UserTenant{ID: "membership", UserID: owner, TenantID: owner, Role: "owner", LLMID: "model"},
		&entity.TenantModelProvider{ID: "provider", TenantID: owner, UserID: owner, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance", ProviderID: "provider", Status: "active", APIKey: common.EncryptedString(key), Extra: string(extra)},
		&entity.TenantModel{ID: "model", ModelName: model, ProviderID: "provider", InstanceID: "instance", Status: "active", ModelType: int(entity.ModelTypeChat), Extra: `{"tool_use":true}`},
		&entity.Knowledgebase{ID: kb, UserID: owner, CreatedBy: owner, TenantID: owner, Name: kb, EmbdID: embedding + "@Builtin", DocNum: 1, ChunkNum: 1, ParserConfig: entity.JSONMap{}, Status: &status},
		&entity.Document{ID: doc, KbID: kb, UserID: owner, CreatedBy: owner, ChunkNum: 1, Status: &status, Name: &name, ParserConfig: entity.JSONMap{}},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, owner, owner); err != nil {
		t.Fatal(err)
	}
	index := "ragflow_" + owner
	if err := engine.Get().CreateChunkStore(ctx, index, kb, 384, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	defer engine.Get().DropChunkStore(context.Background(), index, kb)
	const text = "The signed Northbridge contract has the approval code FERN-719."
	vectors, err := models.NewBuiltinModel(tei, embedding).Embed(ctx, nil, models.EmbedRequest{Texts: []string{text}}, &models.APIConfig{}, &models.EmbeddingConfig{}, nil)
	if err != nil || len(vectors) != 1 {
		t.Fatalf("embedding: %v", err)
	}
	tokens, err := tokenizer.Tokenize(text)
	if err != nil {
		t.Fatal(err)
	}
	chunks := []map[string]any{{"id": "f70119", "doc_id": doc, "kb_id": kb, "docnm_kwd": title, "content_with_weight": text, "content_ltks": tokens, "content_sm_ltks": tokens, "available_int": 1, "q_384_vec": vectors[0].Embedding}}
	if _, err := engine.Get().InsertChunks(ctx, chunks, index, kb, "English"); err != nil {
		t.Fatal(err)
	}
	s := service.NewChatSessionService()
	controlCtx, stopControl := context.WithCancel(ctx)
	waitControl := s.StartTurnControl(controlCtx)
	defer waitControl()
	defer stopControl()
	verifyStop := func(t *testing.T, chatID, sessionID string, level int, solo bool) {
		t.Helper()
		request, cancel := context.WithTimeout(service.WithTurnOptions(ctx, service.TurnOptions{Version: 1, ClientMessageID: "cancel"}), time.Minute)
		defer cancel()
		frames := make(chan string)
		go func() {
			defer close(frames)
			_, _ = s.ChatCompletions(request, chatID, sessionID, nil, "Find the signed Northbridge contract and describe it in a long poem of one hundred lines.", nil, "", nil, map[string]any{"reasoning": level}, false, true, frames)
		}()
		stopped, ended := false, false
		for frame := range frames {
			var envelope struct {
				Data struct {
					TurnID                 string `json:"turn_id"`
					AttemptID              string `json:"attempt_id"`
					Phase, Answer          string
					Final, Saved, Released bool
					Step                   *service.ThinkEvent `json:"think_event"`
				}
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(frame, "data:")), &envelope) != nil {
				continue
			}
			d := envelope.Data
			if d.Final {
				if ended || d.Phase != "interrupted" || !d.Saved || !d.Released {
					t.Fatalf("stop result %q saved=%t released=%t", d.Phase, d.Saved, d.Released)
				}
				ended = true
			} else if !stopped && (solo && d.Answer != "" || d.Step != nil && d.Step.Kind == "tool_call") {
				receipt, err := s.ChatTurn(request, chatID, sessionID, d.TurnID, service.TurnAction{Kind: "interrupt", OperationID: "stop", AttemptID: d.AttemptID})
				if err != nil || receipt["status"] != "stopping" {
					t.Fatalf("interrupt: %v %v", receipt, err)
				}
				stopped = true
			}
		}
		if !stopped || !ended {
			t.Fatalf("interrupt submitted=%t terminal=%t", stopped, ended)
		}
	}
	t.Run("solo_interrupt", func(t *testing.T) {
		chat := &entity.Chat{ID: common.GenerateToken(), UserID: owner, TenantID: owner, LLMID: "model", KBIDs: entity.JSONSlice{}, Status: &status, LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}}
		if err := db.Create(chat).Error; err != nil {
			t.Fatal(err)
		}
		session, _, err := s.CreateSession(ctx, chat.ID, map[string]any{"name": "solo"})
		if err != nil {
			t.Fatal(err)
		}
		verifyStop(t, chat.ID, session.ID, 0, true)
	})
	run := func(t *testing.T, level int, expectTools bool) {
		chat := &entity.Chat{ID: common.GenerateToken(), UserID: owner, TenantID: owner, LLMID: "model", KBIDs: entity.JSONSlice{kb}, Status: &status, DoRefer: "1", TopN: 6, TopK: 128, LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{"system": "Answer with citations from the following knowledge.\n{knowledge}", "parameters": []any{map[string]any{"key": "knowledge", "optional": false}}, "quote": true}}
		if err := db.Create(chat).Error; err != nil {
			t.Fatal(err)
		}
		session, _, err := s.CreateSession(ctx, chat.ID, map[string]any{"name": "contracts"})
		if err != nil {
			t.Fatal(err)
		}
		frames := make(chan string, 32)
		request := service.WithTurnOptions(ctx, service.TurnOptions{Version: 1, ClientMessageID: "question"})
		go func() {
			defer close(frames)
			_, _ = s.ChatCompletions(request, chat.ID, session.ID, nil, "What is the approval code of the signed Northbridge contract? Retrieve it from the corpus and cite the source.", nil, "", nil, map[string]any{"reasoning": level}, false, true, frames)
		}()
		var answer string
		var turnID string
		var snapshot json.RawMessage
		var seq, tools int
		for raw := range frames {
			var envelope struct {
				Code    int
				Message string
				Data    struct {
					Answer, Phase          string
					Seq                    int
					Final, Saved, Released bool
					Step                   *service.ThinkEvent `json:"think_event"`
					TurnID                 string              `json:"turn_id"`
					View                   json.RawMessage     `json:"turn_view"`
				}
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(raw, "data:")), &envelope); err != nil {
				continue
			}
			if envelope.Code != 0 {
				t.Fatal(envelope.Message)
			}
			data := envelope.Data
			seq++
			if data.Seq != seq {
				t.Errorf("seq=%d wanted %d", data.Seq, seq)
			}
			if data.Step != nil {
				tools++
			}
			if data.Final {
				answer = data.Answer
				turnID, snapshot = data.TurnID, data.View
				if !data.Saved || !data.Released || data.Phase != "completed" {
					t.Errorf("terminal phase=%s, saved=%t released=%t", data.Phase, data.Saved, data.Released)
				}
			}
		}
		if !strings.Contains(answer, "FERN-719") || expectTools && tools == 0 {
			t.Errorf("frames=%d tools=%d answer=%q", seq, tools, answer)
		}
		payload, _, err := s.GetSession(ctx, chat.ID, session.ID, historycodec.ConversationHistoryOptions{IncludeReference: true})
		if err != nil || len(payload.Messages) != 3 || payload.Messages[2]["content"] != answer {
			t.Fatalf("history mismatch: %v", err)
		}
		if payload.Messages[2]["turn_view"] != nil {
			t.Fatal("snapshot in history list")
		}
		if payload.Messages[2]["has_turn_view"] == true {
			view, err := s.TurnView(ctx, chat.ID, session.ID, turnID, true)
			if err != nil {
				t.Fatal(err)
			}
			stored, err := json.Marshal(view)
			var compact bytes.Buffer
			if err != nil || json.Compact(&compact, snapshot) != nil || !bytes.Equal(stored, compact.Bytes()) {
				t.Error("terminal and stored snapshots differ")
			}
		} else if tools > 0 {
			t.Error("tool history missing")
		}
		t.Logf("frames=%d tool events=%d", seq, tools)
		if level == 0 || level == 5 {
			t.Run("interrupt", func(t *testing.T) { verifyStop(t, chat.ID, session.ID, level, false) })
		}
	}
	for _, level := range []int{0, 5, 8} {
		t.Run(fmt.Sprintf("level%d", level), func(t *testing.T) { run(t, level, level == 5) })
	}
	for _, extra := range extraCorpusCases {
		extra(t, run)
	}
}
