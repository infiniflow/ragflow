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

import { DelimiterInput } from '@/components/delimiter-form-field';
import { DelimiterListPreview } from '@/components/delimiter-preview';
import { FormFieldType, RenderField } from '@/components/dynamic-form';
import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { SliderInputFormField } from '@/components/slider-input-form-field';
import { BlockButton, Button } from '@/components/ui/button';
import { Form } from '@/components/ui/form';
import { Switch } from '@/components/ui/switch';
import { FormTooltip } from '@/components/ui/tooltip';
import { zodResolver } from '@hookform/resolvers/zod';
import { Info, Trash2 } from 'lucide-react';
import { memo } from 'react';
import { useFieldArray, useForm, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import {
  initialGeneralChunkerValues,
  initialTokenChunkerValues,
} from '../../constant/pipeline';
import { useFormChangeCallback } from '../../hooks/use-form-change-callback';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import {
  getChunkerChildrenDelimiterPreview,
  getChunkerDelimiterPreview,
  getChunkerDelimiterTipKey,
  normalizeTokenChunkerFormValues,
} from '../../utils';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';

const outputList = buildOutputList(initialTokenChunkerValues.outputs);

export const FormSchema = z.object({
  chunk_token_size: z.number(),
  image_table_context_window: z.number().optional(),
  table_context_size: z.number().optional(),
  image_context_size: z.number().optional(),
  delimiters: z.array(
    z.object({
      value: z.string().optional(),
    }),
  ),
  enable_children: z.boolean(),
  children_delimiters: z.array(
    z.object({
      value: z.string().optional(),
    }),
  ),
  overlapped_percent: z.number(),
  delimiter_mode: z.enum(['delimiter', 'one']).optional(),
});

export type TokenChunkerFormSchemaType = z.infer<typeof FormSchema>;

type TokenChunkerFormProps = INextOperatorForm & {
  isGeneralChunker?: boolean;
};

const TokenChunkerForm = ({
  node,
  onValuesChange,
  hideOutputs,
  externalErrors,
  isGeneralChunker = false,
}: TokenChunkerFormProps) => {
  const initialValues = isGeneralChunker
    ? initialGeneralChunkerValues
    : initialTokenChunkerValues;
  const defaultValues = useFormValues(initialValues, node);
  const { t } = useTranslation();

  // The general chunker never had the legacy 'token_size' tab, so it never
  // re-seeds an empty delimiter list.
  const formDefaultValues = normalizeTokenChunkerFormValues(defaultValues, {
    seedLegacyDelimiter: !isGeneralChunker,
  });

  const form = useForm<TokenChunkerFormSchemaType>({
    defaultValues: formDefaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useSyncExternalFormErrors(form, externalErrors);

  const delimiterMode = form.watch('delimiter_mode');
  const name = 'delimiters';

  const { fields, append, remove } = useFieldArray({
    name: name,
    control: form.control,
  });

  const delimiterValues = useWatch({ control: form.control, name });

  const childrenDelimiters = useFieldArray({
    name: 'children_delimiters',
    control: form.control,
  });

  const childrenDelimiterValues = useWatch({
    control: form.control,
    name: 'children_delimiters',
  });

  const childrenPreview = getChunkerChildrenDelimiterPreview(
    (childrenDelimiterValues ?? []).map((delimiter) => delimiter?.value),
  );

  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, onValuesChange);

  return (
    <Form {...form}>
      <FormWrapper>
        {!isGeneralChunker && (
          <RenderField
            field={{
              name: 'delimiter_mode',
              type: FormFieldType.Segmented,
              label: '',
              options: [
                { label: t('flow.delimiters'), value: 'delimiter' },
                { label: t('flow.one'), value: 'one' },
              ],
            }}
          />
        )}

        {delimiterMode === 'delimiter' && (
          <>
            <SliderInputFormField
              name="chunk_token_size"
              max={2048}
              min={1}
              integer
              label={t('knowledgeConfiguration.chunkTokenNumber')}
            />
            <SliderInputFormField
              name="overlapped_percent"
              max={30}
              min={0}
              integer
              label={t('flow.overlappedPercent')}
            />
            {isGeneralChunker ? (
              <>
                <SliderInputFormField
                  name="table_context_size"
                  max={256}
                  min={0}
                  integer
                  label={t('knowledgeConfiguration.tableContextWindow')}
                  tooltip={t('knowledgeConfiguration.tableContextWindowTip')}
                />
                <SliderInputFormField
                  name="image_context_size"
                  max={256}
                  min={0}
                  integer
                  label={t('knowledgeConfiguration.imageContextWindow')}
                  tooltip={t('knowledgeConfiguration.imageContextWindowTip')}
                />
              </>
            ) : (
              <SliderInputFormField
                name="image_table_context_window"
                max={256}
                min={0}
                integer
                label={t('knowledgeConfiguration.imageTableContextWindow')}
                tooltip={t('knowledgeConfiguration.imageTableContextWindowTip')}
              />
            )}
            <section>
              <span className="mb-2 inline-flex items-center">
                {t('flow.delimiters')}
                <FormTooltip tooltip={t(getChunkerDelimiterTipKey())} />
              </span>
              <div className="space-y-4">
                {fields.map((field, index) => (
                  <div key={field.id} className="flex items-center gap-2">
                    <div className="space-y-2 flex-1">
                      <RAGFlowFormItem
                        name={`${name}.${index}.value`}
                        label="delimiter"
                        labelClassName="!hidden"
                      >
                        <DelimiterInput className="!m-0"></DelimiterInput>
                      </RAGFlowFormItem>
                    </div>
                    <Button
                      type="button"
                      variant={'ghost'}
                      onClick={() => remove(index)}
                    >
                      <Trash2 />
                    </Button>
                  </div>
                ))}
              </div>
              <DelimiterListPreview
                parsed={getChunkerDelimiterPreview(
                  (delimiterValues ?? []).map((delimiter) => delimiter?.value),
                )}
              />
            </section>
            <BlockButton type="button" onClick={() => append({ value: '\n' })}>
              {t('common.add')}
            </BlockButton>
          </>
        )}

        {delimiterMode === 'one' && (
          <div className="flex items-start gap-3 rounded-lg border bg-muted/50 px-4 py-3">
            <Info className="mt-0.5 h-4 w-4 shrink-0 text-foreground/70" />
            <div className="space-y-1">
              <div className="text-sm font-medium">
                {t('flow.oneChunkTitle')}
              </div>
              <p className="text-sm text-muted-foreground">
                {t('flow.oneChunkDescription')}
              </p>
            </div>
          </div>
        )}

        {delimiterMode !== 'one' && (
          <fieldset>
            <div className="mb-2 flex justify-between items-center gap-1">
              <span className="inline-flex items-center">
                {t('flow.enableChildrenDelimiters')}
                <FormTooltip tooltip={t('flow.childrenDelimitersTip')} />
              </span>

              <RAGFlowFormItem name="enable_children">
                {(field) => (
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                )}
              </RAGFlowFormItem>
            </div>

            {form.getValues('enable_children') && (
              <div className="space-y-4">
                {childrenDelimiters.fields.map((field, index) => (
                  <div key={field.id} className="flex items-center gap-2">
                    <RAGFlowFormItem
                      name={`children_delimiters.${index}.value`}
                      label="children_delimiter"
                      labelClassName="!hidden"
                      className="flex-auto space-y-0"
                    >
                      <DelimiterInput className="!m-0"></DelimiterInput>
                    </RAGFlowFormItem>

                    <Button
                      type="button"
                      variant="ghost"
                      onClick={() => childrenDelimiters.remove(index)}
                    >
                      <Trash2 />
                    </Button>
                  </div>
                ))}

                <BlockButton
                  type="button"
                  onClick={() => childrenDelimiters.append({ value: '\n' })}
                >
                  {t('common.add')}
                </BlockButton>
                {childrenPreview.length > 0 && (
                  <DelimiterListPreview parsed={childrenPreview} />
                )}
              </div>
            )}
          </fieldset>
        )}
      </FormWrapper>
      {!hideOutputs && (
        <div className="p-5">
          <Output list={outputList}></Output>
        </div>
      )}
    </Form>
  );
};

export default memo(TokenChunkerForm);
