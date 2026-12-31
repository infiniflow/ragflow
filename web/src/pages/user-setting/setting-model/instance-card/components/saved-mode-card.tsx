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

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import {
  DynamicForm,
  DynamicFormRef,
  FormFieldConfig,
} from '@/components/dynamic-form';
import { Button } from '@/components/ui/button';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible';
import { Input } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { ListChevronsDownUp, ListChevronsUpDown, Trash2 } from 'lucide-react';
import {
  KeyboardEvent,
  useEffect,
  useRef,
  useState,
  type RefObject,
} from 'react';
import { useTranslation } from 'react-i18next';
import { ModelInstanceOwnerBadge } from '@/ee/components/model-instance-owner-badge';
import { DRAFT_INSTANCE_SENTINEL, SavedModeCardProps } from '../interface';
import { ModelsSection } from '../models-section';
import { useSoMarkCard } from '../use-somark-card';
import { InstanceSaveButton } from './instance-save-button';
import { SoMarkSection } from './somark-section';
import { cn } from '@/lib/utils';

/** The field for a user who may not edit the instance. */
const readOnlyField = (field: FormFieldConfig): FormFieldConfig => ({
  ...field,
  disabled: true,
  render:
    field.render &&
    ((fieldProps) => field.render?.({ ...fieldProps, disabled: true })),
});

/**
 * The saved (non-draft) variant of the provider instance card.
 *
 * Renders a Collapsible whose trigger shows a chevron toggle + the
 * instance name (double-click to rename) + delete and Save buttons, and
 * whose content holds the form fields, the verify button, and (when
 * expanded) the per-instance models section.
 *
 * The header Save button persists only this instance.
 */
