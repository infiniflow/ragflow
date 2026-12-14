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

// ChatTurn is the durable receipt for a stored chat request. ActiveSession
// holds the session ID until cleanup and persistence have both finished.
type ChatTurn struct {
	ID              string `gorm:"primaryKey;size:32"`
	SessionID       string `gorm:"size:32;not null;index:idx_turn_request,unique,priority:1"`
	TenantID        string `gorm:"size:32;not null;index:idx_turn_request,unique,priority:2"`
	UserID          string `gorm:"size:255;not null;index:idx_turn_request,unique,priority:3"`
	ClientMessageID string `gorm:"size:64;not null;index:idx_turn_request,unique,priority:4"`
	RequestHash     string `gorm:"size:64;not null"`
	MessageID       string `gorm:"size:255;not null"`
	Position        int
	ActiveSession   *string `gorm:"size:32;uniqueIndex:idx_turn_active"`
	Generation      int64
	Owner           string `gorm:"size:64"`
	AttemptID       string `gorm:"size:32"`
	Phase           string `gorm:"size:24"`
	ErrorCode       string `gorm:"size:48"`
	Saved           bool
	LastSeq         int
	Heartbeat       int64 `gorm:"index:idx_turn_heartbeat"`
	Deadline        int64
	Exited          bool
	Remote          string `gorm:"type:text"`
}

func (ChatTurn) TableName() string { return "chat_turn" }

// ChatTurnOperation records admission before invoking an engine. Replay is
// server-only input and is populated only after confirmed delivery.
type ChatTurnOperation struct {
	TurnID      string `gorm:"primaryKey;size:32"`
	OperationID string `gorm:"primaryKey;size:64"`
	AttemptID   string `gorm:"size:32;not null"`
	RequestHash string `gorm:"size:64;not null"`
	Kind        string `gorm:"size:24;not null"`
	Status      string `gorm:"size:24;not null"`
	Sequence    int
	Replay      string `gorm:"type:text"`
}

func (ChatTurnOperation) TableName() string { return "chat_turn_operation" }
