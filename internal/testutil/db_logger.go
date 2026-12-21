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

package testutil

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testDBLogger struct {
	logger.Interface
}

func (l testDBLogger) LogMode(level logger.LogLevel) logger.Interface {
	return testDBLogger{l.Interface.LogMode(level)}
}

func (l testDBLogger) Trace(ctx context.Context, _ time.Time, _ func() (string, int64), err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		l.Error(ctx, "%v", err)
	}
}

// NewDBLogger reports unexpected database errors without SQL or row counts.
func NewDBLogger() logger.Interface {
	return testDBLogger{logger.New(log.New(os.Stdout, "", log.LstdFlags), logger.Config{LogLevel: logger.Error})}
}
