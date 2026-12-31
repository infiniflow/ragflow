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

package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"ragflow/internal/agent/sandbox"
	"ragflow/internal/common"
	"ragflow/internal/compliance"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/clickhouse"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/server"
	servicepkg "ragflow/internal/service"
	"ragflow/internal/storage"
	"ragflow/internal/transaction"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Service admin service layer
type Service struct {
	userDAO              *dao.UserDAO
	licenseDAO           *dao.LicenseDAO
	timeRecordDAO        *dao.TimeRecordDAO
	systemSettingsDAO    *dao.SystemSettingsDAO
	tenantDAO            *dao.TenantDAO
	userTenantDAO        *dao.UserTenantDAO
	fileDAO              *dao.FileDAO
	documentDAO          *dao.DocumentDAO
	taskDAO              *dao.TaskDAO
	kbDAO                *dao.KnowledgebaseDAO
	canvasDAO            *dao.UserCanvasDAO
	chatDAO              *dao.ChatDAO
	chatSessionDAO       *dao.ChatSessionDAO
	apiTokenDAO          *dao.APITokenDAO
	api4ConvDAO          *dao.API4ConversationDAO
	ingestionTaskDAO     *dao.IngestionTaskDAO
	ingestionTaskLogDao  *dao.IngestionTaskLogDAO
	ingestionTaskSvc     *servicepkg.IngestionTaskService
	modelProviderService *servicepkg.ModelProviderService

	BillingProductDAO      *dao.BillingProductDAO
	BillingSubscriptionDAO *dao.BillingSubscriptionDAO
	MemoryDAO              *dao.MemoryDAO
	SearchDAO              *dao.SearchDAO
}

// NewService create admin service
func NewService() *Service {
	return &Service{
		userDAO:              dao.NewUserDAO(),
		licenseDAO:           dao.NewLicenseDAO(),
		timeRecordDAO:        dao.NewTimeRecordDAO(),
		systemSettingsDAO:    dao.NewSystemSettingsDAO(),
		tenantDAO:            dao.NewTenantDAO(),
		userTenantDAO:        dao.NewUserTenantDAO(),
		fileDAO:              dao.NewFileDAO(),
		documentDAO:          dao.NewDocumentDAO(),
		taskDAO:              dao.NewTaskDAO(),
		kbDAO:                dao.NewKnowledgebaseDAO(),
		canvasDAO:            dao.NewUserCanvasDAO(),
		chatDAO:              dao.NewChatDAO(),
		chatSessionDAO:       dao.NewChatSessionDAO(),
		apiTokenDAO:          dao.NewAPITokenDAO(),
		api4ConvDAO:          dao.NewAPI4ConversationDAO(),
		ingestionTaskDAO:     dao.NewIngestionTaskDAO(),
		ingestionTaskLogDao:  dao.NewIngestionTaskLogDAO(),
		ingestionTaskSvc:     servicepkg.NewIngestionTaskService(),
		modelProviderService: servicepkg.NewModelProviderService(),

		BillingProductDAO:      dao.NewBillingProductDAO(),
		BillingSubscriptionDAO: dao.NewBillingSubscriptionDAO(),
		MemoryDAO:              dao.NewMemoryDAO(),
		SearchDAO:              dao.NewSearchDAO(),
	}
}

// Logout user logout
func (s *Service) Logout(ctx context.Context, user interface{}) error {
	// Invalidate token by setting it to INVALID_ prefix
	if u, ok := user.(*entity.User); ok {
		invalidToken := "INVALID_" + generateRandomHex(16)
		return s.userDAO.UpdateAccessToken(ctx, dao.DB, u, invalidToken)
	}
	return nil
}

// GetUserByToken get user by access token
func (s *Service) GetUserByToken(ctx context.Context, token string) (*entity.User, error) {
	user, err := s.userDAO.GetByAccessToken(ctx, dao.DB, token)
	if err != nil {
		return nil, common.ErrInvalidToken
	}

	if user.IsSuperuser == nil || !*user.IsSuperuser {
		return nil, common.ErrNotAdmin
	}

	if user.IsActive != "1" {
		return nil, fmt.Errorf("user inactive")
	}

	return user, nil
}

// generateRandomHex generate random hex string
func generateRandomHex(n int) string {
	bytes := make([]byte, n)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// CreateUser create a new user
// Parameters:
//   - username: email address of the user
//   - password: encrypted password (base64 encoded RSA encrypted)
//   - role: user role ("user" or "admin")
//   - nickname: display name of the user (optional)
//
// Returns:
//   - map[string]interface{}: user information without password
//   - error: error message
func (s *Service) CreateUser(ctx context.Context, username, password, role, nickname string) (map[string]interface{}, error) {
	if !common.IsValidEmail(username) {
		return nil, fmt.Errorf("invalid email address: %s", username)
	}

	existUser, _ := s.userDAO.GetByEmail(ctx, dao.DB, username)
	if existUser != nil {
		return nil, fmt.Errorf("user '%s' already exists", username)
	}

	decryptedPassword, err := common.DecryptPassword(password)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt password: %w", err)
	}

	hashedPassword, err := common.GenerateWerkzeugPasswordHash(decryptedPassword)
	if err != nil {
		return nil, fmt.Errorf("failed to hash password: %w", err)
	}

	userID := common.GenerateToken()
	accessToken := common.GenerateToken()
	status := "1"
	loginChannel := "password"
	isSuperuser := role == "admin"

	user := &entity.User{
		ID:              userID,
		AccessToken:     &accessToken,
		Email:           username,
		Nickname:        nickname,
		Password:        &hashedPassword,
		Status:          &status,
		IsActive:        "1",
		IsAuthenticated: "1",
		IsAnonymous:     "0",
		LoginChannel:    &loginChannel,
		IsSuperuser:     &isSuperuser,
	}

	// Tenant (tenant_id = user_id). Get default model IDs from config.
	tenantName := user.Nickname
	cfg := server.GetConfig()
	chatModel := ""
	embeddingModel := ""
	asrModel := ""
	vlmModel := ""
	rerankModel := ""
	var ttsModel *string = nil
	var ocrModel *string = nil
	parserIDs := "naive:General,qa:Q&A,manual:Manual,table:Table,paper:Paper,book:Book,laws:Laws,presentation:Presentation,picture:Picture,one:One,audio:Audio,email:Email"
	if cfg != nil {
		chatModel = cfg.GetDefaultChatModel().Name
		embeddingModel = cfg.GetDefaultEmbeddingModel().Name
		asrModel = cfg.GetDefaultASRModel().Name
		vlmModel = cfg.GetDefaultVisionModel().Name
		rerankModel = cfg.GetDefaultRerankModel().Name
		ttsModelStr := cfg.GetDefaultTTSModel().Name
		ttsModel = &ttsModelStr
		ocrModelStr := cfg.GetDefaultOCRModel().Name
		ocrModel = &ocrModelStr
	}

	tenantStatus := "1"
	tenant := &entity.Tenant{
		ID:        userID,
		Name:      &tenantName,
		ParserIDs: parserIDs,
		Credit:    512,
		Status:    &tenantStatus,
	}

	// User-tenant relation.
	userTenantStatus := "1"
	userTenant := &entity.UserTenant{
		ID:        common.GenerateToken(),
		UserID:    userID,
		TenantID:  userID,
		Role:      "owner",
		InvitedBy: userID,
		Status:    &userTenantStatus,
		LLMID:     chatModel,
		EmbdID:    embeddingModel,
		ASRID:     asrModel,
		Img2TxtID: vlmModel,
		RerankID:  rerankModel,
		TTSID:     ttsModel,
		OCRID:     ocrModel,
	}

	// Root file folder.
	fileID := common.GenerateToken()
	fileLocation := ""
	file := &entity.File{
		ID:        fileID,
		ParentID:  fileID,
		UserID:    userID,
		TenantID:  userID,
		CreatedBy: userID,
		Name:      "/",
		Type:      "folder",
		Size:      0,
		Location:  &fileLocation,
	}

	if _, err = transaction.CreateUser(ctx, dao.DB, user, tenant, userTenant, file, s.tenantDAO, nil); err != nil {
		return nil, err
	}

	common.Info("Create user success with tenant and related data", zap.String("username", username))

	return map[string]interface{}{
		"id":           user.ID,
		"email":        user.Email,
		"nickname":     user.Nickname,
		"is_active":    user.IsActive,
		"is_superuser": isSuperuser,
		"create_date":  user.CreateDate,
	}, nil
}

