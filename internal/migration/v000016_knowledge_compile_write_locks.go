package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Add knowledge compile write locks", addKnowledgeCompileWriteLocks)
}

func addKnowledgeCompileWriteLocks(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Exec(`CREATE TABLE IF NOT EXISTS knowledge_compile_write_locks (
		dataset_id VARCHAR(64) NOT NULL,
		PRIMARY KEY (dataset_id)
	)`).Error
}
