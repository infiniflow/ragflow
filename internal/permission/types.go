//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package permission provides shared permission contracts and edition policies.
package permission

import (
	"context"
	"errors"
)

type userIDContextKey struct{}
type tenantIDContextKey struct{}
type publicExecutionContextKey struct{}

// WithPublicExecution marks delegated or public execution independently of identity.
func WithPublicExecution(ctx context.Context) context.Context {
	return context.WithValue(ctx, publicExecutionContextKey{}, true)
}

// IsPublicExecution reports whether the caller represents an external consumer.
func IsPublicExecution(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	public, _ := ctx.Value(publicExecutionContextKey{}).(bool)
	return public
}

var (
	ErrUnauthenticated    = errors.New("permission: user is required")
	ErrIdentityMismatch   = errors.New("permission: identity does not match request context")
	ErrResourceNotFound   = errors.New("permission: resource not found")
	ErrMembershipNotFound = errors.New("permission: active tenant membership not found")
	ErrPermissionDenied   = errors.New("permission: access denied")
	ErrInvalidPermission  = errors.New("permission: invalid permission request")
	ErrSourceUnavailable  = errors.New("permission: source is not configured")
)

// WithIdentity attaches the authenticated user and active Tenant to a request
// context as separate values.
func WithIdentity(ctx context.Context, userID, tenantID string) context.Context {
	ctx = context.WithValue(ctx, userIDContextKey{}, userID)
	return context.WithValue(ctx, tenantIDContextKey{}, tenantID)
}

// WithTenantID sets the operation Tenant when ctx has no active Tenant. It
// preserves an authenticated Tenant so resource scope cannot switch tenants.
func WithTenantID(ctx context.Context, tenantID string) context.Context {
	if TenantIDFromContext(ctx) != "" {
		return ctx
	}
	return context.WithValue(ctx, tenantIDContextKey{}, tenantID)
}

// UserIDFromContext returns the authenticated user ID attached to ctx.
func UserIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	userID, _ := ctx.Value(userIDContextKey{}).(string)
	return userID
}

// TenantIDFromContext returns the active Tenant or operation scope attached to ctx.
func TenantIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	tenantID, _ := ctx.Value(tenantIDContextKey{}).(string)
	return tenantID
}

// ResourceKind identifies a resource family without coupling this package to business entities.
type ResourceKind string

const (
	ResourceKindDataset       ResourceKind = "dataset"
	ResourceKindDocument      ResourceKind = "document"
	ResourceKindCanvas        ResourceKind = "canvas"
	ResourceKindAgentSession  ResourceKind = "agent_session"
	ResourceKindMemory        ResourceKind = "memory"
	ResourceKindFile          ResourceKind = "file"
	ResourceKindFolder        ResourceKind = "folder"
	ResourceKindSearchApp     ResourceKind = "search_app"
	ResourceKindChat          ResourceKind = "chat"
	ResourceKindChatSession   ResourceKind = "chat_session"
	ResourceKindChatChannel   ResourceKind = "chat_channel"
	ResourceKindConnector     ResourceKind = "connector"
	ResourceKindSyncTask      ResourceKind = "sync_task"
	ResourceKindModelProvider ResourceKind = "model_provider"
	ResourceKindModelInstance ResourceKind = "model_instance"
	ResourceKindModel         ResourceKind = "model"
	ResourceKindMCPServer     ResourceKind = "mcp_server"
	ResourceKindSkillSpace    ResourceKind = "skill_space"
)

// ResourceRef identifies a persisted resource.
type ResourceRef struct {
	Kind ResourceKind
	ID   string
}

// Feature identifies a feature whose availability is edition-dependent.
type Feature string

const FeatureDataset Feature = "dataset"

// Action identifies a feature-level action.
type Action string

const (
	ActionEnable Action = "enable"
	ActionRead   Action = "read"
	ActionWrite  Action = "write"
	ActionShare  Action = "share"
)

// Operation identifies an operation on a concrete resource.
type Operation string

// Resource permission masks describe direct resource grants independently of
// feature-role limits. The permission UI uses the same bit layout as the
// resource grant table.
const (
	ResourcePermissionRead int32 = 1 << iota
	ResourcePermissionWrite
	ResourcePermissionManage
	ResourcePermissionOwner
)

