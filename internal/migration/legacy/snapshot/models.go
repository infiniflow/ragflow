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

// Package snapshot holds the fixed Go metadata schema at the migration cutoff.
package snapshot

import (
	"encoding/json"
	"gorm.io/gorm"
	"ragflow/internal/entity"
	"time"
)

type API4Conversation struct {
	ID             string          `gorm:"column:id;primaryKey;size:32" json:"id"`
	Name           *string         `gorm:"column:name;size:255" json:"name,omitempty"`
	DialogID       string          `gorm:"column:dialog_id;size:32;not null;index" json:"dialog_id"`
	UserID         string          `gorm:"column:user_id;size:255;not null;index" json:"user_id"`
	ExpUserID      *string         `gorm:"column:exp_user_id;size:255;index" json:"exp_user_id,omitempty"`
	Message        json.RawMessage `gorm:"-" json:"message,omitempty"`
	Tokens         int             `gorm:"column:tokens" json:"tokens"`
	Source         *string         `gorm:"column:source;size:16" json:"source,omitempty"`
	AgentVersionID *string         `gorm:"column:agent_version_id;size:32;index" json:"agent_version_id"`
	RuntimeState   JSONMap         `gorm:"column:runtime_state;type:longtext" json:"-"`
	DSL            JSONMap         `gorm:"-" json:"dsl,omitempty"`
	Duration       float64         `gorm:"column:duration" json:"duration"`
	Round          int             `gorm:"column:round" json:"round"`
	ThumbUp        int             `gorm:"column:thumb_up" json:"thumb_up"`
	Errors         *string         `gorm:"column:errors;type:text" json:"errors,omitempty"`
	VersionTitle   *string         `gorm:"-" json:"version_title,omitempty"`
	BaseModel
}

func (API4Conversation) TableName() string {
	return "api_4_conversation"
}

type API4ConversationMessage struct {
	ConversationID string `gorm:"column:conversation_id;primaryKey;size:32;index:,composite:message_lookup,priority:1" json:"conversation_id"`
	Position       int    `gorm:"column:position;primaryKey;autoIncrement:false;index:,composite:message_lookup,priority:4" json:"position"`
	ConversationMessageFields
	Conversation API4Conversation `gorm:"foreignKey:ConversationID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (API4ConversationMessage) TableName() string {
	return "api_4_conversation_message"
}

type API4ConversationReference struct {
	ConversationID string           `gorm:"column:conversation_id;primaryKey;size:32" json:"conversation_id"`
	Position       int              `gorm:"column:position;primaryKey;autoIncrement:false" json:"position"`
	Reference      json.RawMessage  `gorm:"column:reference;type:longtext;not null" json:"reference"`
	MessagePos     *int             `gorm:"column:message_position" json:"-"`
	Conversation   API4Conversation `gorm:"foreignKey:ConversationID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (API4ConversationReference) TableName() string {
	return "api_4_conversation_reference"
}

type APIToken struct {
	TenantID string  `gorm:"column:tenant_id;size:32;not null;primaryKey" json:"tenant_id"`
	UserID   *string `gorm:"column:user_id;size:32" json:"user_id,omitempty"`
	Token    string  `gorm:"column:token;size:255;not null;primaryKey" json:"token"`
	DialogID *string `gorm:"column:dialog_id;size:32;index" json:"dialog_id,omitempty"`
	Source   *string `gorm:"column:source;size:16;index" json:"source,omitempty"`
	Beta     *string `gorm:"column:beta;size:255;index" json:"beta,omitempty"`
	BaseModel
}

func (APIToken) TableName() string {
	return "api_token"
}

type AgentWebhookCredential struct {
	ID        string     `gorm:"column:id;primaryKey;size:32" json:"id"`
	CanvasID  string     `gorm:"column:canvas_id;size:32;not null;uniqueIndex:idx_agent_webhook_credential_identity,priority:1" json:"canvas_id"`
	UserID    string     `gorm:"column:user_id;size:32;not null;uniqueIndex:idx_agent_webhook_credential_identity,priority:2" json:"user_id"`
	TenantID  string     `gorm:"column:tenant_id;size:32;not null;uniqueIndex:idx_agent_webhook_credential_identity,priority:3" json:"tenant_id"`
	TokenHash string     `gorm:"column:token_hash;size:64;not null;uniqueIndex:idx_agent_webhook_credential_hash" json:"-"`
	RevokedAt *time.Time `gorm:"column:revoked_at" json:"revoked_at,omitempty"`
	BaseModel
}

func (AgentWebhookCredential) TableName() string {
	return "agent_webhook_credential"
}

type BaseModel struct {
	CreateTime *int64     `gorm:"column:create_time;index" json:"create_time,omitempty"`
	CreateDate *time.Time `gorm:"column:create_date;index" json:"create_date,omitempty"`
	UpdateTime *int64     `gorm:"column:update_time;index" json:"update_time,omitempty"`
	UpdateDate *time.Time `gorm:"column:update_date;index" json:"update_date,omitempty"`
}