// GetUserDetails get user details
func (s *Service) GetUserDetails(ctx context.Context, username string) (map[string]interface{}, error) {
	user, err := s.userDAO.GetByEmail(ctx, dao.DB, username)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.ErrUserNotFound
		}
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	return map[string]interface{}{
		"id":              user.ID,
		"avatar":          user.Avatar,
		"email":           user.Email,
		"language":        user.Language,
		"last_login_time": user.LastLoginTime,
		"is_active":       user.IsActive,
		"is_anonymous":    user.IsAnonymous,
		"login_channel":   user.LoginChannel,
		"status":          user.Status,
		"is_superuser":    user.IsSuperuser,
		"create_date":     user.CreateDate,
		"update_date":     user.UpdateDate,
	}, nil
}

func (s *Service) getUserForMutation(ctx context.Context, db *gorm.DB, identifier string) (*entity.User, error) {
	if strings.Contains(identifier, "@") {
		users, err := s.userDAO.ListByEmail(ctx, db, identifier)
		if err != nil {
			return nil, fmt.Errorf("failed to get user: %w", err)
		}
		if len(users) == 0 {
			return nil, common.ErrUserNotFound
		}
		if len(users) > 1 {
			return nil, common.NewCodedError(common.CodeConflict, "Email matches more than one user")
		}
		return users[0], nil
	}
	user, err := s.userDAO.GetByID(ctx, db, identifier)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, common.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}
	return user, nil
}

// DeleteUser delete user with cascade delete of all related data
// Parameters:
//   - identifier: user ID or email address to delete
//
// Returns:
//   - *servicepkg.DeleteUserResult
//   - error: error message
func (s *Service) DeleteUser(ctx context.Context, identifier string) (*servicepkg.DeleteUserResult, error) {
	user, err := s.getUserForMutation(ctx, dao.DB, identifier)
	if err != nil {
		return nil, err
	}

	// Check if user is active - cannot delete active users
	if user.IsActive == "1" {
		return nil, fmt.Errorf("user '%s' is active and can't be deleted. Please deactivate the user first", user.Email)
	}

	// Check if user is superuser - cannot delete admin accounts
	if user.IsSuperuser != nil && *user.IsSuperuser {
		return nil, fmt.Errorf("user '%s' is admin account and cannot be deleted", user.Email)
	}

	deletion := servicepkg.UserDeletionService{}
	snapshot, result, err := deletion.DeleteTx(ctx, dao.DB, user)
	if err != nil {
		return nil, err
	}
	// dao.DB is a standalone handle: DeleteTx committed on return, so it is safe
	// to clean up the external resources captured in the snapshot now.
	warnings := deletion.CleanupUserExternal(ctx, snapshot)
	if len(warnings) > 0 {
		details := result.DeletedDetails
		doneIndex := len(details)
		for i, detail := range details {
			if detail == "Delete done!" {
				doneIndex = i
				break
			}
		}
		merged := make([]string, 0, len(details)+len(warnings))
		merged = append(merged, details[:doneIndex]...)
		merged = append(merged, warnings...)
		merged = append(merged, details[doneIndex:]...)
		result.DeletedDetails = merged
	}
	return result, nil
}

// ChangePassword change user password
// Parameters:
//   - actorID: ID of the administrator making the change
//   - identifier: user ID or email address
//   - newPassword: new encrypted password (base64 encoded RSA encrypted)
//
// Returns:
//   - error: error message
func (s *Service) ChangePassword(ctx context.Context, actorID, identifier, newPassword string) error {
	user, err := s.getUserForMutation(ctx, dao.DB, identifier)
	if err != nil {
		return err
	}

	if err := checkAdminPasswordChangeTarget(actorID, user.ID); err != nil {
		return err
	}

	decryptedPassword, err := common.DecryptPassword(newPassword)
	if err != nil {
		return fmt.Errorf("failed to decrypt password: %w", err)
	}

	if user.Password != nil && common.CheckWerkzeugPassword(decryptedPassword, *user.Password) {
		return nil
	}

	hashedPassword, err := common.GenerateWerkzeugPasswordHash(decryptedPassword)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	user.Password = &hashedPassword

	if err = s.userDAO.Update(ctx, dao.DB, user); err != nil {
		return fmt.Errorf("failed to update user: %w", err)
	}

	return nil
}

// UpdateUserActivateStatus enables or disables a user by ID or email.
func (s *Service) UpdateUserActivateStatus(ctx context.Context, actorID, identifier string, isActive bool) error {
	if isActive {
		user, err := s.getUserForMutation(ctx, dao.DB, identifier)
		if err != nil || user.IsActive == "1" {
			return err
		}
		return dao.DB.WithContext(ctx).Model(user).Update("is_active", "1").Error
	}

	return s.reduceUserAccess(ctx, actorID, identifier, "deactivate", func(tx *gorm.DB, user *entity.User) error {
		if user.IsActive == "0" {
			return nil
		}
		return tx.Model(user).Updates(map[string]any{
			"is_active":    "0",
			"access_token": "INVALID_" + common.GenerateToken(),
		}).Error
	})
}