const (
	OperationRead          Operation = "read"
	OperationCreate        Operation = "create"
	OperationUpdate        Operation = "update"
	OperationDelete        Operation = "delete"
	OperationDeleteContent Operation = "delete_content"
	OperationShare         Operation = "share"
	OperationRun           Operation = "run"
	OperationUse           Operation = "use"
)

// TenantRequirement describes the tenant role required by a check.
type TenantRequirement string

const (
	TenantMember       TenantRequirement = "member"
	TenantNormalMember TenantRequirement = "normal_member"
	TenantAdmin        TenantRequirement = "admin"
	TenantOwner        TenantRequirement = "owner"
)

// TenantRole is the normalized role in a user-tenant membership.
type TenantRole string

const (
	RoleOwner  TenantRole = "owner"
	RoleAdmin  TenantRole = "admin"
	RoleNormal TenantRole = "normal"
)

// Membership is the normalized active membership fact returned by Source.
type Membership struct {
	ID       string
	UserID   string
	TenantID string
	Role     TenantRole
	Active   bool
}

// Visibility describes how a resource is exposed in the community edition.
type Visibility string

const (
	VisibilityPrivate Visibility = "private"
	VisibilityTenant  Visibility = "tenant"
	VisibilityShared  Visibility = "shared"
)

// Resource contains normalized authorization and attribution facts loaded from
// the persisted business resource. TenantID, CreatedBy, and OwnerUserID are
// independent facts: the resource tenant, creator, and permission owner need
// not be the same identity.
type Resource struct {
	rootFolder        bool
	integrationItem   string
	aclID             string // Optional resource ID used to look up grants.
	Ref               ResourceRef
	TenantID          string
	CreatedBy         string
	OwnerUserID       string
	Visibility        Visibility
	TenantRequirement TenantRequirement
	OwnerOperations   []Operation
	// TenantOperations overrides OwnerOperations for tenant members when set.
	TenantOperations []Operation
	// CreatorOperations grants extra operations to CreatedBy after tenant access is verified.
	CreatorOperations   []Operation
	SharedWithUserIDs   []string
	SharedWithTenantIDs []string
	Active              bool
}

// AccessSource identifies the rule that granted access.
type AccessSource string

const (
	AccessSourceOwner   AccessSource = "owner"
	AccessSourceTenant  AccessSource = "tenant"
	AccessSourceCreator AccessSource = "creator"
	AccessSourceShared  AccessSource = "shared"
)

// Access describes the operations a subject can perform on a resource.
type Access struct {
	Resource       ResourceRef
	TenantID       string
	Source         AccessSource
	PermissionMask int32
	Operations     []Operation
}

func (a Access) Allows(operation Operation) bool {
	for _, allowed := range a.Operations {
		if allowed == operation {
			return true
		}
	}
	return false
}

// ScopeMode distinguishes an empty scope from an explicit resource-ID scope.
type ScopeMode string

const (
	ScopeNone ScopeMode = "none"
	ScopeIDs  ScopeMode = "ids"
)

// Scope is a permission-filtered candidate set for list and retrieval queries.
type Scope struct {
	Mode        ScopeMode
	TenantID    string
	Kind        ResourceKind
	Parent      ResourceRef
	Operation   Operation
	ResourceIDs []string
}

// ScopeQuery describes the candidate resource set and optional execution entry.
type ScopeQuery struct {
	// TenantID optionally selects a tenant boundary for the query. It does not
	// change the authenticated identity carried by the context.
	TenantID string
	// OwnerUserID optionally intersects visibility with the resource owner's
	// permissions. Policies may ignore it when owner-aware sharing is unsupported.
	OwnerUserID      string
	Kind             ResourceKind
	Parent           ResourceRef
	Operation        Operation
	Entry            *ResourceRef
	EntryOp          Operation
	PermissionFilter int32
}

