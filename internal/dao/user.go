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

package dao

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// UserDAO user data access object
type UserDAO struct{}

// NewUserDAO create user DAO
func NewUserDAO() *UserDAO {
	return &UserDAO{}
}

// Create user
func (dao *UserDAO) Create(ctx context.Context, db *gorm.DB, user *entity.User) error {
	user.Email = common.NormalizeEmail(user.Email)
	return db.WithContext(ctx).Create(user).Error
}

// GetByID gets a user by its string ID (a 32-char hex UUID, matching the
// VARCHAR(32) primary key in MySQL). The id is bound by value through the
// parameterized condition "id = ?", never passed as a bare string (which GORM
// would interpolate as raw SQL for non-numeric IDs).
func (dao *UserDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.User, error) {
	var user entity.User
	err := db.WithContext(ctx).Take(&user, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (dao *UserDAO) GetByTenantID(ctx context.Context, db *gorm.DB, tenantID string) (*entity.User, error) {
	var user entity.User
	err := db.WithContext(ctx).Where("id = ?", tenantID).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// GetNicknameByID returns a user's nickname by string id.
func (dao *UserDAO) GetNicknameByID(ctx context.Context, db *gorm.DB, id string) (string, error) {
	var nickname string
	err := db.WithContext(ctx).
		Model(&entity.User{}).
		Where("id = ?", id).
		Select("nickname").
		Scan(&nickname).Error
	return nickname, err
}

// GetNicknamesByIDs resolves nicknames for many users in one batched
// lookup, keyed by user id; ids without a matching user row are absent.
func (dao *UserDAO) GetNicknamesByIDs(ctx context.Context, db *gorm.DB, ids []string) (map[string]string, error) {
	nicknames := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return nicknames, nil
	}
	var rows []struct {
		ID       string
		Nickname string
	}
	err := db.WithContext(ctx).
		Model(&entity.User{}).
		Select("id, nickname").
		Where("id IN ?", ids).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		nicknames[r.ID] = r.Nickname
	}
	return nicknames, nil
}

// GetByEmail get user by email
func (dao *UserDAO) GetByEmail(ctx context.Context, db *gorm.DB, email string) (*entity.User, error) {
	var user entity.User
	query := db.WithContext(ctx).Where("LOWER(email) = ?", common.NormalizeEmail(email))
	err := query.First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// GetByAccessToken get user by access token
func (dao *UserDAO) GetByAccessToken(ctx context.Context, db *gorm.DB, token string) (*entity.User, error) {
	var user entity.User
	err := db.WithContext(ctx).Where("access_token = ?", token).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// Update update user
func (dao *UserDAO) Update(ctx context.Context, db *gorm.DB, user *entity.User) error {
	user.Email = common.NormalizeEmail(user.Email)
	return db.WithContext(ctx).Save(user).Error
}

// UpdateAccessToken update user's access token
func (dao *UserDAO) UpdateAccessToken(ctx context.Context, db *gorm.DB, user *entity.User, token string) error {
	return db.WithContext(ctx).Model(user).Update("access_token", token).Error
}

// UserListOrder identifies a supported database ordering for user lists.
type UserListOrder uint8

const (
	UserListByCreateTime UserListOrder = iota
	UserListByLastLoginTime
)

// UserListOptions contains resolved filters, ordering, and pagination.
type UserListOptions struct {
	Keyword string
	Active  *bool // nil includes both active and inactive users.
	OrderBy UserListOrder
	Desc    bool
	Offset  int
	Limit   int
}

// List returns a page of users and their filtered total. Conditions on db are
// applied before counting and pagination, so callers can add further filters.
func (dao *UserDAO) List(ctx context.Context, db *gorm.DB, opts UserListOptions) ([]*entity.User, int64, error) {
	order, err := userListOrder(opts.OrderBy, opts.Desc)
	if err != nil {
		return nil, 0, err
	}
	query := userListQuery(ctx, db, opts.Keyword, opts.Active)
	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query = query.Order(order).
		Order(clause.OrderByColumn{Column: clause.Column{Table: "user", Name: "id"}})
	if opts.Offset > 0 {
		query = query.Offset(opts.Offset)
	}
	if opts.Limit > 0 {
		query = query.Limit(opts.Limit)
	}
	users := make([]*entity.User, 0)
	err = query.Select("user.*").Find(&users).Error
	return users, total, err
}

func userListQuery(ctx context.Context, db *gorm.DB, keyword string, active *bool) *gorm.DB {
	query := db.WithContext(ctx).Model(&entity.User{})
	if keyword != "" {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(keyword)) + "%"
		query = query.Where("(LOWER(?) LIKE ? ESCAPE '!' OR LOWER(?) LIKE ? ESCAPE '!')",
			clause.Column{Table: "user", Name: "email"}, pattern,
			clause.Column{Table: "user", Name: "nickname"}, pattern)
	}
	if active != nil {
		value := "0"
		if *active {
			value = "1"
		}
		query = query.Where(clause.Eq{Column: clause.Column{Table: "user", Name: "is_active"}, Value: value})
	}
	return query
}

func userListOrder(order UserListOrder, desc bool) (clause.OrderByColumn, error) {
	var field string
	switch order {
	case UserListByCreateTime:
		field = "create_time"
	case UserListByLastLoginTime:
		field = "last_login_time"
	default:
		return clause.OrderByColumn{}, fmt.Errorf("unsupported user list order: %d", order)
	}
	return clause.OrderByColumn{Column: clause.Column{Table: "user", Name: field}, Desc: desc}, nil
}

// Delete delete user by string ID.
func (dao *UserDAO) Delete(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Where("id = ?", id).Delete(&entity.User{}).Error
}

// HardDelete hard delete user by string ID
func (dao *UserDAO) HardDelete(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Unscoped().Where("id = ?", id).Delete(&entity.User{}).Error
}

// ListByEmail returns all users matching the given email address.
func (dao *UserDAO) ListByEmail(ctx context.Context, db *gorm.DB, email string) ([]*entity.User, error) {
	var users []*entity.User
	err := db.WithContext(ctx).Where("LOWER(email) = ?", common.NormalizeEmail(email)).Find(&users).Error
	return users, err
}
