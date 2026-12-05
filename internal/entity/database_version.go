package entity

// DatabaseVersion records a completed metadata migration.
type DatabaseVersion struct {
	ID      int    `gorm:"column:id;primaryKey;autoIncrement:false" json:"id"`
	Summary string `gorm:"column:summary;size:255;not null" json:"summary"`
	BaseModel
}

func (DatabaseVersion) TableName() string { return "database_version" }
