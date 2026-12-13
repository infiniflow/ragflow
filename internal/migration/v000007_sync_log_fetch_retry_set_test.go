package migration

import (
	"context"
	"testing"
)

// TestAddSyncLogFetchRetrySetMigratesAPopulatedSQLiteFile covers the upgrade
// path a desktop metadata file takes: the table already holds rows, so the
// added column needs a default on SQLite - without one the ALTER is refused
// ("Cannot add a NOT NULL column with default value NULL") and the runner stops
// the upgrade before the backfill can run.
func TestAddSyncLogFetchRetrySetMigratesAPopulatedSQLiteFile(t *testing.T) {
	ctx := context.Background()
	db := openMigrationTestDB(t)
	if err := db.Exec(`CREATE TABLE sync_logs (id varchar(32) PRIMARY KEY, status varchar(16))`).Error; err != nil {
		t.Fatalf("create the pre-v7 table: %v", err)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id, status) VALUES ('log-1', 'DONE')`).Error; err != nil {
		t.Fatalf("seed a row: %v", err)
	}

	if err := addSyncLogFetchRetrySet(ctx, db); err != nil {
		t.Fatalf("migrate a populated file: %v", err)
	}

	var retrySet string
	if err := db.Raw(`SELECT fetch_retry_set FROM sync_logs WHERE id = 'log-1'`).Scan(&retrySet).Error; err != nil {
		t.Fatalf("read the migrated column: %v", err)
	}
	if retrySet != "" {
		t.Fatalf("existing row retry set = %q, want the empty string", retrySet)
	}

	// The step must stay safe to retry once the column exists.
	if err := addSyncLogFetchRetrySet(ctx, db); err != nil {
		t.Fatalf("rerun the step: %v", err)
	}
}
