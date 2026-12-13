package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Add the sync log fetch retry set", addSyncLogFetchRetrySet)
}

// syncLogFetchRetrySetRow is this column's shape as of version 7. It is spelled
// out here rather than reusing internal/entity on purpose: a shipped step must
// not change when the entity does.
type syncLogFetchRetrySetRow struct {
	// FetchRetrySet holds the JSON list of documents a run could not fetch, so
	// the next task can select them again after the watermark has advanced.
	// TEXT carries no DDL default: MySQL 8 rejects a literal default on
	// TEXT/BLOB (Error 1101), and every writer sets the column explicitly.
	FetchRetrySet string `gorm:"column:fetch_retry_set;type:longtext;not null"`
}

func (syncLogFetchRetrySetRow) TableName() string { return "sync_logs" }

// syncLogFetchRetrySetRowSQLite is the same column for SQLite, which refuses to
// add a NOT NULL column to a table that already holds rows unless the statement
// carries a default. MySQL rejects a literal default on TEXT (Error 1101), so
// the two dialects cannot share one shape.
type syncLogFetchRetrySetRowSQLite struct {
	FetchRetrySet string `gorm:"column:fetch_retry_set;type:longtext;not null;default:''"`
}

func (syncLogFetchRetrySetRowSQLite) TableName() string { return "sync_logs" }

// addSyncLogFetchRetrySet adds the retry set column an already initialized
// database needs before task scheduling writes it.
//
// Safe to retry: a database created from scratch gets the column from the
// baseline AutoMigrate, and a run that committed the alter but not the version
// lands here again, where the existing column is left alone.
func addSyncLogFetchRetrySet(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	model := any(&syncLogFetchRetrySetRow{})
	if db.Dialector.Name() == "sqlite" {
		model = &syncLogFetchRetrySetRowSQLite{}
	}
	if migrator.HasColumn(model, "FetchRetrySet") {
		return nil
	}
	if err := migrator.AddColumn(model, "FetchRetrySet"); err != nil {
		return err
	}
	// MySQL fills an added NOT NULL TEXT column with the implicit empty string,
	// but a dialector may leave existing rows NULL: normalize them so the
	// readers never have to distinguish the two.
	return db.WithContext(ctx).Model(model).
		Where("fetch_retry_set IS NULL").
		Update("fetch_retry_set", "").Error
}
