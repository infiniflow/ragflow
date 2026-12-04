package dao

import "time"

// DatabaseVersion records a completed metadata migration.
type DatabaseVersion struct {
	ID         int       `gorm:"primaryKey;autoIncrement:false"`
	CreateDate time.Time `gorm:"not null"`
	CreateTime int64     `gorm:"not null;autoCreateTime:false"`
	Summary    string    `gorm:"size:255;not null"`
}

func (DatabaseVersion) TableName() string { return "database_version" }