// SQLite has no FOR UPDATE. Serialize these transactions across service instances.
var sqliteAccessMu sync.Mutex

func (s *Service) reduceUserAccess(ctx context.Context, actorID, identifier, action string, apply func(*gorm.DB, *entity.User) error) error {
	if dao.DB.Dialector.Name() == "sqlite" {
		sqliteAccessMu.Lock()
		defer sqliteAccessMu.Unlock()
	}
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock in the same order before looking up either target. Two rows
		// suffice to prove another active administrator will remain.
		lock := clause.Locking{Strength: "UPDATE"}
		var ids []string
		if err := tx.Model(&entity.User{}).Clauses(lock).
			Where("is_superuser = ? AND is_active = ? AND status = ?", true, "1", entity.StatusValid).
			Order("id").Limit(2).Pluck("id", &ids).Error; err != nil {
			return fmt.Errorf("lock active administrators: %w", err)
		}
		user, err := s.getUserForMutation(ctx, tx.Clauses(lock), identifier)
		if err != nil {
			return err
		}
		if actorID == user.ID {
			return common.NewCodedError(common.CodeConflict, "can't "+action+" current user: "+identifier)
		}
		if len(ids) < 2 && user.IsSuperuser != nil && *user.IsSuperuser &&
			user.IsActive == "1" && user.Status != nil && *user.Status == string(entity.StatusValid) {
			return common.NewCodedError(common.CodeConflict, "At least one active superuser is required")
		}
		return apply(tx, user)
	})
}

// GrantAdmin grant admin privileges
// Parameters:
//   - actorID: ID of the administrator making the change
//   - identifier: user ID or email address
//
// Returns:
//   - error: error message
func (s *Service) GrantAdmin(ctx context.Context, actorID, identifier string) error {
	user, err := s.getUserForMutation(ctx, dao.DB, identifier)
	if err != nil {
		return err
	}

	if actorID == user.ID {
		return common.NewCodedError(common.CodeConflict, "can't grant current user: "+identifier)
	}

	if user.IsSuperuser != nil && *user.IsSuperuser {
		return nil
	}

	return dao.DB.WithContext(ctx).Model(user).Update("is_superuser", true).Error
}

// RevokeAdmin revokes admin privileges by ID or email.
func (s *Service) RevokeAdmin(ctx context.Context, actorID, identifier string) error {
	return s.reduceUserAccess(ctx, actorID, identifier, "revoke", func(tx *gorm.DB, user *entity.User) error {
		if user.IsSuperuser == nil || !*user.IsSuperuser {
			return nil
		}
		return tx.Model(user).Update("is_superuser", false).Error
	})
}

// API Key methods

// ListUserAPITokens get user API keys
func (s *Service) ListUserAPITokens(ctx context.Context, username string) ([]map[string]interface{}, error) {
	// 1. Get user details
	user, err := s.userDAO.GetByEmail(ctx, dao.DB, username)
	if err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}

	// 2. Get user's tenants
	userTenants, err := s.userTenantDAO.GetByUserIDAndRole(ctx, dao.DB, user.ID, "owner")
	if err != nil || len(userTenants) == 0 {
		return nil, fmt.Errorf("tenant not found")
	}

	tenantID := userTenants[0].TenantID

	// 3. Get API tokens by tenant ID
	tokens, err := s.apiTokenDAO.GetByTenantID(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get API tokens: %w", err)
	}

	// 4. Convert to map slice
	result := make([]map[string]interface{}, 0, len(tokens))
	for _, token := range tokens {
		result = append(result, map[string]interface{}{
			"user_id":     token.UserID,
			"tenant_id":   token.TenantID,
			"token":       token.Token,
			"beta":        token.Beta,
			"dialog_id":   token.DialogID,
			"source":      token.Source,
			"create_time": token.CreateTime,
			"create_date": token.CreateDate,
			"update_time": token.UpdateTime,
			"update_date": token.UpdateDate,
		})
	}

	return result, nil
}

// GenerateUserAPIToken generate API key for user
func (s *Service) GenerateUserAPIToken(ctx context.Context, username string) (map[string]interface{}, error) {
	// 1. Get user details
	user, err := s.userDAO.GetByEmail(ctx, dao.DB, username)
	if err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}

	// 2. Get user's tenants
	userTenants, err := s.userTenantDAO.GetByUserIDAndRole(ctx, dao.DB, user.ID, "owner")
	if err != nil || len(userTenants) == 0 {
		return nil, fmt.Errorf("tenant not found")
	}

	tenantID := userTenants[0].TenantID

	// 3. Generate API token
	key := common.GenerateAPIToken()
	beta := common.GenerateBetaAPIToken()

	apiToken := &entity.APIToken{
		TenantID: tenantID,
		UserID:   &user.ID,
		Token:    key,
		Beta:     &beta,
	}

	// 4. Save API token
	if err = s.apiTokenDAO.Create(ctx, dao.DB, apiToken); err != nil {
		return nil, fmt.Errorf("failed to generate API key: %w", err)
	}

	return map[string]interface{}{
		"user_id":     user.ID,
		"tenant_id":   tenantID,
		"token":       key,
		"beta":        beta,
		"create_time": apiToken.CreateTime,
		"create_date": apiToken.CreateDate,
		"update_time": apiToken.UpdateTime,
		"update_date": apiToken.UpdateDate,
	}, nil
}

// DeleteUserAPIToken delete user API key
func (s *Service) DeleteUserAPIToken(ctx context.Context, username, key string) error {
	// 1. Get user details
	user, err := s.userDAO.GetByEmail(ctx, dao.DB, username)
	if err != nil {
		return fmt.Errorf("user not found: %w", err)
	}

	// 2. Get user's tenants
	userTenants, err := s.userTenantDAO.GetByUserIDAndRole(ctx, dao.DB, user.ID, "owner")
	if err != nil || len(userTenants) == 0 {
		return fmt.Errorf("tenant not found")
	}

	tenantID := userTenants[0].TenantID

	// 3. Delete API token
	rowsAffected, err := s.apiTokenDAO.DeleteByTenantIDAndToken(ctx, dao.DB, tenantID, key)
	if err != nil {
		return fmt.Errorf("failed to delete API key: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("API key not found or could not be deleted")
	}

	return nil
}

type ServiceStatus struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Status  string `json:"status"`
	Elapsed string `json:"elapsed"`
	Message string `json:"message"`
}