type CanvasTemplate struct {
	ID             string    `gorm:"column:id;primaryKey;size:32" json:"id"`
	Avatar         *string   `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	Title          JSONMap   `gorm:"column:title;type:longtext" json:"title"`
	Description    JSONMap   `gorm:"column:description;type:longtext" json:"description"`
	CanvasType     *string   `gorm:"column:canvas_type;size:32;index" json:"canvas_type,omitempty"`
	CanvasTypes    JSONSlice `gorm:"column:canvas_types;type:longtext" json:"canvas_types,omitempty"`
	CanvasCategory string    `gorm:"column:canvas_category;size:32;not null;default:agent_canvas;index" json:"canvas_category"`
	DSL            JSONMap   `gorm:"column:dsl;type:longtext" json:"dsl,omitempty"`
	BaseModel
}

func (CanvasTemplate) TableName() string {
	return "canvas_template"
}

type Chat struct {
	ID          string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID      string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID    string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name        *string `gorm:"column:name;size:255;index" json:"name,omitempty"`
	Description *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	Icon        *string `gorm:"column:icon;type:longtext" json:"icon,omitempty"`
	Language    *string `gorm:"column:language;size:32;index" json:"language,omitempty"`
	LLMID       string  `gorm:"column:llm_id;size:128;not null" json:"llm_id"`
	TenantLLMID *string `gorm:"column:tenant_llm_id;size:35;index" json:"tenant_llm_id,omitempty"`

	TenantDecisionID *string `gorm:"column:tenant_decision_id;size:35;index" json:"tenant_decision_id,omitempty"`
	LLMSetting       JSONMap `gorm:"column:llm_setting;type:longtext;not null" json:"llm_setting"`

	DecisionID     *string  `gorm:"column:decision_id;size:256" json:"decision_id,omitempty"`
	PromptType     string   `gorm:"column:prompt_type;size:16;not null;default:'simple';index" json:"prompt_type"`
	PromptConfig   JSONMap  `gorm:"column:prompt_config;type:longtext;not null" json:"prompt_config"`
	MetaDataFilter *JSONMap `gorm:"column:meta_data_filter;type:longtext" json:"meta_data_filter,omitempty"`

	SimilarityThreshold    float64   `gorm:"column:similarity_threshold" json:"similarity_threshold"`
	VectorSimilarityWeight float64   `gorm:"column:vector_similarity_weight" json:"vector_similarity_weight"`
	TopN                   int64     `gorm:"column:top_n" json:"top_n"`
	RerankCandidatesCount  int64     `gorm:"column:rerank_candidates_count" json:"rerank_candidates_count"`
	TopK                   int64     `gorm:"column:top_k" json:"top_k"`
	DoRefer                string    `gorm:"column:do_refer;size:1;not null" json:"do_refer"`
	RerankID               string    `gorm:"column:rerank_id;size:128;not null;default:''" json:"rerank_id"`
	TenantRerankID         *string   `gorm:"column:tenant_rerank_id;size:35;index" json:"tenant_rerank_id,omitempty"`
	KBIDs                  JSONSlice `gorm:"column:kb_ids;type:longtext;not null" json:"kb_ids"`
	Status                 *string   `gorm:"column:status;size:1;index" json:"status,omitempty"`
	OperatorPermission     int32     `gorm:"-" json:"operator_permission"`
	BaseModel
}

func (Chat) TableName() string {
	return "dialog"
}

type ChatChannel struct {
	ID       string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID   string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name     string  `gorm:"column:name;size:128;not null" json:"name"`
	Channel  string  `gorm:"column:channel;size:128;not null;index" json:"channel"`
	Config   JSONMap `gorm:"column:config;type:longtext;not null" json:"config"`
	ChatID   *string `gorm:"column:chat_id;size:32;index" json:"chat_id,omitempty"`
	AgentID  *string `gorm:"column:agent_id;size:32;index" json:"agent_id,omitempty"`
	Status   int     `gorm:"column:status;index;default:1" json:"status,omitempty"`
	BaseModel
}

func (ChatChannel) TableName() string {
	return "chat_channel"
}

type ChatSession struct {
	ID       string            `gorm:"column:id;primaryKey;size:32" json:"id"`
	DialogID string            `gorm:"column:dialog_id;size:32;not null;index" json:"dialog_id"`
	Name     *string           `gorm:"column:name;size:255;index" json:"name,omitempty"`
	Message  json.RawMessage   `gorm:"-" json:"message,omitempty"`
	UserID   *string           `gorm:"column:user_id;size:255;index" json:"user_id,omitempty"`
	Source   ChatSessionSource `gorm:"column:source;size:32;not null;default:normal" json:"source"`
	BaseModel
}

func (ChatSession) TableName() string {
	return "conversation"
}

type CodexThreadMap struct {
	TenantID  string `gorm:"column:tenant_id;primaryKey;size:64" json:"tenant_id"`
	SessionID string `gorm:"column:session_id;primaryKey;size:64" json:"session_id"`
	ThreadID  string `gorm:"column:thread_id;size:64;not null" json:"thread_id"`
}

func (CodexThreadMap) TableName() string { return "codex_thread_map" }

type CompilationTemplate struct {
	ID          string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID      string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID    *string `gorm:"column:tenant_id;size:32;index" json:"tenant_id,omitempty"`
	GroupID     *string `gorm:"column:group_id;size:32;index" json:"group_id,omitempty"`
	Name        string  `gorm:"column:name;size:128;not null;index" json:"name"`
	Description *string `gorm:"column:description;type:text" json:"description,omitempty"`
	Kind        string  `gorm:"column:kind;size:64;not null;index" json:"kind"`
	Config      JSONMap `gorm:"column:config;type:text;not null" json:"config"`
	IsBuiltin   bool    `gorm:"column:is_builtin;not null;default:false;index" json:"is_builtin"`
	Status      *string `gorm:"column:status;size:1;default:1;index" json:"status,omitempty"`
	BaseModel
}

func (CompilationTemplate) TableName() string {
	return "compilation_template"
}

type CompilationTemplateGroup struct {
	ID          string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID      string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID    string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name        string  `gorm:"column:name;size:128;not null;index" json:"name"`
	Description *string `gorm:"column:description;type:text" json:"description,omitempty"`
	Scope       string  `gorm:"column:scope;size:16;not null;index" json:"scope"`
	Status      *string `gorm:"column:status;size:1;default:1;index" json:"status,omitempty"`
	BaseModel
}

func (CompilationTemplateGroup) TableName() string {
	return "compilation_template_group"
}

type Connector struct {
	ID            string          `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID        string          `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID      string          `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name          string          `gorm:"column:name;size:128;not null" json:"name"`
	Source        string          `gorm:"column:source;size:128;not null;index" json:"source"`
	InputType     string          `gorm:"column:input_type;size:128;not null;index" json:"input_type"`
	Config        ConnectorConfig `gorm:"column:config;type:longtext;not null" json:"config"`
	RefreshFreq   int64           `gorm:"column:refresh_freq;default:0" json:"refresh_freq"`
	PruneFreq     int64           `gorm:"column:prune_freq;default:0" json:"prune_freq"`
	TimeoutSecs   int64           `gorm:"column:timeout_secs;default:3600" json:"timeout_secs"`
	IndexingStart *time.Time      `gorm:"column:indexing_start;index" json:"indexing_start,omitempty"`
	Status        string          `gorm:"column:status;size:16;not null;default:schedule;index" json:"status"`
	BaseModel
}

func (Connector) TableName() string {
	return "connector"
}

type Connector2Kb struct {
	ID          string `gorm:"column:id;primaryKey;size:32" json:"id"`
	ConnectorID string `gorm:"column:connector_id;size:32;not null;index" json:"connector_id"`
	KbID        string `gorm:"column:kb_id;size:32;not null;index" json:"kb_id"`
	AutoParse   string `gorm:"column:auto_parse;size:1;not null;default:1" json:"auto_parse"`
	BaseModel
}

func (Connector2Kb) TableName() string {
	return "connector2kb"
}

type ConversationMessage struct {
	ConversationID string `gorm:"column:conversation_id;primaryKey;size:32;index:,composite:message_lookup,priority:1" json:"conversation_id"`
	Position       int    `gorm:"column:position;primaryKey;autoIncrement:false;index:,composite:message_lookup,priority:4" json:"position"`
	ConversationMessageFields
	Conversation ChatSession `gorm:"foreignKey:ConversationID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (ConversationMessage) TableName() string {
	return "conversation_message"
}

type ConversationReference struct {
	ConversationID string          `gorm:"column:conversation_id;primaryKey;size:32" json:"conversation_id"`
	Position       int             `gorm:"column:position;primaryKey;autoIncrement:false" json:"position"`
	Reference      json.RawMessage `gorm:"column:reference;type:longtext;not null" json:"reference"`
	MessagePos     *int            `gorm:"column:message_position" json:"-"`
	Conversation   ChatSession     `gorm:"foreignKey:ConversationID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (ConversationReference) TableName() string {
	return "conversation_reference"
}

