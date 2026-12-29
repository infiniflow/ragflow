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
import { DynamicForm, DynamicFormRef } from '@/components/dynamic-form';
import { DialogProps } from '@radix-ui/react-dialog';
import { memo, useCallback, useRef } from 'react';
import { useTranslation } from 'react-i18next';

export const ReparseDialog = memo(
  ({
    handleOperationIconClick,
    visible = true,
    hideModal,
    loading = false,
  }: DialogProps & {
    handleOperationIconClick: (options?: {
      delete: boolean;
      apply_kb: boolean;
    }) => void;
    visible: boolean;
    hideModal: () => void;
    loading?: boolean;
  }) => {
    const { t } = useTranslation();

    // Existing chunks are always dropped on re-ingest, so the dialog only
    // needs a plain confirmation with no checkboxes. Seed delete: true so the
    // click payload keeps the drop behavior.
    const defaultValues = {
      delete: true,
      apply_kb: false,
    };

    const formCallbackRef = useRef<DynamicFormRef>(null);

    const handleCancel = useCallback(() => {
      if (loading) {
        return;
      }
      hideModal?.();
      formCallbackRef?.current?.reset();
    }, [formCallbackRef, hideModal, loading]);

    const handleSave = useCallback(async () => {
      if (loading) {
        return;
      }
      const instance = formCallbackRef?.current;
      if (!instance) {
        console.error('Form instance is null');
        return;
      }

      const check = await instance.trigger();
      if (check) {
        instance.submit();
        const formValues = instance.getValues();
        handleOperationIconClick({
          delete: formValues.delete,
          apply_kb: formValues.apply_kb,
        });
      }
    }, [formCallbackRef, handleOperationIconClick, loading]);

    return (
      <ConfirmDeleteDialog
        title={t(`knowledgeDetails.parseFile`)}
        onOk={handleSave}
        onCancel={handleCancel}
        open={visible}
        confirmLoading={loading}
        okButtonText={t('common.confirm')}
        content={{
          title: t(`knowledgeDetails.clearChunksReparseTip`),
          node: (
            <div>
              <DynamicForm.Root
                onSubmit={(data) => {
                  console.log('submit', data);
                }}
                ref={formCallbackRef}
                fields={[]}
                defaultValues={defaultValues}
              ></DynamicForm.Root>
            </div>
          ),
        }}
      ></ConfirmDeleteDialog>
    );
  },
);

ReparseDialog.displayName = 'ReparseDialog';
