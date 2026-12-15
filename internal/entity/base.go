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
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ragflow/internal/common"

	"gorm.io/gorm"
)

// BaseModel base model
// All time fields are nullable to represent unset timestamps.
type BaseModel struct {
	CreateTime *int64     `gorm:"column:create_time;index" json:"create_time,omitempty"`
	CreateDate *time.Time `gorm:"column:create_date;index" json:"create_date,omitempty"`
	UpdateTime *int64     `gorm:"column:update_time;index" json:"update_time,omitempty"`
	UpdateDate *time.Time `gorm:"column:update_date;index" json:"update_date,omitempty"`
}

func autoModelTime() (int64, time.Time) {
	now := time.Now().Local()
	return now.UnixMilli(), now.Truncate(time.Second)
}

// DBTimeMillis reads the metadata database's clock in milliseconds.
//
// The version history orders rows by the moment they were written, and two
// application instances can disagree about "now": a chunk version stamped by a
// fast instance looks newer than a dataset version stamped later by a slow one,
// and a restore replays the wrong half of the history. Reading the clock from the
// database that stores the rows puts every writer on one timeline - the anchor a
// content restore replays to (dataset_version.create_time) and the rows it
// selects (chunk_version.create_time) are stamped by the same clock, whatever the
// instances' local clocks say.
//
// It answers only for the dialects this tree runs on. Unknown dialects report an
// error so the caller can fall back to the local clock rather than fail the
// write.
func DBTimeMillis(db *gorm.DB) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("no database handle to read the clock from")
	}
	var expr string
	switch name := db.Dialector.Name(); name {
	case "mysql":
		expr = "CAST(UNIX_TIMESTAMP(NOW(3)) * 1000 AS SIGNED)"
	case "postgres":
		// clock_timestamp() rather than now(): now() is the transaction start,
		// and two statements of one history write would then share a moment even
		// when they are seconds apart.
		expr = "CAST(EXTRACT(EPOCH FROM clock_timestamp()) * 1000 AS BIGINT)"
	case "sqlite":
		expr = "CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)"
	default:
		return 0, fmt.Errorf("no database clock expression for dialect %q", name)
	}
	var millis int64
	row := db.Raw("SELECT " + expr).Row()
	if row == nil {
		return 0, fmt.Errorf("failed to read the database clock")
	}
	if err := row.Scan(&millis); err != nil {
		return 0, fmt.Errorf("failed to read the database clock: %w", err)
	}
	return millis, nil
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

// JSONMap is a map type that can store JSON data
type JSONMap map[string]interface{}

// Value implements driver.Valuer interface
func (j JSONMap) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	// Integers beyond 2^53 are written as exact plain digits, whether they
	// are whole floats (encoding/json would write 2^60 as
	// 1152921504606847000) or client spellings kept as json.Number
	// (1.1805916207174113e+21), so runtime_state, a saved DSL and other
	// columns read back the value that was saved.
	return json.Marshal(common.ExactJSONNumbers(map[string]any(j)))
}

// Scan implements sql.Scanner interface. JSONMap columns hold JSON a
// client saved (an agent DSL, chat and search configuration), so numbers
// are decoded with the client rule (common.UnmarshalJSONPreservingLargeInts):
// integers beyond 2^53 stay json.Number with canonical digits in every
// spelling. A DSL saved before Value wrote exact digits holds the client's
// own token, e.g. 1180591620717411300000.0 or 1.1805916207174113e+21, and
// reloads as 1180591620717411300000, not as the float64 2^70. Other numbers
// stay float64. State the server wrote itself uses StateJSONMap.
func (j *JSONMap) Scan(value interface{}) error {
	return scanJSONMap((*map[string]interface{})(j), value, common.UnmarshalJSONPreservingLargeInts)
}

// scanJSONMap decodes a JSON object column with decode.
func scanJSONMap(j *map[string]interface{}, value interface{}, decode func([]byte, any) error) error {
	if value == nil {
		*j = nil
		return nil
	}
	var raw string
	switch v := value.(type) {
	case []byte:
		raw = string(v)
	case string:
		raw = v
	default:
		raw = fmt.Sprint(value)
	}
	if strings.TrimSpace(raw) == "" {
		*j = nil
		return nil
	}
	// Python/legacy rows sometimes stored a JSON object as a JSON-encoded
	// string ("{...}"). Try parsing directly first, then unwrap one level.
	// Decode into fresh maps: Unmarshal into a reused non-nil map keeps
	// stale keys from a previous Scan.
	var fresh map[string]interface{}
	if err := decode([]byte(raw), &fresh); err == nil {
		*j = fresh
		return nil
	}
	var quoted string
	if err := json.Unmarshal([]byte(raw), &quoted); err != nil {
		return json.Unmarshal([]byte(raw), j)
	}
	var unwrapped map[string]interface{}
	if err := decode([]byte(quoted), &unwrapped); err != nil {
		return err
	}
	*j = unwrapped
	return nil
}

func (j *JSONMap) GormDataType() string {
	return "longtext"
}

// StateJSONMap is a JSONMap column holding state the server wrote itself
// (an agent session's runtime_state). Value writes it like JSONMap. Scan
// uses common.UnmarshalStoredJSONPreservingLargeInts: rows written before
// Value wrote exact digits hold floats from 1e21 up in encoding/json's
// exponent form (2^70 as 1.1805916207174113e+21), and such a token reads
// back as the float64 it was written from.
type StateJSONMap map[string]interface{}

// Value implements driver.Valuer interface
func (j StateJSONMap) Value() (driver.Value, error) {
	return JSONMap(j).Value()
}

// Scan implements sql.Scanner interface
func (j *StateJSONMap) Scan(value interface{}) error {
	return scanJSONMap((*map[string]interface{})(j), value, common.UnmarshalStoredJSONPreservingLargeInts)
}

func (j *StateJSONMap) GormDataType() string {
	return "longtext"
}

// JSONSlice is a slice type that can store JSON array data
type JSONSlice []interface{}

// Value implements driver.Valuer interface
func (j JSONSlice) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	return json.Marshal(j)
}

// Scan implements sql.Scanner interface
func (j *JSONSlice) Scan(value interface{}) error {
	if value == nil {
		*j = nil
		return nil
	}
	b, ok := value.([]byte)
	if !ok {
		return json.Unmarshal([]byte(value.(string)), j)
	}
	return json.Unmarshal(b, j)
}

// GormDataType tells GORM how to create a JSONSlice column.
func (j *JSONSlice) GormDataType() string {
	return "longtext"
}
