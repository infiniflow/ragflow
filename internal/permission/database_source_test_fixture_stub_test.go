//go:build !ee

package permission

import "gorm.io/gorm"

func newEditionDatabaseChecker(db *gorm.DB) *Checker { return newCommunityDatabaseChecker(db) }

func teamDatasetRequiresResourceACL() bool { return false }

func prepareEnterpriseDatabaseSourceFixture(*gorm.DB, string) error { return nil }
