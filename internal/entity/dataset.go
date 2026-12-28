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

package entity

import (
	"strings"
	"time"

	"ragflow/internal/common"
)

// DatasetNameLimit is the maximum length for a dataset name.
const DatasetNameLimit = common.NameLimit128

// Status represents the status enum values
type Status string

const (
	// StatusValid indicates a valid/active record
	StatusValid Status = "1"
	// StatusInvalid indicates a deleted/inactive record
	StatusInvalid Status = "0"
)

// TenantPermission represents the permission level for tenant access
type TenantPermission string

const (
	// TenantPermissionMe indicates only the creator can access
	TenantPermissionMe TenantPermission = "me"
	// TenantPermissionTeam indicates all team members can access
	TenantPermissionTeam TenantPermission = "team"
)

// ParserType represents the document parser type
type ParserType string

const (
	ParserTypePresentation ParserType = "presentation"
	ParserTypeLaws         ParserType = "laws"
	ParserTypeManual       ParserType = "manual"
	ParserTypePaper        ParserType = "paper"
	ParserTypeBook         ParserType = "book"
	ParserTypeQA           ParserType = "qa"
	ParserTypeTable        ParserType = "table"
	ParserTypeGeneral      ParserType = "general"
	ParserTypeNaive        ParserType = "naive"
	ParserTypePicture      ParserType = "picture"
	ParserTypeOne          ParserType = "one"
	ParserTypeAudio        ParserType = "audio"
	ParserTypeEmail        ParserType = "email"
	ParserTypeKG           ParserType = "knowledge_graph"
)

// TaskStatus represents the status of a processing task
type TaskStatus string

const (
	TaskStatusUnstart  TaskStatus = "0"
	TaskStatusRunning  TaskStatus = "1"
	TaskStatusCancel   TaskStatus = "2"
	TaskStatusDone     TaskStatus = "3"
	TaskStatusFail     TaskStatus = "4"
	TaskStatusSchedule TaskStatus = "5"
)

// PipelineTaskType represents the type of pipeline task
type PipelineTaskType string

const (
	PipelineTaskTypeParse    PipelineTaskType = "Parse"
	PipelineTaskTypeDownload PipelineTaskType = "Download"
	PipelineTaskTypeRAPTOR   PipelineTaskType = "RAPTOR"
	PipelineTaskTypeGraphRAG PipelineTaskType = "GraphRAG"
	PipelineTaskTypeMindmap  PipelineTaskType = "Mindmap"
	PipelineTaskTypeMemory   PipelineTaskType = "Memory"
	PipelineTaskTypeWiki     PipelineTaskType = "Wiki"
)

// FileSource represents the source of a file
type FileSource string

const (
	FileSourceLocal         FileSource = ""
	FileSourceKnowledgebase FileSource = "knowledgebase"
	FileSourceS3            FileSource = "s3"
)