type Document struct {
	ID                string     `gorm:"column:id;primaryKey;size:32" json:"id"`
	Thumbnail         *string    `gorm:"column:thumbnail;type:longtext" json:"thumbnail,omitempty"`
	KbID              string     `gorm:"column:kb_id;size:256;not null;index" json:"kb_id"`
	UserID            string     `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	ParserID          string     `gorm:"column:parser_id;size:32;not null;index" json:"parser_id"`
	PipelineID        *string    `gorm:"column:pipeline_id;size:32;index" json:"pipeline_id,omitempty"`
	PipelineVersionID *string    `gorm:"column:pipeline_version_id;size:32;index" json:"pipeline_version_id,omitempty"`
	ParserConfig      JSONMap    `gorm:"column:parser_config;type:longtext;not null" json:"parser_config"`
	SourceType        string     `gorm:"column:source_type;size:128;not null;default:local;index" json:"source_type"`
	Type              string     `gorm:"column:type;size:32;not null;index" json:"type"`
	CreatedBy         string     `gorm:"column:created_by;size:32;not null;index" json:"created_by"`
	Name              *string    `gorm:"column:name;size:255;index" json:"name,omitempty"`
	Location          *string    `gorm:"column:location;size:255;index" json:"location,omitempty"`
	Size              int64      `gorm:"column:size;default:0;index" json:"size"`
	TokenNum          int64      `gorm:"column:token_num;default:0;index" json:"token_num"`
	ChunkNum          int64      `gorm:"column:chunk_num;default:0;index" json:"chunk_num"`
	Progress          float64    `gorm:"column:progress;default:0;index" json:"progress"`
	ProgressMsg       *string    `gorm:"column:progress_msg;type:longtext" json:"progress_msg,omitempty"`
	ProcessBeginAt    *time.Time `gorm:"column:process_begin_at;index" json:"process_begin_at,omitempty"`
	ProcessDuration   float64    `gorm:"column:process_duration;default:0" json:"process_duration"`
	ContentHash       *string    `gorm:"column:content_hash;size:32;index;default:''" json:"content_hash,omitempty"`
	Suffix            string     `gorm:"column:suffix;size:32;not null;index" json:"suffix"`
	Status            *string    `gorm:"column:status;size:1;index;default:'1'" json:"status,omitempty"`

	RestoredVersion *int64 `gorm:"column:restored_version" json:"restored_version,omitempty"`

	RestoredFromParse bool `gorm:"-" json:"-"`
	BaseModel
}

func (Document) TableName() string {
	return "document"
}

type File struct {
	ID         string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	ParentID   string  `gorm:"column:parent_id;size:32;not null;index" json:"parent_id"`
	UserID     string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID   string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	CreatedBy  string  `gorm:"column:created_by;size:32;not null;index" json:"created_by"`
	Name       string  `gorm:"column:name;size:255;not null;index" json:"name"`
	Location   *string `gorm:"column:location;size:255;index" json:"location,omitempty"`
	Size       int64   `gorm:"column:size;default:0;index" json:"size"`
	Type       string  `gorm:"column:type;size:32;not null;index" json:"type"`
	SourceType string  `gorm:"column:source_type;size:128;not null;default:'';index" json:"source_type"`
	BaseModel
}

func (File) TableName() string {
	return "file"
}

type File2Document struct {
	ID         string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	FileID     *string `gorm:"column:file_id;size:32;index" json:"file_id,omitempty"`
	DocumentID *string `gorm:"column:document_id;size:32;index" json:"document_id,omitempty"`
	BaseModel
}

func (File2Document) TableName() string {
	return "file2document"
}

type IngestionTask struct {
	ID         string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID     string  `gorm:"column:user_id;size:32;not null;index:idx_ingestion_task_user_id" json:"user_id"`
	DocumentID string  `gorm:"column:document_id;size:32;not null;uniqueIndex:idx_ingestion_task_document_id" json:"document_id"`
	DatasetID  string  `gorm:"column:dataset_id;size:32;not null;index:idx_ingestion_task_dataset_status,priority:1" json:"dataset_id"`
	Schema     JSONMap `gorm:"column:schema;type:longtext" json:"schema"`
	Status     string  `gorm:"column:status;size:32;not null;index:idx_ingestion_task_dataset_status,priority:2;index:idx_ingestion_task_status" json:"status"`

	ComponentTotal int `gorm:"column:component_total;default:0" json:"component_total"`

	PipelineLogID *string `gorm:"column:pipeline_log_id;size:32" json:"-"`
	BaseModel
}

func (IngestionTask) TableName() string {
	return "ingestion_task"
}

type IngestionTaskLog struct {
	ID            int     `gorm:"column:id;primaryKey;autoIncrement;index:idx_ingestion_task_log_pipeline_id,priority:2" json:"id"`
	TaskID        string  `gorm:"column:task_id;size:32;not null;index" json:"task_id"`
	PipelineLogID *string `gorm:"column:pipeline_log_id;size:32;index:idx_ingestion_task_log_pipeline_id,priority:1" json:"pipeline_log_id,omitempty"`
	Checkpoint    JSONMap `gorm:"column:checkpoint;type:longtext;not null" json:"checkpoint"`
	Phase         int     `gorm:"column:phase" json:"phase"`
	EventType     int     `gorm:"column:event_type;not null;default:4" json:"event_type"`
	Component     string  `gorm:"column:component;size:64;index" json:"component"`
	Message       string  `gorm:"column:message;type:text" json:"message"`
	BaseModel
}

func (IngestionTaskLog) TableName() string {
	return "ingestion_task_log"
}

type InvitationCode struct {
	ID        string     `gorm:"column:id;primaryKey;size:32" json:"id"`
	Code      string     `gorm:"column:code;size:32;not null;index" json:"code"`
	VisitTime *time.Time `gorm:"column:visit_time;index" json:"visit_time,omitempty"`
	UserID    *string    `gorm:"column:user_id;size:32;index" json:"user_id,omitempty"`
	TenantID  *string    `gorm:"column:tenant_id;size:32;index" json:"tenant_id,omitempty"`
	Status    *string    `gorm:"column:status;size:1;index" json:"status,omitempty"`
	BaseModel
}

func (InvitationCode) TableName() string {
	return "invitation_code"
}

type KnowledgeCompileBacklog struct {
	KnowledgeCompileEntry `gorm:"embedded"`
}

func (KnowledgeCompileBacklog) TableName() string { return "knowledge_compile_docs_backlog" }

type KnowledgeCompileDataset struct {
	DatasetID      string     `gorm:"primaryKey;column:dataset_id;size:64" json:"dataset_id"`
	TenantID       string     `gorm:"column:tenant_id;size:64;not null;default:''" json:"tenant_id"`
	ClaimOwner     string     `gorm:"column:claim_owner;size:64;not null;default:''" json:"claim_owner"`
	ClaimToken     string     `gorm:"column:claim_token;size:64;not null;default:''" json:"claim_token"`
	ClaimExpiresAt *time.Time `gorm:"column:claim_expires_at;default:null" json:"claim_expires_at"`
	Priority       int        `gorm:"column:priority;not null;default:0" json:"priority"`

	State string `gorm:"column:state;size:16;not null;default:'idle'" json:"state"`

	ErrorMsg     string  `gorm:"column:error_msg;type:text;not null" json:"error_msg"`
	Progress     float64 `gorm:"column:progress;not null;default:0" json:"progress"`
	CurrentPhase string  `gorm:"column:current_phase;size:64;not null;default:''" json:"current_phase"`
	ProgressMsg  string  `gorm:"column:progress_msg;type:text;not null" json:"progress_msg"`

	LastCompletedAt *time.Time `gorm:"column:last_completed_at;default:null" json:"last_completed_at"`
	CreatedAt       time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

func (KnowledgeCompileDataset) TableName() string { return "knowledge_compile_docs" }

type KnowledgeCompileEntry struct {
	DatasetID     string   `gorm:"column:dataset_id;size:64;not null;index:,composite:queue,priority:1" json:"dataset_id"`
	DocID         string   `gorm:"column:doc_id;size:64;not null" json:"doc_id"`
	QueuePosition int64    `gorm:"column:queue_position;not null;index:,composite:queue,priority:2" json:"queue_position"`
	EventType     string   `gorm:"column:event_type;size:32;not null" json:"event_type"`
	Variants      []string `gorm:"column:variants;type:longtext;serializer:json" json:"variants,omitempty"`
	TaskTypes     []string `gorm:"column:task_types;type:longtext;serializer:json" json:"task_types,omitempty"`
}

type KnowledgeCompileInflight struct {
	KnowledgeCompileEntry `gorm:"embedded"`
}

func (KnowledgeCompileInflight) TableName() string { return "knowledge_compile_docs_inflight" }

type Knowledgebase struct {
	ID           string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Avatar       *string `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	UserID       string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID     string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name         string  `gorm:"column:name;size:128;not null;index" json:"name"`
	Language     *string `gorm:"column:language;size:32;index;default:'English'" json:"language,omitempty"`
	Description  *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	EmbdID       string  `gorm:"column:embd_id;size:128;not null;index" json:"embd_id"`
	TenantEmbdID *string `gorm:"column:tenant_embd_id;size:35;index" json:"tenant_embd_id,omitempty"`
	Permission   string  `gorm:"column:permission;size:16;not null;default:me;index" json:"permission"`
	CreatedBy    string  `gorm:"column:created_by;size:32;not null;index" json:"created_by"`
	DocNum       int64   `gorm:"column:doc_num;default:0;index" json:"doc_num"`
	TokenNum     int64   `gorm:"column:token_num;default:0;index" json:"token_num"`
	ChunkNum     int64   `gorm:"column:chunk_num;default:0;index" json:"chunk_num"`

	Version                int64      `gorm:"column:version;not null;default:0" json:"version"`
	SimilarityThreshold    float64    `gorm:"column:similarity_threshold;default:0.2;index" json:"similarity_threshold"`
	VectorSimilarityWeight float64    `gorm:"column:vector_similarity_weight;default:0.3;index" json:"vector_similarity_weight"`
	ParserID               string     `gorm:"column:parser_id;size:32;not null;default:general;index" json:"parser_id"`
	PipelineID             *string    `gorm:"column:pipeline_id;size:32;index" json:"pipeline_id,omitempty"`
	PipelineVersionID      *string    `gorm:"column:pipeline_version_id;size:32;index" json:"pipeline_version_id,omitempty"`
	ParserConfig           JSONMap    `gorm:"column:parser_config;type:json" json:"parser_config"`
	Pagerank               int64      `gorm:"column:pagerank;default:0" json:"pagerank"`
	GraphragTaskID         *string    `gorm:"column:graphrag_task_id;size:32;index" json:"graphrag_task_id,omitempty"`
	GraphragTaskFinishAt   *time.Time `gorm:"column:graphrag_task_finish_at" json:"graphrag_task_finish_at,omitempty"`
	RaptorTaskID           *string    `gorm:"column:raptor_task_id;size:32;index" json:"raptor_task_id,omitempty"`
	RaptorTaskFinishAt     *time.Time `gorm:"column:raptor_task_finish_at;type:datetime" json:"raptor_task_finish_at,omitempty"`
	MindmapTaskID          *string    `gorm:"column:mindmap_task_id;size:32;index" json:"mindmap_task_id,omitempty"`
	MindmapTaskFinishAt    *time.Time `gorm:"column:mindmap_task_finish_at;type:datetime" json:"mindmap_task_finish_at,omitempty"`
	WikiTaskID             *string    `gorm:"column:wiki_task_id;size:32;index" json:"wiki_task_id,omitempty"`
	WikiTaskFinishAt       *time.Time `gorm:"column:wiki_task_finish_at" json:"wiki_task_finish_at,omitempty"`
	SkillTaskID            *string    `gorm:"column:skill_task_id;size:32;index" json:"skill_task_id,omitempty"`
	SkillTaskFinishAt      *time.Time `gorm:"column:skill_task_finish_at" json:"skill_task_finish_at,omitempty"`

	StructureGraphTaskID         *string    `gorm:"column:structure_graph_task_id;size:32;index" json:"structure_graph_task_id,omitempty"`
	StructureGraphTaskFinishAt   *time.Time `gorm:"column:structure_graph_task_finish_at" json:"structure_graph_task_finish_at,omitempty"`
	StructureMindmapTaskID       *string    `gorm:"column:structure_mindmap_task_id;size:32;index" json:"structure_mindmap_task_id,omitempty"`
	StructureMindmapTaskFinishAt *time.Time `gorm:"column:structure_mindmap_task_finish_at" json:"structure_mindmap_task_finish_at,omitempty"`
	TimelineTaskID               *string    `gorm:"column:timeline_task_id;size:32;index" json:"timeline_task_id,omitempty"`
	TimelineTaskFinishAt         *time.Time `gorm:"column:timeline_task_finish_at" json:"timeline_task_finish_at,omitempty"`
	SessionGraphTaskID           *string    `gorm:"column:session_graph_task_id;size:32;index" json:"session_graph_task_id,omitempty"`
	SessionGraphTaskFinishAt     *time.Time `gorm:"column:session_graph_task_finish_at" json:"session_graph_task_finish_at,omitempty"`
	SessionEssenceTaskID         *string    `gorm:"column:session_essence_task_id;size:32;index" json:"session_essence_task_id,omitempty"`
	SessionEssenceTaskFinishAt   *time.Time `gorm:"column:session_essence_task_finish_at" json:"session_essence_task_finish_at,omitempty"`
	OperatorPermission           int32      `gorm:"-" json:"operator_permission,omitempty"`
	Status                       *string    `gorm:"column:status;size:1;index;default:'1'" json:"status,omitempty"`
	BaseModel
}

