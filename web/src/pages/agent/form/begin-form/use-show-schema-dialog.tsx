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

import { JSONSchema } from '@/components/jsonjoy-builder';
import { useSetModalState } from '@/hooks/common-hooks';
import { useCallback } from 'react';
import { UseFormReturn } from 'react-hook-form';

export function useShowSchemaDialog(form: UseFormReturn<any>) {
  const {
    visible: schemaDialogVisible,
    showModal: showSchemaDialog,
    hideModal: hideSchemaDialog,
  } = useSetModalState();

  const handleSchemaDialogOk = useCallback(
    (values: JSONSchema) => {
      // Sync data to canvas
      form.setValue('schema', values);
      hideSchemaDialog();
    },
    [form, hideSchemaDialog],
  );

  return {
    schemaDialogVisible,
    showSchemaDialog,
    hideSchemaDialog,
    handleSchemaDialogOk,
  };
}
