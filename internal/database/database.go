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

package database

import (
	"fmt"
	"path/filepath"
	"ragflow/internal/dao"
	"ragflow/internal/migration/legacy"
	"ragflow/internal/server"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

// Connect opens the configured metadata database.
func Connect() error {
	globalConfig := server.GetConfig()

	// The metadata database dialect: mysql/oceanbase share the MySQL wire
	// path, vastbase speaks PostgreSQL.
	var dialector gorm.Dialector
	var maxConnections, staleTimeout int
	switch globalConfig.DatabaseType() {
	case "vastbase":
		vastbaseConfig := globalConfig.GetVastbaseMetaConfig()
		dialector = legacy.NewVastbaseDialector(vastbaseConfig)
		maxConnections = vastbaseConfig.MaxConnections
		staleTimeout = vastbaseConfig.StaleTimeout
	case "sqlite":
		sqliteConfig := globalConfig.GetSQLiteConfig()
		if sqliteConfig.Path == "" {
			return fmt.Errorf("sqlite path is empty")
		}
		// The DAO's hand-written SQL uses REGEXP for canvas tag filtering;
		// SQLite has the operator but no implementation.
		if err := legacy.RegisterSQLiteRegexp(); err != nil {
			return fmt.Errorf("failed to register the SQLite REGEXP function: %w", err)
		}
		// WAL lets a reader proceed while a write is in flight, and the busy
		// timeout covers the short overlaps that remain; the desktop process is
		// the only writer.
		dsn := "file:" + filepath.ToSlash(sqliteConfig.Path) +
			"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
		dialector = sqlite.Open(dsn)
		maxConnections = 6
		staleTimeout = 0
	default:
		databaseConfig := globalConfig.GetMySQLConfig()
		connectionDialector, err := legacy.NewMySQLDialector(databaseConfig)
		if err != nil {
			return fmt.Errorf("build mysql dsn: %w", err)
		}
		dialector = connectionDialector
		maxConnections = databaseConfig.MaxConnections
		staleTimeout = databaseConfig.StaleTimeout
	}

	// Set log level
	var gormLogLevel gormLogger.LogLevel
	if globalConfig.GetMode() == "debug" {
		gormLogLevel = gormLogger.Info
	} else {
		gormLogLevel = gormLogger.Silent
	}

	// Connect to database
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: gormLogger.Default.LogMode(gormLogLevel),
		NowFunc: func() time.Time {
			return time.Now().Local()
		},
		TranslateError: true,
	})
	if err != nil {
		return fmt.Errorf("failed to connect database: %w", err)
	}

	// Get general database object sql.DB
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("failed to get database instance: %w", err)
	}

	// Set connection pool
	sqlDB.SetMaxIdleConns(maxConnections)
	sqlDB.SetMaxOpenConns(maxConnections)
	sqlDB.SetConnMaxLifetime(time.Duration(staleTimeout) * time.Second)

	dao.DB = db
	return nil
}