func (kb *Knowledgebase) TableName() string {
	return "knowledgebase"
}

type LLM struct {
	LLMName   string  `gorm:"column:llm_name;size:128;not null;primaryKey" json:"llm_name"`
	ModelType string  `gorm:"column:model_type;size:128;not null;index" json:"model_type"`
	FID       string  `gorm:"column:fid;size:128;not null;primaryKey" json:"fid"`
	MaxTokens int64   `gorm:"column:max_tokens;default:0" json:"max_tokens"`
	Tags      string  `gorm:"column:tags;size:255;not null;index" json:"tags"`
	IsTools   bool    `gorm:"column:is_tools;default:false" json:"is_tools"`
	Status    *string `gorm:"column:status;size:1;index;default:'1'" json:"status,omitempty"`
	BaseModel
}

func (LLM) TableName() string {
	return "llm"
}

type LLMFactories struct {
	Name   string  `gorm:"column:name;primaryKey;size:128" json:"name"`
	Logo   *string `gorm:"column:logo;type:longtext" json:"logo,omitempty"`
	Tags   string  `gorm:"column:tags;size:255;not null;index" json:"tags"`
	Rank   int64   `gorm:"column:rank;default:0" json:"rank"`
	Status *string `gorm:"column:status;size:1;index" json:"status,omitempty"`
	BaseModel
}

func (LLMFactories) TableName() string {
	return "llm_factories"
}

type License struct {
	ID        string    `gorm:"column:id;size:128;not null;primaryKey" json:"id"`
	License   string    `gorm:"column:encrypted_data;type:longtext;not null" json:"encrypted_data"`
	CreatedAt time.Time `gorm:"column:created_at;type:timestamp;default:CURRENT_TIMESTAMP" json:"created_at"`
}

func (License) TableName() string {
	return "license"
}