// Knowledgebase represents the knowledge base model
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
	// Version is the number of the latest dataset version. It is redundant with
	// MAX(dataset_version.version) and kept so lists and CAS checks do not need
	// an aggregate. It advances only through the version recorder.
	Version int64 `gorm:"column:version;not null;default:0" json:"version"`
	// ChunkWriteSeq advances on every chunk reservation. A model switch
	// compares it with the value it read during its preflight: the chunk count
	// alone cannot tell an untouched dataset from one where a delete and an add
	// cancelled out, and an add that reserved the count may still be about to
	// store the previous model's vector.
	ChunkWriteSeq          int64      `gorm:"column:chunk_write_seq;not null;default:0" json:"-"`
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
	// Dataset-level structure merge task state (per-structure-index task IDs
	// and finish timestamps).
	StructureGraphTaskID         *string    `gorm:"column:structure_graph_task_id;size:32;index" json:"structure_graph_task_id,omitempty"`
	StructureGraphTaskFinishAt   *time.Time `gorm:"column:structure_graph_task_finish_at" json:"structure_graph_task_finish_at,omitempty"`
	StructureMindmapTaskID       *string    `gorm:"column:structure_mindmap_task_id;size:32;index" json:"structure_mindmap_task_id,omitempty"`
	StructureMindmapTaskFinishAt *time.Time `gorm:"column:structure_mindmap_task_finish_at" json:"structure_mindmap_task_finish_at,omitempty"`
	TimelineTaskID               *string    `gorm:"column:timeline_task_id;size:32;index" json:"timeline_task_id,omitempty"`
	TimelineTaskFinishAt         *time.Time `gorm:"column:timeline_task_finish_at" json:"timeline_task_finish_at,omitempty"`
	MemoryFactsTaskID            *string    `gorm:"column:memory_facts_task_id;size:32;index" json:"memory_facts_task_id,omitempty"`
	MemoryFactsTaskFinishAt      *time.Time `gorm:"column:memory_facts_task_finish_at" json:"memory_facts_task_finish_at,omitempty"`
	MemoryNotesTaskID            *string    `gorm:"column:memory_notes_task_id;size:32;index" json:"memory_notes_task_id,omitempty"`
	MemoryNotesTaskFinishAt      *time.Time `gorm:"column:memory_notes_task_finish_at" json:"memory_notes_task_finish_at,omitempty"`
	OperatorPermission           int32      `gorm:"-" json:"operator_permission,omitempty"`
	Status                       *string    `gorm:"column:status;size:1;index;default:'1'" json:"status,omitempty"`
	BaseModel
}

// TableName returns the table name for Knowledgebase model
func (kb *Knowledgebase) TableName() string {
	return "knowledgebase"
}

// KnowledgebasesLanguage returns the language to retrieve with over kbs, which
// is only well defined when they all agree: one query is tokenized once, but
// each dataset was indexed under its own language. A mixed set therefore falls
// back to "" (English, no folding) rather than letting the first dataset in the
// slice decide how the others are searched.
func KnowledgebasesLanguage(kbs []*Knowledgebase) string {
	language := ""
	for i, kb := range kbs {
		current := ""
		if kb != nil && kb.Language != nil {
			current = *kb.Language
		}
		if i == 0 {
			language = current
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(current), strings.TrimSpace(language)) {
			return ""
		}
	}
	return language
}

// ToMap converts Knowledgebase to a map for JSON response
func (kb *Knowledgebase) ToMap() map[string]interface{} {
	result := map[string]interface{}{
		"id":                         kb.ID,
		"tenant_id":                  kb.TenantID,
		"name":                       kb.Name,
		"embd_id":                    kb.EmbdID,
		"permission":                 kb.Permission,
		"created_by":                 kb.CreatedBy,
		"doc_num":                    kb.DocNum,
		"token_num":                  kb.TokenNum,
		"chunk_num":                  kb.ChunkNum,
		"similarity_threshold":       kb.SimilarityThreshold,
		"keywords_similarity_weight": 1 - kb.VectorSimilarityWeight,
		"parser_id":                  kb.ParserID,
		"parser_config":              kb.ParserConfig,
		"pagerank":                   kb.Pagerank,
		"create_time":                kb.CreateTime,
	}

	if kb.Avatar != nil {
		result["avatar"] = *kb.Avatar
	}
	if kb.Language != nil {
		result["language"] = *kb.Language
	}
	if kb.Description != nil {
		result["description"] = *kb.Description
	}
	if kb.PipelineID != nil {
		result["pipeline_id"] = *kb.PipelineID
	}
	if kb.GraphragTaskID != nil {
		result["graphrag_task_id"] = *kb.GraphragTaskID
	}
	if kb.GraphragTaskFinishAt != nil {
		result["graphrag_task_finish_at"] = kb.GraphragTaskFinishAt.Format("2006-01-02 15:04:05")
	}
	if kb.RaptorTaskID != nil {
		result["raptor_task_id"] = *kb.RaptorTaskID
	}
	if kb.RaptorTaskFinishAt != nil {
		result["raptor_task_finish_at"] = kb.RaptorTaskFinishAt.Format("2006-01-02 15:04:05")
	}
	if kb.MindmapTaskID != nil {
		result["mindmap_task_id"] = *kb.MindmapTaskID
	}
	if kb.MindmapTaskFinishAt != nil {
		result["mindmap_task_finish_at"] = kb.MindmapTaskFinishAt.Format("2006-01-02 15:04:05")
	}
	if kb.UpdateTime != nil {
		result["update_time"] = *kb.UpdateTime
	}

	return result
}

