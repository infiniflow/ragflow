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
	"time"

	"ragflow/internal/entity"
)

// IngestionEventItem is the API representation of one persisted ingestion
// event. It is deliberately a one-to-one projection: callers must not join or
// rewrite messages into a synthetic status string.
type IngestionEventItem struct {
	ID        int        `json:"id"`
	TS        *time.Time `json:"ts"`
	EventType int        `json:"event_type"`
	Component string     `json:"component"`
	Phase     int        `json:"phase"`
	Message   string     `json:"message"`
	ErrorCode string     `json:"error_code,omitempty"`
}

func IngestionEventItemFromLog(event *entity.IngestionTaskLog) IngestionEventItem {
	if event == nil {
		return IngestionEventItem{}
	}
	errorCode, _ := event.Checkpoint["error_code"].(string)
	return IngestionEventItem{
		ID:        event.ID,
		TS:        event.CreateDate,
		EventType: event.EventType,
		Component: event.Component,
		Phase:     event.Phase,
		Message:   event.Message,
		ErrorCode: errorCode,
	}
}