type MCPServer struct {
	ID          string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Name        string  `gorm:"column:name;size:255;not null" json:"name"`
	UserID      string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID    string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	URL         string  `gorm:"column:url;size:2048;not null" json:"url"`
	ServerType  string  `gorm:"column:server_type;size:32;not null" json:"server_type"`
	Description *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	Variables   JSONMap `gorm:"column:variables;type:longtext" json:"variables,omitempty"`
	Headers     JSONMap `gorm:"column:headers;type:longtext" json:"headers,omitempty"`
	BaseModel
}

func (MCPServer) TableName() string {
	return "mcp_server"
}

type Memory struct {
	ID                 string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Name               string  `gorm:"column:name;size:128;not null" json:"name"`
	Avatar             *string `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	UserID             string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID           string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	MemoryType         int64   `gorm:"column:memory_type;default:1;index" json:"memory_type"`
	StorageType        string  `gorm:"column:storage_type;size:32;not null;default:table;index" json:"storage_type"`
	EmbdID             string  `gorm:"column:embd_id;size:128;not null" json:"embd_id"`
	TenantEmbdID       *string `gorm:"column:tenant_embd_id;size:35;index" json:"tenant_embd_id,omitempty"`
	LLMID              string  `gorm:"column:llm_id;size:128;not null" json:"llm_id"`
	TenantLLMID        *string `gorm:"column:tenant_llm_id;size:35;index" json:"tenant_llm_id,omitempty"`
	Permissions        string  `gorm:"column:permissions;size:16;not null;default:me;index" json:"permissions"`
	Description        *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	MemorySize         int64   `gorm:"column:memory_size;default:5242880;not null" json:"memory_size"`
	ForgettingPolicy   string  `gorm:"column:forgetting_policy;size:32;not null;default:FIFO" json:"forgetting_policy"`
	Temperature        float64 `gorm:"column:temperature;default:0.5;not null" json:"temperature"`
	SystemPrompt       *string `gorm:"column:system_prompt;type:longtext" json:"system_prompt,omitempty"`
	UserPrompt         *string `gorm:"column:user_prompt;type:longtext" json:"user_prompt,omitempty"`
	OperatorPermission int32   `gorm:"-" json:"operator_permission,omitempty"`
	BaseModel
}

func (Memory) TableName() string {
	return "memory"
}

type MemoryTask struct {
	TaskID         string          `gorm:"column:task_id;primaryKey;size:32" json:"task_id"`
	MemoryID       string          `gorm:"column:memory_id;size:32;not null;index" json:"memory_id"`
	SourceID       int64           `gorm:"column:source_id;not null" json:"source_id"`
	Input          JSONMap         `gorm:"column:input;type:longtext;not null" json:"input"`
	State          MemoryTaskState `gorm:"column:state;size:16;not null;default:'pending';index:idx_memory_task_due,priority:1" json:"state"`
	Extraction     JSONSlice       `gorm:"column:extraction;type:longtext" json:"extraction,omitempty"`
	NextRetryAt    *time.Time      `gorm:"column:next_retry_at;default:null;index:idx_memory_task_due,priority:2" json:"next_retry_at,omitempty"`
	AttemptCount   int             `gorm:"column:attempt_count;not null;default:0" json:"attempt_count"`
	LeaseOwner     string          `gorm:"column:lease_owner;size:128;not null;default:''" json:"lease_owner"`
	LeaseExpiresAt *time.Time      `gorm:"column:lease_expires_at;default:null;index" json:"lease_expires_at,omitempty"`
	LastError      string          `gorm:"column:last_error;type:text;not null" json:"last_error"`
	BaseModel
}

func (MemoryTask) TableName() string { return "memory_task" }

type PipelineOperationLog struct {
	ID         string `gorm:"column:id;primaryKey;size:32" json:"id"`
	DocumentID string `gorm:"column:document_id;size:32;index;uniqueIndex:idx_pipeline_operation_log_document_run,priority:1" json:"document_id"`

	RunCount          *int       `gorm:"column:run_count;uniqueIndex:idx_pipeline_operation_log_document_run,priority:2" json:"run_count,omitempty"`
	TenantID          string     `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	KbID              string     `gorm:"column:kb_id;size:32;not null;index" json:"kb_id"`
	PipelineID        *string    `gorm:"column:pipeline_id;size:32;index" json:"pipeline_id,omitempty"`
	PipelineTitle     *string    `gorm:"column:pipeline_title;size:255;index" json:"pipeline_title,omitempty"`
	PipelineVersionID *string    `gorm:"column:pipeline_version_id;size:32" json:"pipeline_version_id,omitempty"`
	ParserID          string     `gorm:"column:parser_id;size:32;not null;index" json:"parser_id"`
	DocumentName      string     `gorm:"column:document_name;size:255;not null" json:"document_name"`
	DocumentSuffix    string     `gorm:"column:document_suffix;size:255;not null" json:"document_suffix"`
	DocumentType      string     `gorm:"column:document_type;size:255;not null" json:"document_type"`
	SourceFrom        string     `gorm:"column:source_from;size:255;not null" json:"source_from"`
	Progress          float64    `gorm:"column:progress;default:0;index" json:"progress"`
	ProgressMsg       *string    `gorm:"column:progress_msg;type:longtext" json:"progress_msg,omitempty"`
	ProcessBeginAt    *time.Time `gorm:"column:process_begin_at;index" json:"process_begin_at,omitempty"`

	ProcessDuration float64 `gorm:"column:process_duration;default:0" json:"process_duration"`
	DSL             JSONMap `gorm:"column:dsl;type:longtext" json:"dsl,omitempty"`
	TaskType        string  `gorm:"column:task_type;size:32;not null;default:''" json:"task_type"`
	OperationStatus string  `gorm:"column:operation_status;size:32;not null" json:"operation_status"`
	Avatar          *string `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	Status          *string `gorm:"column:status;size:1;index" json:"status,omitempty"`
	BaseModel
}

func (PipelineOperationLog) TableName() string {
	return "pipeline_operation_log"
}

type Search struct {
	ID                 string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Avatar             *string `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	UserID             string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID           string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name               string  `gorm:"column:name;size:128;not null;index" json:"name"`
	Description        *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	CreatedBy          string  `gorm:"column:created_by;size:32;not null;index" json:"created_by"`
	SearchConfig       JSONMap `gorm:"column:search_config;type:longtext;not null" json:"search_config"`
	Status             *string `gorm:"column:status;size:1;index" json:"status,omitempty"`
	OperatorPermission int32   `gorm:"-" json:"operator_permission,omitempty"`
	BaseModel
}

func (Search) TableName() string {
	return "search"
}

type SkillSearchConfig struct {
	ID                     string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	TenantID               string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	SpaceID                string  `gorm:"column:space_id;size:128;not null;default:'default';index" json:"space_id"`
	EmbdID                 string  `gorm:"column:embd_id;size:128;not null" json:"embd_id"`
	Status                 string  `gorm:"column:status;size:1;default:1" json:"status"`
	VectorSimilarityWeight float64 `gorm:"column:vector_similarity_weight;default:0.3" json:"vector_similarity_weight"`
	SimilarityThreshold    float64 `gorm:"column:similarity_threshold;default:0.2" json:"similarity_threshold"`
	FieldConfig            JSONMap `gorm:"column:field_config;type:json" json:"field_config"`
	RerankID               *string `gorm:"column:rerank_id;size:128" json:"rerank_id,omitempty"`
	TenantRerankID         *string `gorm:"column:tenant_rerank_id;size:35" json:"tenant_rerank_id,omitempty"`
	TopK                   int64   `gorm:"column:top_k;default:10" json:"top_k"`
	IndexVersion           string  `gorm:"column:index_version;size:32;default:'1.0.0'" json:"index_version"`
	BaseModel
}

