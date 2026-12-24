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

'use client';

import { Form } from '@/components/ui/form';
import { Modal } from '@/components/ui/modal/modal';
import { UseFormReturn } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { CreateDirectoryFormValues } from '../interface';
import { CreateDirectoryFormFields } from './create-directory-form';

export interface CreateDirectoryDialogProps {
  open: boolean;
  loading: boolean;
  form: UseFormReturn<CreateDirectoryFormValues>;
  onOk: (values: CreateDirectoryFormValues) => void;
  onCancel: () => void;
}

export function CreateDirectoryDialog({
  open,
  loading,
  form,
  onOk,
  onCancel,
}: CreateDirectoryDialogProps) {
  const { t } = useTranslation();

  const handleOk = () => {
    form.handleSubmit(onOk)();
  };

  const handleOpenChange = (val: boolean) => {
    if (!val) {
      onCancel();
    }
  };

  return (
    <Modal
      open={open}
      onOpenChange={handleOpenChange}
      title={t('knowledgeCompilation.createDirectoryFolder')}
      onOk={handleOk}
      onCancel={onCancel}
      confirmLoading={loading}
    >
      <Form {...form}>
        <CreateDirectoryFormFields />
      </Form>
    </Modal>
  );
}