// Source loads normalized permission facts. GetResources must return the
// requested resources with their tenant, creator, permission owner, active
// state, visibility, operation sets, and share recipients. ListResourceRefs
// returns all candidate IDs within the query boundary, including candidates
// that policy will reject; Checker authorizes them before returning a scope.
type Source interface {
	GetMembership(ctx context.Context, userID, tenantID string) (*Membership, error)
	GetResources(ctx context.Context, refs []ResourceRef) ([]Resource, error)
	ListResourceRefs(ctx context.Context, kind ResourceKind, parent ResourceRef) ([]ResourceRef, error)
}

type policy interface {
	CheckFeature(context.Context, Feature, Action) error
	CheckTenant(context.Context, string, TenantRequirement) error
	CheckResource(context.Context, ResourceRef, Operation) error
	CheckResourcePermission(context.Context, ResourceRef, int32) error
	CheckDependencies(context.Context, ResourceRef, []ResourceRef, Operation, Operation) error
	checkDependencies(context.Context, ResourceRef, []ResourceRef, Operation, Operation, bool) ([]ResourceRef, error)
	ResolveAccess(context.Context, ResourceRef) (Access, error)
	Scope(context.Context, ScopeQuery) (Scope, error)
	FilterResources(context.Context, []ResourceRef, Operation) ([]ResourceRef, error)
}

type queryScopePolicy interface {
	QueryScope(context.Context, ScopeQuery) (QueryScope, bool, error)
}

type accessResolverPolicy interface {
	ResolveAccesses(context.Context, []ResourceRef) (map[ResourceRef]Access, error)
}

type resourceOwnerGranter interface {
	GrantResourceOwner(context.Context, ResourceRef) error
}

// documentManagementPolicy reports which of a set of documents the caller
// cannot manage. Grants are stored per document and never cascade from the
// dataset: a document with no grant row is invisible to the caller, not
// inherited, so it counts as unmanaged here.
type documentManagementPolicy interface {
	UnmanageableDocuments(context.Context, []string) ([]string, error)
}

// Checker exposes edition-independent permission methods.
type Checker struct {
	policy policy
}

// newChecker creates a checker backed by normalized membership and resource facts.
func newChecker(source Source) *Checker {
	if source == nil {
		return &Checker{}
	}
	return &Checker{policy: newPolicy(source)}
}

// GrantResourceOwner assigns the creator's owner grant for policies that use
// explicit resource permissions. Policies without grant rows keep their own
// ownership model.
func (c *Checker) GrantResourceOwner(ctx context.Context, resource ResourceRef) error {
	if c == nil || c.policy == nil {
		return ErrSourceUnavailable
	}
	granter, ok := c.policy.(resourceOwnerGranter)
	if !ok {
		return nil
	}
	return granter.GrantResourceOwner(ctx, resource)
}

// CheckFeature checks feature access for the authenticated identity in ctx.
func (c *Checker) CheckFeature(ctx context.Context, feature Feature, action Action) error {
	if c == nil || c.policy == nil {
		return ErrSourceUnavailable
	}
	return c.policy.CheckFeature(ctx, feature, action)
}

// CheckTenant checks the authenticated user's membership and role in tenantID.
func (c *Checker) CheckTenant(ctx context.Context, tenantID string, requirement TenantRequirement) error {
	if c == nil || c.policy == nil {
		return ErrSourceUnavailable
	}
	return c.policy.CheckTenant(ctx, tenantID, requirement)
}

// CheckResource checks a direct operation on a resource for the identity in ctx.
func (c *Checker) CheckResource(ctx context.Context, resource ResourceRef, operation Operation) error {
	if c == nil || c.policy == nil {
		return ErrSourceUnavailable
	}
	return c.policy.CheckResource(ctx, resource, operation)
}

// CheckResourcePermission checks the resource grant independently of feature-role actions.
// A resource owner grant satisfies every requested level; otherwise the levels are
// hierarchical, so write implies read and manage implies write and read.
func (c *Checker) CheckResourcePermission(ctx context.Context, resource ResourceRef, required int32) error {
	if c == nil || c.policy == nil {
		return ErrSourceUnavailable
	}
	return c.policy.CheckResourcePermission(ctx, resource, required)
}