func (s *SkillSearchConfig) TableName() string {
	return "skill_search_configs"
}

type SkillSpace struct {
	ID          string `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID      string `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID    string `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name        string `gorm:"column:name;size:128;not null" json:"name"`
	FolderID    string `gorm:"column:folder_id;size:32;not null" json:"folder_id"`
	Description string `gorm:"column:description;type:text" json:"description"`
	EmbdID      string `gorm:"column:embd_id;size:128" json:"embd_id"`
	RerankID    string `gorm:"column:rerank_id;size:128" json:"rerank_id"`
	TopK        int    `gorm:"column:top_k;default:10" json:"top_k"`
	Status      string `gorm:"column:status;size:1;default:1" json:"status"`
	BaseModel
}

func (s *SkillSpace) TableName() string {
	return "skill_spaces"
}

type SyncLogs struct {
	ID                   string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	ConnectorID          string  `gorm:"column:connector_id;size:32;index" json:"connector_id"`
	TaskType             string  `gorm:"column:task_type;size:32;not null;default:sync;index" json:"task_type"`
	Status               string  `gorm:"column:status;size:128;not null;index" json:"status"`
	FromBeginning        *string `gorm:"column:from_beginning;size:1" json:"from_beginning,omitempty"`
	NewDocsIndexed       int64   `gorm:"column:new_docs_indexed;default:0" json:"new_docs_indexed"`
	TotalDocsIndexed     int64   `gorm:"column:total_docs_indexed;default:0" json:"total_docs_indexed"`
	DocsRemovedFromIndex int64   `gorm:"column:docs_removed_from_index;default:0" json:"docs_removed_from_index"`
	ErrorMsg             string  `gorm:"column:error_msg;type:longtext;not null" json:"error_msg"`
	ErrorCount           int64   `gorm:"column:error_count;default:0" json:"error_count"`

	ErrorClass string `gorm:"column:error_class;size:32;default:''" json:"error_class"`

	RetryCount         int64         `gorm:"column:retry_count;default:0" json:"retry_count"`
	FullExceptionTrace *string       `gorm:"column:full_exception_trace;type:longtext" json:"full_exception_trace,omitempty"`
	TimeStarted        *time.Time    `gorm:"column:time_started;index" json:"time_started,omitempty"`
	PollRangeStart     *FlexibleTime `gorm:"column:poll_range_start;type:varchar(255);index" json:"poll_range_start,omitempty"`
	PollRangeEnd       *FlexibleTime `gorm:"column:poll_range_end;type:varchar(255);index" json:"poll_range_end,omitempty"`
	KbID               string        `gorm:"column:kb_id;size:32;not null;index" json:"kb_id"`
	BaseModel
}

func (SyncLogs) TableName() string {
	return "sync_logs"
}

type SystemSettings struct {
	Name     string `gorm:"column:name;primaryKey;size:128" json:"name"`
	Source   string `gorm:"column:source;size:32;not null" json:"source"`
	DataType string `gorm:"column:data_type;size:32;not null" json:"data_type"`
	Value    string `gorm:"column:value;type:text;not null" json:"value"`
	BaseModel
}

func (SystemSettings) TableName() string {
	return "system_settings"
}

type Task struct {
	ID              string     `gorm:"column:id;primaryKey;size:32" json:"id"`
	DocID           string     `gorm:"column:doc_id;size:32;not null;index" json:"doc_id"`
	FromPage        int64      `gorm:"column:from_page;default:0" json:"from_page"`
	ToPage          int64      `gorm:"column:to_page;default:100000000" json:"to_page"`
	TaskType        string     `gorm:"column:task_type;size:32;not null;default:''" json:"task_type"`
	Priority        int64      `gorm:"column:priority;default:0" json:"priority"`
	BeginAt         *time.Time `gorm:"column:begin_at;index" json:"begin_at,omitempty"`
	ProcessDuration float64    `gorm:"column:process_duration;default:0" json:"process_duration"`
	Progress        float64    `gorm:"column:progress;default:0;index" json:"progress"`
	ProgressMsg     *string    `gorm:"column:progress_msg;type:longtext" json:"progress_msg,omitempty"`
	RetryCount      int64      `gorm:"column:retry_count;default:0" json:"retry_count"`
	Digest          *string    `gorm:"column:digest;type:longtext" json:"digest,omitempty"`
	ChunkIDs        *string    `gorm:"column:chunk_ids;type:longtext" json:"chunk_ids,omitempty"`
	BaseModel
}

func (Task) TableName() string {
	return "task"
}

type Tenant struct {
	ID            string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Name          *string `gorm:"column:name;size:128;index" json:"name,omitempty"`
	PublicKey     *string `gorm:"column:public_key;size:255;index" json:"public_key,omitempty"`
	ParserIDs     string  `gorm:"column:parser_ids;size:256;not null;index" json:"parser_ids"`
	Credit        int     `gorm:"column:credit;default:512;index" json:"credit"`
	RoleID        *int32  `gorm:"column:role_id" json:"role_id,omitempty"`
	DefaultRoleID *int32  `gorm:"column:default_role_id" json:"default_role_id,omitempty"`
	Status        *string `gorm:"column:status;size:1;index;default:'1'" json:"status,omitempty"`
	BaseModel
}

func (Tenant) TableName() string {
	return "tenant"
}

type TenantLLM struct {
	ID         int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	TenantID   string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	LLMFactory string  `gorm:"column:llm_factory;size:128;not null" json:"llm_factory"`
	ModelType  *string `gorm:"column:model_type;size:128;index" json:"model_type,omitempty"`
	LLMName    *string `gorm:"column:llm_name;size:128;index;default:''" json:"llm_name,omitempty"`
	APIKey     *string `gorm:"column:api_key;type:text" json:"api_key,omitempty"`
	APIBase    *string `gorm:"column:api_base;size:255" json:"api_base,omitempty"`
	MaxTokens  int64   `gorm:"column:max_tokens;default:8192" json:"max_tokens"`
	UsedTokens int64   `gorm:"column:used_tokens;default:0" json:"used_tokens"`
	Status     string  `gorm:"column:status;size:1;not null;default:1;index" json:"status"`
	BaseModel
}

func (TenantLLM) TableName() string {
	return "tenant_llm"
}

type TenantLangfuse struct {
	TenantID  string `gorm:"column:tenant_id;primaryKey;size:32" json:"tenant_id"`
	SecretKey string `gorm:"column:secret_key;size:2048;not null" json:"secret_key"`
	PublicKey string `gorm:"column:public_key;size:2048;not null" json:"public_key"`
	Host      string `gorm:"column:host;size:128;not null" json:"host"`
	BaseModel
}

func (TenantLangfuse) TableName() string {
	return "tenant_langfuse"
}

type TenantModel struct {
	ID         string `gorm:"column:id;primaryKey;size:32" json:"id"`
	ModelName  string `gorm:"column:model_name;size:128" json:"model_name"`
	ProviderID string `gorm:"column:provider_id;size:32;not null" json:"provider_id"`
	InstanceID string `gorm:"column:instance_id;size:32;not null;index" json:"instance_id"`
	ModelType  int    `gorm:"column:model_type;size:32;not null" json:"model_type"`
	Status     string `gorm:"column:status;size:32;default:'active'" json:"status"`
	Extra      string `gorm:"column:extra;size:1024;default:'{}'" json:"extra"`
	BaseModel
}

func (TenantModel) TableName() string {
	return "tenant_model"
}

type TenantModelInstance struct {
	ID           string `gorm:"column:id;primaryKey;size:32" json:"id"`
	InstanceName string `gorm:"column:instance_name;size:128;not null" json:"instance_name"`
	ProviderID   string `gorm:"column:provider_id;size:32;not null" json:"provider_id"`

	APIKey string `gorm:"column:api_key;type:varchar(4096);not null" json:"api_key"`
	Status string `gorm:"column:status;size:32;default:'active'" json:"status"`
	Extra  string `gorm:"column:extra;size:512;default:'{}'" json:"extra"`
	BaseModel
}

func (TenantModelInstance) TableName() string {
	return "tenant_model_instance"
}

type TenantModelProvider struct {
	ID           string `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID       string `gorm:"column:user_id;size:32;index;index:idx_tenant_provider_user_unique,unique,priority:3" json:"user_id"`
	ProviderName string `gorm:"column:provider_name;size:128;not null;index:idx_tenant_provider_user_unique,unique,priority:1" json:"provider_name"`
	TenantID     string `gorm:"column:tenant_id;size:32;not null;index;index:idx_tenant_provider_user_unique,unique,priority:2" json:"tenant_id"`
	BaseModel
}

