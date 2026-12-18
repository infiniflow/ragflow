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

import { useSetModalState } from '@/hooks/common-hooks';
import { useSetSelectedRecord } from '@/hooks/logic-hooks';
import { useCallback, useMemo, useState } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import { INextOperatorForm } from '../../interface';
import { FormSchemaType, VariableFormSchemaType } from './schema';

export const useEditVariableRecord = ({
  form,
}: INextOperatorForm & { form: UseFormReturn<FormSchemaType> }) => {
  const { setRecord, currentRecord } =
    useSetSelectedRecord<VariableFormSchemaType>();

  const { visible, hideModal, showModal } = useSetModalState();
  const [index, setIndex] = useState(-1);
  const variables = useWatch({
    control: form.control,
    name: 'variables',
  });

  const otherThanCurrentQuery = useMemo(() => {
    return variables.filter((_, idx) => idx !== index);
  }, [index, variables]);

  const handleEditRecord = useCallback(
    (record: VariableFormSchemaType) => {
      const variables = form?.getValues('variables') || [];

      const nextVaribales = [...variables];
      if (index > -1) {
        nextVaribales.splice(index, 1, record);
      } else {
        nextVaribales.push(record);
      }

      form.setValue('variables', nextVaribales);

      hideModal();
    },
    [form, hideModal, index],
  );

  const handleShowModal = useCallback(
    (idx?: number, record?: VariableFormSchemaType) => {
      setIndex(idx ?? -1);
      setRecord(record ?? ({} as VariableFormSchemaType));
      showModal();
    },
    [setRecord, showModal],
  );

  const handleDeleteRecord = useCallback(
    (idx: number) => {
      const variables = form?.getValues('variables') || [];
      const nextVariables = variables.filter((_, index) => index !== idx);

      form.setValue('variables', nextVariables);
    },
    [form],
  );

  return {
    ok: handleEditRecord,
    currentRecord,
    setRecord,
    visible,
    hideModal,
    showModal: handleShowModal,
    otherThanCurrentQuery,
    handleDeleteRecord,
  };
};