func newServiceStatus(typeStr, nameStr, host string, port int, statusStr string, startTime time.Time, messageStr string) ServiceStatus {
	return ServiceStatus{
		Type:    typeStr,
		Name:    nameStr,
		Host:    host,
		Port:    port,
		Status:  statusStr,
		Elapsed: fmt.Sprintf("%.1d", time.Since(startTime).Milliseconds()),
		Message: messageStr,
	}
}

func serviceEndpoint(raw string, defaultPort int) (string, int) {
	if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
		raw = parsed.Host
	}
	host, port, err := net.SplitHostPort(raw)
	if err == nil {
		var portNumber int
		fmt.Sscanf(port, "%d", &portNumber)
		return host, portNumber
	}
	return raw, defaultPort
}

// ListServices get all services
func (s *Service) ListServices(ctx context.Context) ([]ServiceStatus, error) {

	var results []ServiceStatus

	globalConfig := server.GetConfig()
	// Database
	databaseType := globalConfig.DatabaseType()
	switch databaseType {
	case "mysql":
		mysqlStatus := s.getMySQLStatus(ctx)
		results = append(results, mysqlStatus)
	case "vastbase":
		vastbaseConfig := globalConfig.GetVastbaseMetaConfig()
		results = append(results, s.pingDatabaseStatus(ctx, "vastbase", vastbaseConfig.Host, vastbaseConfig.Port))
	default:
		mysqlConfig := globalConfig.GetMySQLConfig()
		results = append(results, newServiceStatus("database", databaseType, mysqlConfig.Host, mysqlConfig.Port, "not available", time.Now(), "not supported database type"))
	}

	// Doc engine
	docEngineImpl := engine.Get()
	docHost, docPort := "-", 0
	if docEngineImpl.GetType() == "infinity" {
		docHost, docPort = serviceEndpoint(globalConfig.GetInfinityConfig().URI, 0)
	} else if docEngineImpl.GetType() == "elasticsearch" {
		docHost, docPort = serviceEndpoint(globalConfig.GetElasticsearchConfig().Hosts, 0)
	} else if docEngineImpl.GetType() == "opensearch" {
		docHost, docPort = serviceEndpoint(globalConfig.GetOpenSearchConfig().Hosts, 0)
	}
	err := docEngineImpl.Ping(ctx)
	if err == nil {
		results = append(results, newServiceStatus("doc_engine", docEngineImpl.GetType(), docHost, docPort, "alive", time.Now(), ""))
	} else {
		results = append(results, newServiceStatus("doc_engine", docEngineImpl.GetType(), docHost, docPort, "timeout", time.Now(), err.Error()))
	}

	// storage engine
	storageImpl := storage.GetStorageFactory().GetStorage()
	storageHost, storagePort := "-", 0
	if storageImpl.Type() == "minio" {
		storageHost, storagePort = serviceEndpoint(globalConfig.GetMinioConfig().Host, 0)
	}
	storageHealth := storageImpl.Health(ctx)
	if storageHealth {
		results = append(results, newServiceStatus("storage_engine", storageImpl.Type(), storageHost, storagePort, "alive", time.Now(), ""))
	} else {
		results = append(results, newServiceStatus("storage_engine", storageImpl.Type(), storageHost, storagePort, "timeout", time.Now(), ""))
	}

	// cache engine
	cacheType := globalConfig.CacheEngineType()
	switch cacheType {
	// The Go stack talks to Kvrocks. "redis" is accepted for backwards
	// compatibility with the shared service_conf.yaml.template; both map to
	// the same Kvrocks backend, so probe the same connection.
	case "redis", "kvrocks":
		kvrocksStatus := s.getKvrocksStatus(ctx)
		results = append(results, kvrocksStatus)
	default:
		redisConfig := globalConfig.GetKvrocksConfig()
		results = append(results, newServiceStatus("cache", cacheType, redisConfig.Host, redisConfig.Port, "not available", time.Now(), "not supported cache type"))
	}

	// message queue
	messageQueueImpl := engine.GetMessageQueueEngine()
	messageQueueStatus := messageQueueImpl.CheckStatus()
	if messageQueueStatus == "CONNECTED" {
		messageQueueStatus = "alive"
	}
	natsConfig := globalConfig.GetNATSConfig()
	results = append(results, newServiceStatus("message_queue", messageQueueImpl.Type(), natsConfig.Host, natsConfig.Port, messageQueueStatus, time.Now(), ""))

	results = append(results, s.GetEEServicesStatus(ctx)...)

	serverList := GlobalServerStore.ListInfos()
	serverList = AppendServiceList(serverList)
	for _, serverStatus := range serverList {
		now := time.Now()
		serverItem := newServiceStatus(string(serverStatus.ServerType), serverStatus.ServerName, serverStatus.Host, serverStatus.Port, "", serverStatus.Timestamp, "")
		// the difference between now and serverStatus.Timestamp is less than 5 seconds, then the server is alive
		if now.Sub(serverStatus.Timestamp) < 5*globalConfig.GetHeartbeatInterval() {
			serverItem.Status = "alive"
		} else {
			serverItem.Status = "timeout"
		}
		results = append(results, serverItem)
	}

	return results, nil
}

// GetServicesByType get services by type
func (s *Service) GetServicesByType(serviceType string) ([]map[string]interface{}, error) {
	return nil, errors.New("get_services_by_type: not implemented")
}

// getMySQLStatus gets MySQL service status
func (s *Service) getMySQLStatus(ctx context.Context) ServiceStatus {

	serviceType := "database"
	name := "mysql"
	startTime := time.Now()

	sqlDB, err := dao.DB.DB()
	if err != nil {
		mysqlConfig := server.GetConfig().GetMySQLConfig()
		return newServiceStatus(serviceType, name, mysqlConfig.Host, mysqlConfig.Port, "not connected", startTime, err.Error())
	}

	// Execute SELECT 1 to check connectivity, with the same 3s cap as the
	// non-MySQL database probe so an unreachable host cannot hold ListServices.
	err = pingWithTimeout(ctx, sqlDB)
	if err != nil {
		mysqlConfig := server.GetConfig().GetMySQLConfig()
		return newServiceStatus(serviceType, name, mysqlConfig.Host, mysqlConfig.Port, "timeout", startTime, err.Error())
	}

	mysqlConfig := server.GetConfig().GetMySQLConfig()
	return newServiceStatus(serviceType, name, mysqlConfig.Host, mysqlConfig.Port, "alive", startTime, "")
}