func (TenantModelProvider) TableName() string {
	return "tenant_model_provider"
}

type TimeRecord struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Data      string    `gorm:"column:data;type:longtext;not null" json:"data"`
	CreatedAt time.Time `gorm:"column:created_at;type:timestamp;default:CURRENT_TIMESTAMP" json:"created_at"`
}

func (TimeRecord) TableName() string {
	return "time_records"
}

type User struct {
	ID              string     `gorm:"column:id;size:32;primaryKey" json:"id"`
	AccessToken     *string    `gorm:"column:access_token;size:255;index" json:"access_token,omitempty"`
	Nickname        string     `gorm:"column:nickname;size:100;not null;index" json:"nickname"`
	Password        *string    `gorm:"column:password;size:255;index" json:"-"`
	Email           string     `gorm:"column:email;size:255;not null" json:"email"`
	Avatar          *string    `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	Language        *string    `gorm:"column:language;size:32;index;default:'English'" json:"language,omitempty"`
	ColorSchema     *string    `gorm:"column:color_schema;size:32;index;default:'Bright'" json:"color_schema,omitempty"`
	Timezone        *string    `gorm:"column:timezone;size:64;index;default:'UTC+8\tAsia/Shanghai'" json:"timezone,omitempty"`
	LastLoginTime   *time.Time `gorm:"column:last_login_time;index" json:"last_login_time,omitempty"`
	LastLoginTenant *string    `gorm:"column:last_login_tenant;size:32" json:"-"`
	IsAuthenticated string     `gorm:"column:is_authenticated;size:1;not null;default:1;index" json:"is_authenticated"`
	IsActive        string     `gorm:"column:is_active;size:1;not null;default:1;index" json:"is_active"`
	IsAnonymous     string     `gorm:"column:is_anonymous;size:1;not null;default:0;index" json:"is_anonymous"`
	LoginChannel    *string    `gorm:"column:login_channel;index" json:"login_channel,omitempty"`
	Status          *string    `gorm:"column:status;size:1;default:1;index" json:"status"`
	IsSuperuser     *bool      `gorm:"column:is_superuser;index" json:"is_superuser,omitempty"`
	BaseModel
}

func (User) TableName() string {
	return "user"
}

type UserCanvas struct {
	ID                 string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Avatar             *string `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	UserID             string  `gorm:"column:user_id;size:255;not null;index" json:"user_id"`
	TenantID           *string `gorm:"column:tenant_id;size:32" json:"tenant_id,omitempty"`
	Tags               string  `gorm:"column:tags;size:512;not null;default:'';index" json:"tags"`
	Title              *string `gorm:"column:title;size:255" json:"title,omitempty"`
	Permission         string  `gorm:"column:permission;size:16;not null;default:me;index" json:"permission"`
	Release            bool    `gorm:"column:release;not null;default:false;index" json:"release"`
	Description        *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	CanvasType         *string `gorm:"column:canvas_type;size:32;index" json:"canvas_type,omitempty"`
	CanvasCategory     string  `gorm:"column:canvas_category;size:32;not null;default:agent_canvas;index" json:"canvas_category"`
	DSL                JSONMap `gorm:"column:dsl;type:longtext" json:"dsl,omitempty"`
	OperatorPermission int32   `gorm:"-" json:"operator_permission,omitempty"`
	BaseModel
}

func (UserCanvas) TableName() string {
	return "user_canvas"
}

type UserCanvasVersion struct {
	ID           string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserCanvasID string  `gorm:"column:user_canvas_id;size:255;not null;index" json:"user_canvas_id"`
	Title        *string `gorm:"column:title;size:255" json:"title,omitempty"`
	Description  *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	Release      bool    `gorm:"column:release;not null;default:false;index" json:"release"`
	DSL          JSONMap `gorm:"column:dsl;type:longtext" json:"dsl,omitempty"`
	Alias        *string `gorm:"column:alias;size:255" json:"alias,omitempty"`

	BaseModel
}

func (UserCanvasVersion) TableName() string {
	return "user_canvas_version"
}

type UserTenant struct {
	ID               string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID           string  `gorm:"column:user_id;size:32;not null;index;uniqueIndex:idx_user_tenant_user_tenant,priority:1" json:"user_id"`
	TenantID         string  `gorm:"column:tenant_id;size:32;not null;index;uniqueIndex:idx_user_tenant_user_tenant,priority:2" json:"tenant_id"`
	Role             string  `gorm:"column:role;size:32;not null;index" json:"role"`
	InvitedBy        string  `gorm:"column:invited_by;size:32;index" json:"invited_by"`
	Status           *string `gorm:"column:status;size:16;index;default:'1'" json:"status,omitempty"`
	LLMID            string  `gorm:"column:llm_id;size:128;not null;default:''" json:"llm_id"`
	TenantLLMID      *string `gorm:"column:tenant_llm_id;size:35" json:"tenant_llm_id,omitempty"`
	EmbdID           string  `gorm:"column:embd_id;size:128;not null;default:''" json:"embd_id"`
	TenantEmbdID     *string `gorm:"column:tenant_embd_id;size:35" json:"tenant_embd_id,omitempty"`
	ASRID            string  `gorm:"column:asr_id;size:128;not null;default:''" json:"asr_id"`
	TenantASRID      *string `gorm:"column:tenant_asr_id;size:35" json:"tenant_asr_id,omitempty"`
	Img2TxtID        string  `gorm:"column:img2txt_id;size:128;not null;default:''" json:"img2txt_id"`
	TenantImg2TxtID  *string `gorm:"column:tenant_img2txt_id;size:35" json:"tenant_img2txt_id,omitempty"`
	RerankID         string  `gorm:"column:rerank_id;size:128;not null;default:''" json:"rerank_id"`
	TenantRerankID   *string `gorm:"column:tenant_rerank_id;size:35" json:"tenant_rerank_id,omitempty"`
	TTSID            *string `gorm:"column:tts_id;size:256" json:"tts_id,omitempty"`
	TenantTTSID      *string `gorm:"column:tenant_tts_id;size:35" json:"tenant_tts_id,omitempty"`
	OCRID            *string `gorm:"column:ocr_id;size:256" json:"ocr_id,omitempty"`
	TenantOCRID      *string `gorm:"column:tenant_ocr_id;size:35" json:"tenant_ocr_id,omitempty"`
	DecisionID       *string `gorm:"column:decision_id;size:256" json:"decision_id,omitempty"`
	TenantDecisionID *string `gorm:"column:tenant_decision_id;size:35" json:"tenant_decision_id,omitempty"`
	ScoringID        *string `gorm:"column:scoring_id;size:256" json:"scoring_id,omitempty"`
	TenantScoringID  *string `gorm:"column:tenant_scoring_id;size:35" json:"tenant_scoring_id,omitempty"`
	BaseModel
}

