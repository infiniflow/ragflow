/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

/**
 * Enterprise seam for collaborator permissions and team roles.
 *
 * The constants describe the enterprise permission bit set; open source keeps
 * them so shared code can compare against `operator_permission`, but every
 * resource is owned by its tenant, so the permission helpers treat the current
 * user as owner.
 */

export enum TeamRole {
  Member = 'member',
  Department = 'department',
  Group = 'group',
}

export const TeamRoleList = [
  TeamRole.Department,
  TeamRole.Member,
  TeamRole.Group,
];

export enum Permission {
  Read = 1,
  Write = 2,
  Manage = 4,
  Owner = 8,
}

export const PermissionList = [
  Permission.Read,
  Permission.Write,
  Permission.Manage,
];

export function hasResourcePermission(permission: number, action: Permission) {
  return (permission & action) === action;
}

export function getResourcePermissionActions(permission: number) {
  if (hasResourcePermission(permission, Permission.Owner)) {
    return [Permission.Owner];
  }
  return PermissionList.filter((action) =>
    hasResourcePermission(permission, action),
  );
}

export function hasResourceOwnerPermission(
  permissions?: Record<string, number>,
) {
  return Object.values(permissions ?? {}).some((permission) =>
    hasResourcePermission(permission, Permission.Owner),
  );
}

export const LabelMap = {
  [Permission.Read]: 'read',
  [Permission.Write]: 'write',
  [Permission.Manage]: 'manage',
  [Permission.Owner]: 'owner',
};

export enum PermissionResourceType {
  KnowledgeBase = 'kb',
  LLM = 'llm',
  Search = 'search',
  Dialog = 'dialog',
  Document = 'document',
  Canvas = 'canvas',
  Memory = 'memory',
  MCP = 'mcp',
  File = 'file',
  Folder = 'folder',
  ModelInstance = 'model_instance',
}

export enum TenantRole {
  Owner = 'owner',
  Invite = 'invite',
  Normal = 'normal',
}