export function SavedModeCard({
  formFields,
  formDefaultValues,
  formRef,
  handleDelete,
  handleSave,
  saving,
  handleInstanceModelsEdited,
  providerName,
  instanceName,
  editedInstanceName,
  onRename,
  instance,
  canManage,
  instanceDetailsLoaded,
  modelInfoRef,
  onInstanceModelsStatusChange,
  draftName,
  open,
  setOpen,
  verifyTransform,
}: SavedModeCardProps) {
  const { t } = useTranslation();
  const { t: tSetting } = useTranslate('setting');

  // Inline rename state: when true, the name turns into an editable
  // Input. The user double-clicks the name to enter rename mode,
  // commits on Enter/blur, cancels on Escape.
  const [renaming, setRenaming] = useState(false);
  const [renameValue, setRenameValue] = useState(editedInstanceName);
  const renameInputRef = useRef<HTMLInputElement>(null);

  // Sync the rename buffer when the displayed name changes externally
  // (e.g. after a successful save + refetch).
  useEffect(() => {
    setRenameValue(editedInstanceName);
  }, [editedInstanceName]);

  // Focus + select-all when entering rename mode.
  useEffect(() => {
    if (renaming) {
      const id = requestAnimationFrame(() => {
        renameInputRef.current?.focus();
        renameInputRef.current?.select();
      });
      return () => cancelAnimationFrame(id);
    }
  }, [renaming]);

  const commitRename = () => {
    setRenaming(false);
    const trimmed = renameValue.trim();
    if (trimmed && trimmed !== editedInstanceName) {
      onRename(trimmed);
    } else {
      setRenameValue(editedInstanceName);
    }
  };

  const cancelRename = () => {
    setRenaming(false);
    setRenameValue(editedInstanceName);
  };

  const handleRenameKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      commitRename();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      cancelRename();
    }
  };

  const displayName = editedInstanceName || instanceName;

  const soMark = useSoMarkCard({
    providerName,
    instanceName,
    canManage,
    formFields,
    handleSave,
  });

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="border border-border-button px-5 py-3 rounded-xl"
    >
      <CollapsibleTrigger asChild>
        <div
          className={cn('flex items-center gap-2 w-full ', open ? 'mb-5' : '')}
        >
          <div
            className="group flex items-center flex-1 min-w-0 gap-2 cursor-pointer rounded-md"
            data-testid="instance-name-row"
          >
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label={
                open ? t('setting.hideModels') : t('setting.showMoreModels')
              }
              data-testid="instance-collapse"
            >
              {open ? (
                <ListChevronsDownUp className="size-4" />
              ) : (
                <ListChevronsUpDown className="size-4" />
              )}
            </Button>
            {renaming ? (
              <Input
                ref={renameInputRef}
                value={renameValue}
                onChange={(e) => setRenameValue(e.target.value)}
                onBlur={commitRename}
                onKeyDown={handleRenameKeyDown}
                onClick={(e) => e.stopPropagation()}
                onDoubleClick={(e) => e.stopPropagation()}
                className="text-sm font-medium h-7"
                data-testid="instance-name-rename-input"
              />
            ) : (
              <div className="flex flex-1 min-w-0 items-center gap-1.5">
                <div
                  className={cn(
                    'text-sm font-medium truncate overflow-hidden min-w-0 cursor-text hover:text-text-primary',
                    open ? 'text-text-primary' : 'text-text-secondary',
                  )}
                  onDoubleClick={(e) => {
                    e.stopPropagation();
                    // startRename();
                  }}
                  title={tSetting('editInstanceName')}
                  data-testid="instance-name-static"
                >
                  {draftName || displayName}
                </div>
                <ModelInstanceOwnerBadge
                  isOwner={instance.is_owner}
                  userId={instance.user_id}
                  nickname={instance.nickname}
                />
              </div>
            )}
          </div>
          <div className="flex items-center gap-2 shrink-0">
            {canManage && (
              <ConfirmDeleteDialog onOk={handleDelete}>
                <Button
                  variant="delete"
                  size="icon-sm"
                  aria-label={tSetting('deleteInstance')}
                  data-testid="instance-delete"
                  onClick={(e: React.MouseEvent) => e.stopPropagation()}
                >
                  <Trash2 className="size-4" />
                </Button>
              </ConfirmDeleteDialog>
            )}
            {canManage && (
              <InstanceSaveButton onSave={soMark.onSave} saving={saving} />
            )}
          </div>
        </div>
      </CollapsibleTrigger>
      <CollapsibleContent forceMount className="data-[state=closed]:hidden">
        <div className="pb-4 flex flex-col gap-4">
          <SoMarkSection
            card={soMark}
            providerName={providerName}
            instanceName={instanceName}
            formRef={formRef}
          />

          <DynamicForm.Root
            key={`${providerName}-${instanceName}-false`}
            ref={formRef as RefObject<DynamicFormRef>}
            fields={canManage ? soMark.fields : formFields.map(readOnlyField)}
            onSubmit={() => undefined}
            defaultValues={formDefaultValues}
            labelClassName="font-normal"
            resetOptions={{ keepDirtyValues: true, keepErrors: true }}
          />

          {/* {providerName !== LLMFactory.OpenAiAPICompatible && (
            <div className="pt-3">
              <VerifyButton
                onVerify={handleVerify}
                isAbsolute={false}
                formRef={formRef}
              />
            </div>
          )} */}

          {open && (
            <div className="pt-3">
              <ModelsSection
                providerName={providerName}
                instanceName={instanceName || DRAFT_INSTANCE_SENTINEL}
                instance={instance}
                hideActions={!canManage}
                hideIfEmpty={false}
                instanceDetailsLoaded={instanceDetailsLoaded}
                getFormValues={() => formRef.current?.getValues?.() ?? {}}
                verifyTransform={verifyTransform}
                onInstanceModelsChange={(info) => {
                  modelInfoRef.current = info;
                }}
                onInstanceModelsEdited={handleInstanceModelsEdited}
                onInstanceModelsStatusChange={onInstanceModelsStatusChange}
              />
            </div>
          )}
        </div>
      </CollapsibleContent>
    </Collapsible>
  );
}

/*
 * Upstream (oss/main) edit note — enterprise fork.
 * The saved instance header now renders `ModelInstanceOwnerBadge` next to the
 * instance name so shared instances show their owner. There is no overlay seam
 * for the header content; preserve this when merging from upstream.
 *
 * Card container also uses a transparent fill + hairline border
 * (`border border-border-button` instead of `bg-bg-card`) to match the design
 * spec. Preserve this when merging upstream.
 */