func (UserTenant) TableName() string {
	return "user_tenant"
}

type WikiDocumentDirty struct {
	DocumentID       string     `gorm:"primaryKey;column:document_id;size:64" json:"document_id"`
	DatasetID        string     `gorm:"column:dataset_id;size:64;not null;index" json:"dataset_id"`
	TenantID         string     `gorm:"column:tenant_id;size:64;not null;index" json:"tenant_id"`
	Revision         uint64     `gorm:"column:revision;not null;default:1" json:"revision"`
	AffectedChunkIDs string     `gorm:"column:affected_chunk_ids;type:text;not null" json:"affected_chunk_ids"`
	RunAfter         time.Time  `gorm:"column:run_after;not null;index" json:"run_after"`
	State            string     `gorm:"column:state;size:16;not null;default:'pending';index" json:"state"`
	ClaimOwner       string     `gorm:"column:claim_owner;size:64;not null;default:''" json:"claim_owner"`
	ClaimExpiresAt   *time.Time `gorm:"column:claim_expires_at;default:null;index" json:"claim_expires_at"`
	ErrorMsg         string     `gorm:"column:error_msg;type:text;not null" json:"error_msg"`
	CreatedAt        time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt        time.Time  `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

func (WikiDocumentDirty) TableName() string { return "wiki_document_dirty" }

type ChatSessionSource string

type ConnectorConfig = entity.ConnectorConfig

type ConversationMessageFields struct {
	MessageID   *string         `gorm:"column:message_id;size:255;index:,composite:message_lookup,priority:2" json:"id,omitempty"`
	Role        *string         `gorm:"column:role;size:32;index:,composite:message_lookup,priority:3" json:"role,omitempty"`
	Content     *string         `gorm:"column:content;type:longtext" json:"content,omitempty"`
	ContentType string          `gorm:"column:content_type;size:8" json:"-"`
	Status      *string         `gorm:"column:status;size:32" json:"status,omitempty"`
	ThumbUp     *bool           `gorm:"column:thumb_up" json:"thumbup,omitempty"`
	Feedback    *string         `gorm:"column:feedback;type:longtext" json:"feedback,omitempty"`
	CreatedAt   *float64        `gorm:"column:created_at" json:"created_at,omitempty"`
	Prompt      *string         `gorm:"column:prompt;type:longtext" json:"prompt,omitempty"`
	Usage       JSONMap         `gorm:"column:usage;type:longtext" json:"usage,omitempty"`
	ElapsedMs   *float64        `gorm:"column:elapsed_ms" json:"elapsed_ms,omitempty"`
	Reference   json.RawMessage `gorm:"column:reference;type:longtext;serializer:json" json:"reference,omitempty"`
	Metadata    string          `gorm:"column:metadata;type:longtext" json:"-"`
}

type FieldConfig struct {
	Name        FieldWeight `json:"name"`
	Tags        FieldWeight `json:"tags"`
	Description FieldWeight `json:"description"`
	Content     FieldWeight `json:"content"`
}

type FlexibleTime = entity.FlexibleTime

type JSONMap = entity.JSONMap

type JSONSlice = entity.JSONSlice

type MemoryTaskState string

type ModelType = entity.ModelType

type Status = entity.Status

type FieldWeight struct {
	Enabled bool    `json:"enabled"`
	Weight  float64 `json:"weight"`
}

func autoModelTime() (int64, time.Time) {
	now := time.Now().Local()
	return now.UnixMilli(), now.Truncate(time.Second)
}

func statementHasTimeField(tx *gorm.DB, fieldNames ...string) bool {
	if tx == nil || tx.Statement == nil {
		return false
	}

	switch dest := tx.Statement.Dest.(type) {
	case map[string]interface{}:
		for _, fieldName := range fieldNames {
			if _, ok := dest[fieldName]; ok {
				return true
			}
		}
	case []map[string]interface{}:
		for _, item := range dest {
			for _, fieldName := range fieldNames {
				if _, ok := item[fieldName]; ok {
					return true
				}
			}
		}
	}

	return false
}

// BeforeCreate injects timestamps for models embedding BaseModel.
func (m *BaseModel) BeforeCreate(tx *gorm.DB) error {
	timestamp, dateTime := autoModelTime()

	if m.CreateTime == nil {
		m.CreateTime = &timestamp
	}
	if m.CreateDate == nil {
		m.CreateDate = &dateTime
	}
	if m.UpdateTime == nil {
		m.UpdateTime = &timestamp
	}
	if m.UpdateDate == nil {
		m.UpdateDate = &dateTime
	}

	if tx != nil && tx.Statement != nil {
		if !statementHasTimeField(tx, "create_time", "CreateTime") && m.CreateTime != nil {
			tx.Statement.SetColumn("CreateTime", *m.CreateTime)
		}
		if !statementHasTimeField(tx, "create_date", "CreateDate") && m.CreateDate != nil {
			tx.Statement.SetColumn("CreateDate", *m.CreateDate)
		}
		if !statementHasTimeField(tx, "update_time", "UpdateTime") && m.UpdateTime != nil {
			tx.Statement.SetColumn("UpdateTime", *m.UpdateTime)
		}
		if !statementHasTimeField(tx, "update_date", "UpdateDate") && m.UpdateDate != nil {
			tx.Statement.SetColumn("UpdateDate", *m.UpdateDate)
		}
	}
	return nil
}

// BeforeUpdate injects update timestamps for models embedding BaseModel.
func (m *BaseModel) BeforeUpdate(tx *gorm.DB) error {
	timestamp, dateTime := autoModelTime()

	if !statementHasTimeField(tx, "update_time", "UpdateTime") {
		m.UpdateTime = &timestamp
	}
	if !statementHasTimeField(tx, "update_date", "UpdateDate") {
		m.UpdateDate = &dateTime
	}

	if tx != nil && tx.Statement != nil {
		if !statementHasTimeField(tx, "update_time", "UpdateTime") && m.UpdateTime != nil {
			tx.Statement.SetColumn("UpdateTime", *m.UpdateTime)
		}
		if !statementHasTimeField(tx, "update_date", "UpdateDate") && m.UpdateDate != nil {
			tx.Statement.SetColumn("UpdateDate", *m.UpdateDate)
		}
	}
	return nil
}

func (m *BaseModel) UpdateCreateDateAndTime() error {
	timestamp, dateTime := autoModelTime()
	m.CreateTime = &timestamp
	m.CreateDate = &dateTime
	return nil
}

func (m *BaseModel) UpdateUpdateDateAndTime() error {
	timestamp, dateTime := autoModelTime()
	m.UpdateTime = &timestamp
	m.UpdateDate = &dateTime
	return nil
}
