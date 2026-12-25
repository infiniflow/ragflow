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
 * Enterprise seam for resource-level permission checks.
 *
 * The enterprise build replaces this file with collaborator-aware checks based
 * on `operator_permission`. Open source has no collaborator permissions: every
 * resource belongs to its tenant and every user who can see it can edit and
 * delete it.
 */

export function hasReadPermission(operatorPermission: number) {
  void operatorPermission;
  return true;
}

export function hasPreviewPermission(operatorPermission: number) {
  void operatorPermission;
  return false;
}

export function hasEditPermission(operatorPermission: number) {
  void operatorPermission;
  return true;
}

export function hasManagementPermission(operatorPermission: number) {
  void operatorPermission;
  return true;
}

export function hasOwnerPermission(operatorPermission: number) {
  void operatorPermission;
  return true;
}

export function showEditButton(operatorPermission: number) {
  void operatorPermission;
  return true;
}

export function disableEditButton(operatorPermission: number) {
  void operatorPermission;
  return false;
}

export function hasManagePermissionPermission(operatorPermission: number) {
  void operatorPermission;
  return true;
}

export function hasDocumentManagementPermission(
  operatorPermission: number,
  datasetPermission: boolean,
) {
  void operatorPermission;
  return datasetPermission;
}
