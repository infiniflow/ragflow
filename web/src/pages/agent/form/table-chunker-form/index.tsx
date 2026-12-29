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

import { ChunkerImageOptions } from '@/components/chunker-image-options';
import { extendChunkerImageSchema } from '@/components/chunker-image-schema';
import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Form } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { zodResolver } from '@hookform/resolvers/zod';
import type { TFunction } from 'i18next';
import { KeyboardEventHandler, memo, useCallback, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { initialTableChunkerValues } from '../../constant/pipeline';
import { useFormChangeCallback } from '../../hooks/use-form-change-callback';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';

const outputList = buildOutputList(initialTableChunkerValues.outputs);
const BlockedPositiveIntegerKeys = ['.', ',', 'e', 'E', '+', '-'];
const MaxRowsPerChunk = 100;

export function buildTableChunkerFormSchema(t: TFunction) {
  const message = t('flow.tableRowsPerChunkRangeMessage', {
    min: 1,
    max: MaxRowsPerChunk,
  });
  return extendChunkerImageSchema(
    z.object({
      rows_per_chunk: z
        .number({ invalid_type_error: message, required_error: message })
        .int(message)
        .min(1, message)
        .max(MaxRowsPerChunk, message),
      include_header: z.boolean().optional(),
    }),
  );
}

export type TableChunkerFormSchemaType = z.infer<
  ReturnType<typeof buildTableChunkerFormSchema>
>;

const TableChunkerForm = ({
  node,
  onValuesChange,
  hideOutputs,
  externalErrors,
}: INextOperatorForm) => {
  const { t } = useTranslation();
  const formSchema = useMemo(() => buildTableChunkerFormSchema(t), [t]);
  const defaultValues = useFormValues(initialTableChunkerValues, node);
  const formDefaultValues = {
    ...initialTableChunkerValues,
    ...defaultValues,
    rows_per_chunk:
      defaultValues?.rows_per_chunk ?? initialTableChunkerValues.rows_per_chunk,
    include_header:
      defaultValues?.include_header ?? initialTableChunkerValues.include_header,
  };

  const form = useForm<TableChunkerFormSchemaType>({
    defaultValues: formDefaultValues,
    resolver: zodResolver(formSchema),
    mode: 'onChange',
  });

  useSyncExternalFormErrors(form, externalErrors);
  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, onValuesChange);

  const handleKeyDown: KeyboardEventHandler<HTMLInputElement> = useCallback(
    (e) => {
      if (BlockedPositiveIntegerKeys.includes(e.key)) {
        e.preventDefault();
      }
    },
    [],
  );

  const includeHeaderLabel = t('flow.tableChunkerIncludeHeader');

  return (
    <Form {...form}>
      <FormWrapper>
        <RAGFlowFormItem
          name="rows_per_chunk"
          label={t('flow.tableRowsPerChunk')}
          tooltip={t('flow.tableRowsPerChunkTip')}
          horizontal={Boolean(hideOutputs)}
        >
          <Input
            type="number"
            min={1}
            max={MaxRowsPerChunk}
            step={1}
            onKeyDown={handleKeyDown}
            rootClassName="w-36"
            suffix={
              <span className="pr-3 text-xs text-text-secondary select-none">
                {t('flow.tableRowsPerChunkUnit')}
              </span>
            }
          />
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="include_header"
          label={includeHeaderLabel}
          tooltip={t('flow.tableChunkerIncludeHeaderDescription')}
          horizontal
          labelClassName="w-full"
          valueClassName="w-8"
        >
          {(field) => (
            <Switch
              aria-label={includeHeaderLabel}
              checked={field.value !== false}
              onCheckedChange={field.onChange}
            />
          )}
        </RAGFlowFormItem>
        <ChunkerImageOptions />
      </FormWrapper>
      {!hideOutputs && (
        <div className="p-5">
          <Output list={outputList} />
        </div>
      )}
    </Form>
  );
};

export default memo(TableChunkerForm);
