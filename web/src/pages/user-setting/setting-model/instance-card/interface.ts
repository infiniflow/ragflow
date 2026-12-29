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

import { DynamicFormRef, FormFieldConfig } from '@/components/dynamic-form';
import { IProviderInstance } from '@/interfaces/database/llm';
import { IModelInfo } from '@/interfaces/request/llm';
import { hasResourcePermission, Permission } from '@/ee/constants/team';
import { RefObject } from 'react';

export function canManageProviderInstance(instance: IProviderInstance) {
  if (instance.is_owner !== false) return true;
  const permission = instance.operator_permission ?? 0;
  return (
    hasResourcePermission(permission, Permission.Write) ||
    hasResourcePermission(permission, Permission.Manage) ||
    hasResourcePermission(permission, Permission.Owner)
  );
}

/**
 * Provider-specific transform that maps form values onto the verify
 * payload's `api_key` / `base_url` / `region`. Shared by the saved and
 * draft mode cards so per-model verify can forward structured
 * credentials (e.g. PaddleOCR's nested config) the backend expects.
 */
export type VerifyTransform = (values: Record<string, any>) => {
  apiKey: string | object | Record<string, any>;
  baseUrl?: string;
  region?: string;
  modelInfo?: IModelInfo[];
};

/**
 * Imperative API exposed by each instance card (generic, Bedrock,
 * SoMark) for tests and embedders that need to validate a card or
 * inspect its save payload without clicking the header Save button.
 *
 * The card owns its form state, dirty tracking, and save request; the
 * header Save button persists only its own instance.
 */
export interface ProviderInstanceCardRef {
  /**
   * Trigger form validation (and the draft-name check for drafts).
   * Returns true if the card is valid and ready to save. Errors are
   * surfaced in the form UI as a side effect of `trigger()`.
   */
  validate: () => Promise<boolean>;
  /**
   * Build the save payload for this card, or return `null` when there
   * is nothing to persist.
   *
   * - Drafts: always returns a payload (provided the instance name is
   *   non-empty), since a draft is by definition unsaved.
   * - Saved cards: returns a payload only when the current form values
   *   differ from the last-synced baseline; otherwise `null` so the
   *   parent can skip the redundant API call.
   */
  getSavePayload: () => InstanceSavePayload | null;
  /**
   * Update the card's dirty-tracking baseline to the current form
   * values. Called by the parent after a successful save so the next
   * `getSavePayload()` call short-circuits as a no-op.
   */
  markSaved: () => void;
}

/** Payload returned by {@link ProviderInstanceCardRef.getSavePayload}. */
export interface InstanceSavePayload {
  /** Ready-to-send body for the save API. Shape depends on `apiKind`. */
  payload: Record<string, any>;
  /** Instance name to save under. For drafts this is the typed-in name. */
  instanceName: string;
  /** True for a new (unsaved) instance, false for an existing one. */
  isDraft: boolean;
  /**
   * Which save endpoint the card dispatches to:
   *  - `'add'`: call `addProviderInstance` for drafts.
   *  - `'update'`: call `updateProviderInstance` for saved cards.
   */
  apiKind: 'add' | 'update';
}

/** Public props for {@link ProviderInstanceCard}. */
export interface ProviderInstanceCardProps {
  providerName: string;
  /**
   * The instance to render. When `isDraft` is true, this is a placeholder
   * used to render the "new instance" inline form; the actual save call
   * will use the values typed in the form fields.
   */
  instance: IProviderInstance;
  /**
   * True when this card represents a freshly-added (unsaved) instance.
   * Renders the instance-name input section and treats all fields as
   * editable. The card's own Save button persists it.
   */
  isDraft?: boolean;
  /**
   * Called when the user deletes a draft instance.
   * For drafts this is equivalent to onCancel; for saved instances
   * the component calls useDeleteProviderInstance internally.
   */
  onDelete?: () => void;
  /** Called after the card's Save button persists this instance. */
  onSaved?: (payload: InstanceSavePayload) => void;
  /**
   * When true, this card starts expanded and its instance details
   * are fetched on mount. Default `false` so additional cards stay
   * collapsed until the user opens them — at which point details
   * are fetched on demand.
   */
  defaultOpen?: boolean;
}

/**
 * Provider-specific credential fields that the backend expects bundled
 * *inside* `api_key` as an object rather than as top-level keys:
 *   api_key: { api_key?, ...providerCredentials }
 * - MiniMax        → group_id
 * - Azure OpenAI   → api_version
 * - OpenRouter     → provider_order
 * - Bedrock        → auth_mode / AWS credentials / region
 * When none of these are present the api_key stays a bare string.
 */
export const API_KEY_NESTED_FIELDS = [
  'group_id',
  'api_version',
  'provider_order',
  'auth_mode',
  'bedrock_ak',
  'bedrock_sk',
  'aws_role_arn',
  'bedrock_api_key',
  'bedrock_region',
] as const;

export type ApiKeyNestedField = (typeof API_KEY_NESTED_FIELDS)[number];

/** Sentinel instance name used by draft (unsaved) provider cards. */
export const DRAFT_INSTANCE_SENTINEL = '__draft__';

// ---------------------------------------------------------------------------
// Sub-component props
// ---------------------------------------------------------------------------

/** Props for the saved-mode (collapsible) card body. */
export interface SavedModeCardProps {
  formFields: FormFieldConfig[];
  formDefaultValues: Record<string, any>;
  formRef: RefObject<DynamicFormRef>;
  handleVerify: (params: any) => Promise<{ isValid: boolean; logs: string }>;
  handleDelete: () => Promise<void>;
  /** Persist this card's instance (header Save button); whether it was saved. */
  handleSave: () => Promise<boolean>;
  /** True while the save request is in flight. */
  saving: boolean;
  handleInstanceModelsEdited: () => void;
  providerName: string;
  /** Persisted instance name (from the backend). */
  instanceName: string;
  /**
   * The instance name currently displayed (may differ from `instanceName`
   * when the user has renamed via double-click). Falls back to
   * `instanceName` when not set.
   */
  editedInstanceName: string;
  /** Commit a rename: updates the card's edited-name state. */
  onRename: (name: string) => void;
  instance: IProviderInstance;
  canManage: boolean;
  instanceDetailsLoaded: boolean;
  modelInfoRef: React.MutableRefObject<IModelInfo[]>;
  onInstanceModelsStatusChange: (ready: boolean) => void;
  draftName: string;
  open: boolean;
  setOpen: (open: boolean) => void;
  /** Provider-specific transform forwarded to ModelsSection for per-model verify. */
  verifyTransform?: VerifyTransform;
}

/** Props for the draft-mode card (instance name + form fields). */
export interface DraftModeCardProps {
  formFields: FormFieldConfig[];
  formDefaultValues: Record<string, any>;
  formRef: RefObject<DynamicFormRef>;
  handleVerify: (params: any) => Promise<{ isValid: boolean; logs: string }>;
  handleDelete: () => Promise<void>;
  /** Persist this card's instance (header Save button); whether it was saved. */
  handleSave: () => Promise<boolean>;
  /** True while the save request is in flight. */
  saving: boolean;
  handleInstanceModelsEdited: () => void;
  providerName: string;
  instanceName: string;
  instance: IProviderInstance;
  modelInfoRef: React.MutableRefObject<IModelInfo[]>;
  draftName: string;
  setDraftName: (name: string) => void;
  draftNameError: string;
  /** Provider-specific transform forwarded to ModelsSection for per-model verify. */
  verifyTransform?: VerifyTransform;
}