// pingWithTimeout caps a connectivity probe at 3s. The DSN allows a 30s
// connect_timeout, so an unreachable host would otherwise stall the request.
// A caller deadline shorter than 3s is preserved by context.WithTimeout.
func pingWithTimeout(ctx context.Context, sqlDB *sql.DB) error {
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return sqlDB.PingContext(pingCtx)
}

// pingDatabaseStatus reports the SQL metadata database status for the
// non-MySQL backends. The connectivity probe is the same SELECT 1 ping the
// MySQL path uses; only the reported endpoint differs.
func (s *Service) pingDatabaseStatus(ctx context.Context, name, host string, port int) ServiceStatus {
	serviceType := "database"
	startTime := time.Now()

	sqlDB, err := dao.DB.DB()
	if err != nil {
		return newServiceStatus(serviceType, name, host, port, "not connected", startTime, err.Error())
	}

	// The DSN allows a 30s connect_timeout, so an unreachable host would
	// otherwise hold ListServices for the full dial timeout.
	if err = pingWithTimeout(ctx, sqlDB); err != nil {
		return newServiceStatus(serviceType, name, host, port, "timeout", startTime, err.Error())
	}

	return newServiceStatus(serviceType, name, host, port, "alive", startTime, "")
}

// getKvrocksStatus gets the Kvrocks service status.
func (s *Service) getKvrocksStatus(ctx context.Context) ServiceStatus {

	serviceType := "cache"
	name := "kvrocks"

	startTime := time.Now()
	kvrocksConfig := server.GetConfig().GetKvrocksConfig()

	kvrocksClient := kvrocks.Get()
	if kvrocksClient.Health(ctx) {
		return newServiceStatus(serviceType, name, kvrocksConfig.Host, kvrocksConfig.Port, "alive", startTime, "")
	}

	return newServiceStatus(serviceType, name, kvrocksConfig.Host, kvrocksConfig.Port, "timeout", startTime, "Kvrocks health check failed")
}

// getESClusterStats gets Elasticsearch cluster stats
func (s *Service) getESClusterStats(ctx context.Context, serviceType string) map[string]interface{} {
	name := "elasticsearch"
	startTime := time.Now()

	// The backend registers its own probe; this package never imports one. A
	// build that does not link Elasticsearch — the desktop edition — has no
	// probe for it and reports the backend as absent, which is the truth: the
	// process has nowhere to dial.
	clusterStats, err := engine.ProbeService(ctx, name, server.GetConfig())
	if err != nil {
		return map[string]interface{}{
			"type":    serviceType,
			"name":    name,
			"status":  "timeout",
			"elapsed": fmt.Sprintf("%.1d", time.Since(startTime).Milliseconds()),
			"message": fmt.Sprintf("error: %s", err.Error()),
		}
	}

	return map[string]interface{}{
		"type":    serviceType,
		"name":    name,
		"status":  "alive",
		"elapsed": fmt.Sprintf("%.1d", time.Since(startTime).Milliseconds()),
		"message": clusterStats,
	}
}

// checkTaskExecutorAlive checks if task executor is alive
func (s *Service) checkTaskExecutorAlive(name string) (map[string]interface{}, error) {
	// TODO: Implement actual task executor health check
	return map[string]interface{}{
		"service_name": name,
		"status":       "unknown",
		"message":      "Task executor health check not implemented",
	}, nil
}

// checkNatsAlive checks if NATS is alive
func (s *Service) checkNatsAlive(name string, ip string, port int) (map[string]interface{}, error) {

	msgQueueEngine := engine.GetMessageQueueEngine()
	if msgQueueEngine == nil {
		return map[string]interface{}{
			"service_name": name,
			"status":       "Message queue engine not initialized",
		}, nil
	}

	status := msgQueueEngine.CheckStatus()

	return map[string]interface{}{
		"service_name": name,
		"status":       status,
	}, nil
}

// checkTracingAlive checks if tracing is alive
func (s *Service) checkTracingAlive(name string) (map[string]interface{}, error) {
	return map[string]interface{}{
		"service_name": name,
		"status":       "unknown",
		"message":      "Tracing health check not implemented",
	}, nil
}

// checkOlapAlive checks if ClickHouse is alive
func (s *Service) checkOlapAlive(name string) (map[string]interface{}, error) {
	clickhouseDriver := clickhouse.GetDriver()
	if clickhouseDriver == nil {
		return map[string]interface{}{
			"service_name": name,
			"status":       "unknown",
		}, nil
	}

	status, err := clickhouseDriver.Status()
	if err != nil {
		return map[string]interface{}{
			"service_name": name,
			"status":       "timeout",
			"message":      fmt.Sprintf("error: %s", err.Error()),
		}, nil
	}

	return map[string]interface{}{
		"service_name": name,
		"status":       "alive",
		"message":      status,
	}, nil
}

// ShutdownService shutdown service
func (s *Service) ShutdownService(serviceName string) (map[string]interface{}, error) {
	// TODO: Implement with proper service manager
	return map[string]interface{}{
		"command":      "shutdown service",
		"service_name": serviceName,
		"error":        "shutdown service not implemented",
	}, nil
}

// StartService start service
func (s *Service) StartService(serviceName string) (map[string]interface{}, error) {
	return map[string]interface{}{
		"command":      "start service",
		"service_name": serviceName,
		"error":        "command 'start service' isn't implemented",
	}, nil
}

// RestartService restart service
func (s *Service) RestartService(serviceName string) (map[string]interface{}, error) {
	return map[string]interface{}{
		"command":      "restart service",
		"service_name": serviceName,
		"error":        "command 'restart service' isn't implemented",
	}, nil
}

// AdminException admin exception error
type AdminException struct {
	Message string
	Code    int
}

// Error implement error interface
func (e *AdminException) Error() string {
	return e.Message
}

// NewAdminException create admin exception
func NewAdminException(message string) *AdminException {
	return &AdminException{
		Message: message,
		Code:    400,
	}
}

// GetVariable get variable by name
// Returns the exact system setting with the given name, or settings matching the
// given name prefix when an exact setting does not exist.
func (s *Service) GetVariable(ctx context.Context, varName string) ([]map[string]interface{}, error) {
	settings, err := s.systemSettingsDAO.GetByName(ctx, dao.DB, varName)
	if err != nil {
		return nil, err
	}

	if len(settings) == 0 {
		settings, err = s.systemSettingsDAO.GetByNamePrefix(ctx, dao.DB, varName)
		if err != nil {
			return nil, err
		}
		if len(settings) == 0 {
			return nil, NewAdminException("Can't get setting: " + varName)
		}
	}
	return entity.FormatSystemSettings(settings), nil
}