// UnmanageableDocuments returns, out of documentIDs, the documents the
// authenticated identity cannot manage: no grant row, or a row below manage. The
// caller names the set it is about to act on, so the answer follows the action
// rather than the dataset's whole document set. Policies without per-document
// grants report none, because a dataset grant is the whole story there.
func (c *Checker) UnmanageableDocuments(ctx context.Context, documentIDs []string) ([]string, error) {
	if c == nil || c.policy == nil {
		return nil, ErrSourceUnavailable
	}
	manager, ok := c.policy.(documentManagementPolicy)
	if !ok {
		return nil, nil
	}
	return manager.UnmanageableDocuments(ctx, documentIDs)
}

// CheckDependencies checks entry access and both the caller's and the entry
// owner's access to every dependency. A failed dependency check includes
// the dependency reference in the returned error.
func (c *Checker) CheckDependencies(ctx context.Context, entry ResourceRef, dependencies []ResourceRef, entryOperation, dependencyOperation Operation) error {
	if c == nil || c.policy == nil {
		return ErrSourceUnavailable
	}
	return c.policy.CheckDependencies(ctx, entry, dependencies, entryOperation, dependencyOperation)
}

// FilterDependencies returns the requested dependencies that both the caller
// and the owner of the authorized entry can access.
func (c *Checker) FilterDependencies(ctx context.Context, entry ResourceRef, dependencies []ResourceRef, entryOperation, dependencyOperation Operation) ([]ResourceRef, error) {
	if c == nil || c.policy == nil {
		return nil, ErrSourceUnavailable
	}
	return c.policy.checkDependencies(ctx, entry, dependencies, entryOperation, dependencyOperation, true)
}

// ResolveAccess resolves the effective access for the authenticated identity in ctx.
func (c *Checker) ResolveAccess(ctx context.Context, resource ResourceRef) (Access, error) {
	if c == nil || c.policy == nil {
		return Access{}, ErrSourceUnavailable
	}
	return c.policy.ResolveAccess(ctx, resource)
}

// Scope returns the explicitly authorized IDs for a resource query.
func (c *Checker) Scope(ctx context.Context, query ScopeQuery) (Scope, error) {
	if c == nil || c.policy == nil {
		return Scope{}, ErrSourceUnavailable
	}
	return c.policy.Scope(ctx, query)
}

// QueryScope returns a database-applied authorization predicate for a resource
// query. Policies may compile the authorization rules into SQL. When they do
// not, the checker falls back to the existing authorized-ID scope and applies
// those IDs as an IN predicate.
func (c *Checker) QueryScope(ctx context.Context, query ScopeQuery) (QueryScope, error) {
	if c == nil || c.policy == nil {
		return QueryScope{}, ErrSourceUnavailable
	}
	if queryPolicy, ok := c.policy.(queryScopePolicy); ok {
		queryScope, supported, err := queryPolicy.QueryScope(ctx, query)
		if err != nil {
			return QueryScope{}, err
		}
		if supported {
			return queryScope, nil
		}
	}

	scope, err := c.policy.Scope(ctx, query)
	if err != nil {
		return QueryScope{}, err
	}
	return queryScopeForIDs(query.Kind, scope.ResourceIDs), nil
}

// FilterResources returns only candidate resources that allow operation.
func (c *Checker) FilterResources(ctx context.Context, resources []ResourceRef, operation Operation) ([]ResourceRef, error) {
	if c == nil || c.policy == nil {
		return nil, ErrSourceUnavailable
	}
	return c.policy.FilterResources(ctx, resources, operation)
}

// ResolveAccesses resolves effective access for a batch of resources.
// Database-backed policies can load resource facts once for the whole batch.
func (c *Checker) ResolveAccesses(ctx context.Context, resources []ResourceRef) (map[ResourceRef]Access, error) {
	if c == nil || c.policy == nil {
		return nil, ErrSourceUnavailable
	}
	if batchPolicy, ok := c.policy.(accessResolverPolicy); ok {
		return batchPolicy.ResolveAccesses(ctx, resources)
	}

	accesses := make(map[ResourceRef]Access, len(resources))
	for _, resource := range uniqueRefs(resources) {
		access, err := c.policy.ResolveAccess(ctx, resource)
		if err != nil {
			if errorsIsPermissionDenial(err) || errors.Is(err, ErrResourceNotFound) {
				continue
			}
			return nil, err
		}
		accesses[resource] = access
	}
	return accesses, nil
}
