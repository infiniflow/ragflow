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

import { IDocumentInfo } from '@/interfaces/database/document';

export type DocumentActionCellOverrides = {
  actionClassName?: string;
};

export type DocumentDrawingActionProps = {
  record: IDocumentInfo;
};

export type DocumentPrivilegeActionProps = {
  record: IDocumentInfo;
  disabled: boolean;
};

const overrides: DocumentActionCellOverrides = {};

/**
 * Enterprise seams for the document row actions. Open source keeps the upstream
 * hover-only controls and exposes no drawing or permission entry.
 */
export function useDocumentActionCellOverrides(): DocumentActionCellOverrides {
  return overrides;
}

export function DocumentDrawingAction(_props: DocumentDrawingActionProps) {
  void _props;
  return null;
}

export function DocumentPrivilegeAction(_props: DocumentPrivilegeActionProps) {
  void _props;
  return null;
}