// ListAllVariables list all variables
// Returns all system settings from database
func (s *Service) ListAllVariables(ctx context.Context) ([]map[string]interface{}, error) {
	settings, err := s.systemSettingsDAO.GetAll(ctx, dao.DB)
	if err != nil {
		return nil, err
	}

	return entity.FormatSystemSettings(settings), nil
}

// SetVariable set variable
// Creates or updates a system setting
// If the setting exists, updates it; otherwise creates a new one
func (s *Service) SetVariable(ctx context.Context, varName, varValue string) error {
	if isModelCacheSetting(varName) {
		value, err := strconv.ParseInt(varValue, 10, 64)
		if err != nil {
			return NewAdminException(varName + " must be a positive integer")
		}
		if validationErr := validateModelCacheSetting(varName, value); validationErr != nil {
			return NewAdminException(validationErr.Error())
		}
	}
	if err := s.setVariable(ctx, dao.DB, varName, varValue); err != nil {
		return err
	}
	if isModelCacheSetting(varName) {
		return s.applyModelCacheSetting(ctx, varName, varValue)
	}
	return nil
}

func isModelCacheSetting(name string) bool {
	return strings.EqualFold(name, modelModule.ModelCacheSettingMaxEntries) ||
		strings.EqualFold(name, modelModule.ModelCacheSettingTTLHours)
}

func validateModelCacheSetting(name string, value int64) error {
	if value <= 0 {
		return fmt.Errorf("%s must be a positive integer", name)
	}
	if strings.EqualFold(name, modelModule.ModelCacheSettingMaxEntries) && value > modelModule.MaxModelCacheEntries {
		return fmt.Errorf("%s exceeds the supported maximum", name)
	}
	if strings.EqualFold(name, modelModule.ModelCacheSettingTTLHours) && value > modelModule.MaxModelCacheTTLHours {
		return fmt.Errorf("%s exceeds the supported maximum", name)
	}
	return nil
}

// SyncModelCacheSettings copies the persisted Admin settings into shared
// Kvrocks state, where every API and ingestion process applies them.
func (s *Service) SyncModelCacheSettings(ctx context.Context) error {
	options := modelModule.DefaultModelCacheOptions()
	maxEntries, err := s.modelCacheSetting(ctx, modelModule.ModelCacheSettingMaxEntries, options.MaxEntries)
	if err != nil {
		return err
	}
	ttlHours, err := s.modelCacheSetting(ctx, modelModule.ModelCacheSettingTTLHours, int64(options.TTL/time.Hour))
	if err != nil {
		return err
	}
	client := kvrocks.Get()
	if client == nil {
		return errors.New("Kvrocks is not initialized; cannot apply model cache settings")
	}
	evictions, _, err := client.SetModelCacheConfig(ctx, maxEntries, time.Duration(ttlHours)*time.Hour)
	if err != nil {
		return fmt.Errorf("apply model cache settings: %w", err)
	}
	modelModule.RecordModelCacheEvictions(evictions)
	return nil
}

func (s *Service) applyModelCacheSetting(ctx context.Context, name, value string) error {
	client := kvrocks.Get()
	if client == nil {
		return errors.New("Kvrocks is not initialized; cannot apply model cache settings")
	}
	setting, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return NewAdminException(name + " must be a positive integer")
	}
	if validationErr := validateModelCacheSetting(name, setting); validationErr != nil {
		return NewAdminException(validationErr.Error())
	}
	defaults := modelModule.DefaultModelCacheOptions()
	var applyErr error
	var evictions int64
	if strings.EqualFold(name, modelModule.ModelCacheSettingMaxEntries) {
		evictions, _, applyErr = client.UpdateModelCacheMaxEntries(ctx, setting, defaults.MaxEntries, defaults.TTL)
	} else {
		evictions, _, applyErr = client.UpdateModelCacheTTL(ctx, time.Duration(setting)*time.Hour, defaults.MaxEntries, defaults.TTL)
	}
	if applyErr != nil {
		return fmt.Errorf("apply model cache setting %s: %w", name, applyErr)
	}
	modelModule.RecordModelCacheEvictions(evictions)
	return nil
}

func (s *Service) modelCacheSetting(ctx context.Context, name string, fallback int64) (int64, error) {
	settings, err := s.systemSettingsDAO.GetByName(ctx, dao.DB, name)
	if err != nil {
		return 0, err
	}
	if len(settings) == 0 {
		return fallback, nil
	}
	if len(settings) != 1 {
		return 0, NewAdminException("Can't read more than 1 setting: " + name)
	}
	value, err := strconv.ParseInt(settings[0].Value, 10, 64)
	if err != nil {
		return 0, NewAdminException(name + " must be a positive integer")
	}
	if validationErr := validateModelCacheSetting(name, value); validationErr != nil {
		return 0, NewAdminException(validationErr.Error())
	}
	return value, nil
}

func (s *Service) setVariable(ctx context.Context, db *gorm.DB, varName, varValue string) error {
	if err := compliance.ValidateSetting(varName, varValue); err != nil {
		return err
	}
	if strings.EqualFold(varName, "api_key.max_count") {
		if _, err := entity.ParseAPITokenLimit(varValue); err != nil {
			return err
		}
	}
	settings, err := s.systemSettingsDAO.GetByName(ctx, db, varName)
	if err != nil {
		return err
	}

	if len(settings) == 1 {
		setting := &settings[0]
		if strings.EqualFold(setting.Name, "api_key.max_count") {
			if _, err := entity.ParseAPITokenLimit(varValue); err != nil {
				return err
			}
		}
		if err = entity.ValidateSystemSettingValue(*setting, varValue); err != nil {
			return err
		}
		setting.Value = varValue
		return s.systemSettingsDAO.UpdateByName(ctx, db, varName, setting)
	} else if len(settings) > 1 {
		return NewAdminException("Can't update more than 1 setting: " + varName)
	}

	dataType := entity.InferSystemSettingDataType(varName)
	newSetting := &entity.SystemSettings{
		Name:     varName,
		Value:    varValue,
		Source:   "admin",
		DataType: dataType,
	}
	if err = entity.ValidateSystemSettingValue(*newSetting, varValue); err != nil {
		return err
	}
	return s.systemSettingsDAO.Create(ctx, db, newSetting)
}

// Config methods