// KnowledgebaseDetail represents detailed knowledge base information with joined data
type KnowledgebaseDetail struct {
	ID                   string   `json:"id"`
	EmbdID               string   `json:"embd_id"`
	Avatar               *string  `json:"avatar,omitempty"`
	Name                 string   `json:"name"`
	Language             *string  `json:"language,omitempty"`
	Description          *string  `json:"description,omitempty"`
	Permission           string   `json:"permission"`
	DocNum               int64    `json:"doc_num"`
	TokenNum             int64    `json:"token_num"`
	ChunkNum             int64    `json:"chunk_num"`
	ParserID             string   `json:"parser_id"`
	PipelineID           *string  `json:"pipeline_id,omitempty"`
	PipelineName         *string  `json:"pipeline_name,omitempty"`
	PipelineAvatar       *string  `json:"pipeline_avatar,omitempty"`
	ParserConfig         JSONMap  `json:"parser_config"`
	Pagerank             int64    `json:"pagerank"`
	GraphragTaskID       *string  `json:"graphrag_task_id,omitempty"`
	GraphragTaskFinishAt *string  `json:"graphrag_task_finish_at,omitempty"`
	RaptorTaskID         *string  `json:"raptor_task_id,omitempty"`
	RaptorTaskFinishAt   *string  `json:"raptor_task_finish_at,omitempty"`
	MindmapTaskID        *string  `json:"mindmap_task_id,omitempty"`
	MindmapTaskFinishAt  *string  `json:"mindmap_task_finish_at,omitempty"`
	CreateTime           *int64   `json:"create_time,omitempty"`
	UpdateTime           *int64   `json:"update_time,omitempty"`
	Size                 int64    `json:"size"`
	Connectors           []string `json:"connectors"`
}

// KnowledgebaseListItem represents a knowledge base item in list responses
type KnowledgebaseListItem struct {
	ID                     string  `json:"id"`
	Avatar                 *string `json:"avatar"`
	UserID                 string  `json:"user_id"`
	CreatedBy              string  `json:"created_by"`
	Name                   string  `json:"name"`
	Language               *string `json:"language"`
	Description            *string `json:"description"`
	TenantID               string  `json:"tenant_id"`
	Permission             string  `json:"permission"`
	DocNum                 int64   `json:"doc_num"`
	TokenNum               int64   `json:"token_num"`
	ChunkNum               int64   `json:"chunk_num"`
	SimilarityThreshold    float64 `json:"similarity_threshold"`
	VectorSimilarityWeight float64 `json:"-"`
	ParserID               string  `json:"parser_id"`
	ParserConfig           JSONMap `json:"parser_config"`
	Pagerank               int64   `json:"pagerank"`
	EmbdID                 string  `json:"embd_id"`
	TenantEmbdID           *string `json:"tenant_embd_id,omitempty"`
	Nickname               string  `json:"nickname"`
	TenantAvatar           *string `json:"tenant_avatar,omitempty"`
	UpdateTime             *int64  `json:"update_time,omitempty"`
	PipelineID             *string `json:"pipeline_id,omitempty"`
	PipelineVersionID      *string `json:"pipeline_version_id,omitempty"`
}

// DatasetOwnerFilter represents an owner option in dataset filter responses.
type DatasetOwnerFilter struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Count int64  `json:"count"`
}

// DatasetPermissionFilter represents a permission option in dataset filter responses.
type DatasetPermissionFilter struct {
	ID    string `json:"id"`
	Count int64  `json:"count"`
}