// ListAllConfigs list all configs
// Returns all service configurations from the config file
func (s *Service) ListAllConfigs() ([]map[string]interface{}, error) {
	result, err := server.GetAllConfigs()
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Environment methods

// ListEnvironments list all environments
func (s *Service) ListEnvironments() ([]map[string]interface{}, error) {
	result := make([]map[string]interface{}, 0)

	globalConfig := server.GetConfig()

	// DOC_ENGINE
	docEngine := globalConfig.GetEnvDocumentEngineType()
	if docEngine == "" {
		docEngine = "elasticsearch"
	}
	result = append(result, map[string]interface{}{
		"env":   "DOCUMENT_ENGINE",
		"value": docEngine,
	})

	// DEFAULT_SUPERUSER_EMAIL
	defaultSuperuserEmail := globalConfig.GetEnvDefaultSuperUserEmail()
	if defaultSuperuserEmail == "" {
		defaultSuperuserEmail = "admin@ragflow.io"
	}
	result = append(result, map[string]interface{}{
		"env":   "DEFAULT_SUPERUSER_EMAIL",
		"value": defaultSuperuserEmail,
	})

	// DB_TYPE
	dbType := globalConfig.GetEnvDatabaseType()
	if dbType == "" {
		dbType = "mysql"
	}
	result = append(result, map[string]interface{}{
		"env":   "DATABASE",
		"value": dbType,
	})

	// DEVICE
	device := globalConfig.GetEnvDeviceType()
	if device == "" {
		device = "cpu"
	}
	result = append(result, map[string]interface{}{
		"env":   "DEVICE",
		"value": device,
	})

	// STORAGE_IMPL
	storageImpl := globalConfig.GetEnvStorageType()
	if storageImpl == "" {
		storageImpl = "minio"
	}
	result = append(result, map[string]interface{}{
		"env":   "STORAGE_IMPL",
		"value": storageImpl,
	})

	return result, nil
}

// Version methods

// GetVersion get RAGFlow version
func (s *Service) GetVersion() (string, string) {
	return common.GetRAGFlowVersion(), common.GetRAGFlowType()
}

// Sandbox methods

// ListSandboxProviders list sandbox providers
func (s *Service) ListSandboxProviders() ([]map[string]interface{}, error) {
	return sandbox.ListProviders(), nil
}

// GetSandboxProviderSchema get sandbox provider schema
func (s *Service) GetSandboxProviderSchema(providerID string) (map[string]interface{}, error) {
	schema, err := sandbox.ConfigSchema(providerID)
	if err != nil {
		return nil, common.NewCodedError(common.CodeBadRequest, err.Error())
	}
	return schema, nil
}

// GetSandboxConfig get sandbox config
func (s *Service) GetSandboxConfig(ctx context.Context, providerType string) (map[string]interface{}, error) {
	settings, err := s.systemSettingsDAO.GetByNamePrefix(ctx, dao.DB, "sandbox.")
	if err != nil {
		return nil, err
	}

	values := make(map[string]string, len(settings))
	for _, setting := range settings {
		if _, exists := values[setting.Name]; exists {
			return nil, fmt.Errorf("duplicate sandbox setting: %s", setting.Name)
		}
		values[setting.Name] = setting.Value
	}
	if providerType == "" {
		providerType = "self_managed"
		if value, exists := values["sandbox.provider_type"]; exists {
			providerType = value
		}
	}
	schema, err := sandbox.ConfigSchema(providerType)
	if err != nil {
		return nil, common.NewCodedError(common.CodeBadRequest, err.Error())
	}

	raw := values["sandbox."+providerType]
	var config map[string]interface{}
	if raw != "" {
		var value interface{}
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			config = nil
		} else if value == nil {
			return nil, common.NewCodedError(common.CodeBadRequest,
				fmt.Sprintf("sandbox.%s must contain a JSON object", providerType))
		} else if object, ok := value.(map[string]interface{}); ok {
			config = object
		} else {
			return nil, common.NewCodedError(common.CodeBadRequest,
				fmt.Sprintf("sandbox.%s must contain a JSON object", providerType))
		}
	}
	if len(config) == 0 {
		config = make(map[string]interface{})
		for name, field := range schema {
			fieldSchema, ok := field.(map[string]any)
			if !ok {
				continue
			}
			if fieldSchema["readonly"] == true {
				continue
			}
			if value, ok := fieldSchema["default"]; ok && value != nil {
				config[name] = value
			}
		}
	}
	return map[string]interface{}{"provider_type": providerType, "config": config}, nil
}

// SetSandboxConfig set sandbox config
func (s *Service) SetSandboxConfig(ctx context.Context, providerType string, config map[string]interface{}, setActive bool) (map[string]interface{}, error) {
	if config == nil {
		return nil, common.NewCodedError(common.CodeBadRequest, "config must be a JSON object")
	}
	if err := sandbox.ValidateConfig(providerType, config); err != nil {
		return nil, common.NewCodedError(common.CodeBadRequest, err.Error())
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return nil, common.NewCodedError(common.CodeBadRequest, fmt.Sprintf("invalid sandbox configuration: %v", err))
	}
	err = s.systemSettingsDAO.Transaction(ctx, dao.DB, func(tx *gorm.DB) error {
		if setActive {
			if err := s.setVariable(ctx, tx, "sandbox.provider_type", providerType); err != nil {
				return err
			}
		}
		return s.setVariable(ctx, tx, "sandbox."+providerType, string(encoded))
	})
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"provider_type": providerType, "config": config}, nil
}

// TestSandboxConnection test sandbox connection
func (s *Service) TestSandboxConnection(ctx context.Context, providerType string, config map[string]interface{}) (map[string]interface{}, error) {
	result, err := sandbox.TestConnection(ctx, providerType, config)
	if err != nil {
		return nil, common.NewCodedError(common.CodeBadRequest, err.Error())
	}
	return result, nil
}

var heartBeatCount int64 = 0

// HandleHeartbeat handle heartbeat
func (s *Service) HandleHeartbeat(message *common.BaseMessage) (common.ErrorCode, map[string]interface{}, string) {
	heartBeatCount++

	status := &common.BaseMessage{
		ServerName: message.ServerName,
		ServerType: message.ServerType,
		Host:       message.Host,
		Port:       message.Port,
		Version:    message.Version,
		Timestamp:  message.Timestamp,
		Ext:        message.Ext,
	}
	return UpdateServer(message.ServerName, status)
}

// adminBootstrapPasswordFile is where a generated first-superuser password is
// stored when neither DEFAULT_SUPERUSER_PASSWORD nor ADMIN_DEFAULT_PASSWORD
// is set. docker/.env documents this path on the container logs volume.
const adminBootstrapPasswordFile = "logs/admin_bootstrap_password.txt"

// configuredSuperuserNickname returns DEFAULT_SUPERUSER_NICKNAME when it is
// non-empty after trim, and "admin" otherwise.
func configuredSuperuserNickname() string {
	if nickname := strings.TrimSpace(common.GetEnv(common.EnvDefaultSuperuserNickname)); nickname != "" {
		return nickname
	}
	return "admin"
}

// configuredSuperuserEmail returns DEFAULT_SUPERUSER_EMAIL when it is
// non-empty after trim, and "admin@ragflow.io" otherwise.
func configuredSuperuserEmail() string {
	if email := strings.TrimSpace(common.GetEnv(common.EnvDefaultSuperuserEmail)); email != "" {
		return email
	}
	return "admin@ragflow.io"
}

// configuredSuperuserPassword reads the password for a new superuser.
// DEFAULT_SUPERUSER_PASSWORD is canonical. ADMIN_DEFAULT_PASSWORD is used
// when the canonical name is empty. The boolean is false when both are empty.
func configuredSuperuserPassword() (string, bool) {
	if password := strings.TrimSpace(common.GetEnv(common.EnvDefaultSuperuserPassword)); password != "" {
		return password, true
	}
	if password := strings.TrimSpace(common.GetEnv(common.EnvAdminDefaultPassword)); password != "" {
		return password, true
	}
	return "", false
}

// superuserPasswordForNewAdmin returns the configured password, or a generated
// password written once to adminBootstrapPasswordFile. It does not fall back
// to a public default. A write failure refuses creation of the first superuser.
func superuserPasswordForNewAdmin() (string, error) {
	if password, ok := configuredSuperuserPassword(); ok {
		return password, nil
	}
	password, err := bootstrapSuperuserPassword(adminBootstrapPasswordFile)
	if err != nil {
		return "", fmt.Errorf("refuse to create the first superuser: %w", err)
	}
	return password, nil
}

func bootstrapSuperuserPassword(path string) (string, error) {
	existing, err := readBootstrapPassword(path)
	if err != nil {
		return "", err
	}
	if existing != "" {
		return existing, nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("replace empty bootstrap password file: %w", err)
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate bootstrap password: %w", err)
	}
	password := hex.EncodeToString(buf)
	if err := writeBootstrapPassword(path, password); err != nil {
		if stored, readErr := readBootstrapPassword(path); readErr == nil && stored != "" {
			return stored, nil
		}
		return "", err
	}
	common.Info("Wrote generated superuser password", zap.String("file", path))
	return password, nil
}

func readBootstrapPassword(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read bootstrap password: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func writeBootstrapPassword(path, password string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create bootstrap password directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("write bootstrap password: %w", err)
	}
	remove := true
	defer func() {
		_ = file.Close()
		if remove {
			_ = os.Remove(path)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		return fmt.Errorf("restrict bootstrap password file: %w", err)
	}
	if _, err := file.WriteString(password + "\n"); err != nil {
		return fmt.Errorf("write bootstrap password: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("write bootstrap password: %w", err)
	}
	remove = false
	return nil
}

// InitDefaultAdmin creates the first superuser when none is active.
// When DEFAULT_SUPERUSER_NICKNAME and DEFAULT_SUPERUSER_EMAIL are unset,
// it defaults to "admin" and "admin@ragflow.io". For the password, it uses
// DEFAULT_SUPERUSER_PASSWORD or ADMIN_DEFAULT_PASSWORD, or a generated
// secret written to adminBootstrapPasswordFile rather than a hardcoded default.
func (s *Service) InitDefaultAdmin() error {
	defaultNickname := configuredSuperuserNickname()
	defaultEmail := configuredSuperuserEmail()

	// Query superusers
	var users []*entity.User
	err := dao.DB.Where("is_superuser = ? AND status = ?", true, "1").Find(&users).Error
	if err != nil {
		return fmt.Errorf("failed to query superusers: %w", err)
	}

	if len(users) == 0 {
		defaultPassword, err := superuserPasswordForNewAdmin()
		if err != nil {
			return err
		}

		userID := common.GenerateToken()
		accessToken := common.GenerateToken()
		status := "1"
		loginChannel := "password"
		isSuperuser := true

		// Base64-encode the password before creating the werkzeug hash to match the
		// server's login password verification format.
		password := base64.StdEncoding.EncodeToString([]byte(defaultPassword))
		hashedPassword, err := common.GenerateWerkzeugPasswordHash(password)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}

		user := &entity.User{
			ID:              userID,
			Email:           defaultEmail,
			Nickname:        defaultNickname,
			Password:        &hashedPassword,
			AccessToken:     &accessToken,
			Status:          &status,
			IsActive:        "1",
			IsAuthenticated: "1",
			IsAnonymous:     "0",
			LoginChannel:    &loginChannel,
			IsSuperuser:     &isSuperuser,
		}

		if err = dao.DB.Create(user).Error; err != nil {
			return fmt.Errorf("can't init admin: %w", err)
		}

		if err = s.addTenantForAdmin(userID, defaultNickname); err != nil {
			return fmt.Errorf("failed to add tenant for admin: %w", err)
		}

		common.Info("Init default super user successfully")
		return nil
	}

	for _, user := range users {
		if user.IsActive != "1" {
			return fmt.Errorf("no active admin. Please update 'is_active' in db manually")
		}
	}

	for _, user := range users {
		if user.Email == defaultEmail {
			// Check if tenant exists
			var count int64
			dao.DB.Model(&entity.UserTenant{}).Where("user_id = ? AND status = ?", user.ID, "1").Count(&count)
			if count == 0 {
				nickname := defaultNickname
				if user.Nickname != "" {
					nickname = user.Nickname
				}
				if err = s.addTenantForAdmin(user.ID, nickname); err != nil {
					return err
				}
			}
			break
		}
	}

	common.Info("Init default super user successfully")
	return nil
}

// addTenantForAdmin add tenant for admin user
func (s *Service) addTenantForAdmin(userID, nickname string) error {
	status := "1"
	role := "owner"
	tenantName := nickname

	tenant := &entity.Tenant{
		ID:   userID,
		Name: &tenantName,
	}
	if err := dao.NewTenantDAO().Create(context.Background(), dao.DB, tenant); err != nil {
		return err
	}

	userTenant := &entity.UserTenant{
		TenantID:  userID,
		UserID:    userID,
		InvitedBy: userID,
		Role:      role,
		Status:    &status,
	}

	return dao.DB.Create(userTenant).Error
}

func (s *Service) GetModelByModelName(modelName string) (*modelModule.Model, error) {
	return dao.GetModelProviderManager().GetModelByNameOrAlias(modelName), nil
}
