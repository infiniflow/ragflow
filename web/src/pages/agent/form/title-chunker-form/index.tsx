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

import { FormFieldType, RenderField } from '@/components/dynamic-form';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { SliderInputFormField } from '@/components/slider-input-form-field';
import { BlockButton, Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader } from '@/components/ui/card';
import { Form } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { cn } from '@/lib/utils';
import { zodResolver } from '@hookform/resolvers/zod';
import { omit } from 'lodash';
import { ChevronDown, ChevronUp, Trash2 } from 'lucide-react';
import { memo, useCallback, useState } from 'react';
import {
  useFieldArray,
  useForm,
  useFormContext,
  useWatch,
} from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import {
  initialTitleChunkerValues,
  TitleChunkerMethod,
} from '../../constant/pipeline';
import { useFormChangeCallback } from '../../hooks/use-form-change-callback';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { transformApiResponseToForm, useDynamicHierarchyOptions } from './hook';

const outputList = buildOutputList(initialTitleChunkerValues.outputs);

const rulesSchema = z.array(
  z.object({
    levels: z.array(
      z.object({
        expression: z.string().refine(
          (val) => {
            try {
              new RegExp(val);
              return true;
            } catch {
              return false;
            }
          },
          {
            message: 'Must be a valid regular expression string',
          },
        ),
      }),
    ),
  }),
);

export const FormSchema = z.object({
  method: z.nativeEnum(TitleChunkerMethod),
  hierarchyHierarchy: z.string().optional(),
  hierarchyGroup: z.string().optional(),
  include_heading_content: z.boolean().optional(),
  root_chunk_as_heading: z.boolean().optional(),
  hierarchyRules: rulesSchema,
  groupRules: rulesSchema,
  hierarchyChunkTokenCap: z.coerce.number().int().min(128).max(8000).optional(),
  groupChunkTokenCap: z.coerce.number().int().min(128).max(8000).optional(),
  table_context_size: z.number().int().nonnegative().optional(),
  image_context_size: z.number().int().nonnegative().optional(),
});

export enum TitleChunkerRulesField {
  Hierarchy = 'hierarchyRules',
  Group = 'groupRules',
}

export type TitleChunkerFormSchemaType = z.infer<typeof FormSchema> & {
  // Pre-split keys carried by stored configs; the transforms migrate them
  // into the split fields above, so they are absent from fresh form values.
  rules?: z.infer<typeof rulesSchema>;
  hierarchy?: string;
  // Backend-facing cap key shared by both methods. The form edits the
  // per-method split keys; transformTitleChunkerParams resolves the active
  // method's value back into this one and falls back to it for canvas
  // snapshots stored before the split existed.
  chunk_token_cap?: number;
};

type LevelItemProps = {
  index: number;
  parentName: string;
  removeParent: (index: number) => void;
  isLatest: boolean;
};

function LevelItem({
  index,
  parentName,
  isLatest,
  removeParent,
}: LevelItemProps) {
  const { t } = useTranslation();

  const name = `${parentName}.${index}.expression`;

  const handleRemove = useCallback(() => {
    removeParent(index);
  }, [removeParent, index]);

  return (
    <div className="flex items-center">
      <div className="flex-1">
        <RAGFlowFormItem
          name={name}
          label={`${t('flow.regularExpressions')} H${index + 1}`}
          // labelClassName="!hidden"
        >
          <Input className="!m-0" />
        </RAGFlowFormItem>
      </div>
      {isLatest && index > 0 && (
        <Button
          className="self-end"
          type="button"
          variant={'ghost'}
          size="sm"
          onClick={handleRemove}
        >
          <Trash2 className="h-3 w-3" />
        </Button>
      )}
    </div>
  );
}

type CardBodyProps = {
  cardIndex: number;
  cardName: string;
};

function CardBody({ cardName }: CardBodyProps) {
  const { t } = useTranslation();
  const form = useFormContext();

  const levelsName = `${cardName}.levels`;

  const {
    fields: levelFields,
    append: appendLevel,
    remove: removeLevel,
  } = useFieldArray({
    name: levelsName,
    control: form.control,
  });

  const handleAppendLevel = useCallback(() => {
    appendLevel({ expression: '' });
  }, [appendLevel]);

  return (
    <CardContent className="p-4">
      <div className="space-y-4">
        {levelFields.map((levelField, levelIndex) => (
          <LevelItem
            key={levelField.id}
            parentName={levelsName}
            index={levelIndex}
            removeParent={removeLevel}
            isLatest={levelIndex === levelFields.length - 1}
          />
        ))}
      </div>

      <BlockButton type="button" onClick={handleAppendLevel} className="mt-4">
        {t('flow.addRegularExpressions')}
      </BlockButton>
    </CardContent>
  );
}

type RulesFieldArrayProps = {
  name: TitleChunkerRulesField;
};

function RulesFieldArray({ name }: RulesFieldArrayProps) {
  const { t } = useTranslation();
  const form = useFormContext();
  const { fields, append, remove } = useFieldArray({
    name,
    control: form.control,
  });

  const handleAppendRule = useCallback(() => {
    append({
      levels: [{ expression: '' }],
    });
  }, [append]);

  return (
    <div className="space-y-4">
      {fields.map((cardField, cardIndex) => {
        const handleRemoveCard = () => remove(cardIndex);

        return (
          <Card key={cardField.id}>
            <CardHeader className="flex flex-row justify-between items-center py-3 px-4 border-b bg-muted/20">
              <div className="flex items-center gap-2">
                <span className="font-medium text-sm">
                  {t('flow.rule', 'Rule')} {cardIndex + 1}
                </span>
              </div>
              {fields.length > 1 && (
                <Button
                  type="button"
                  variant={'ghost'}
                  size="sm"
                  onClick={handleRemoveCard}
                  className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
                >
                  <Trash2 className="h-4 w-4" />
                </Button>
              )}
            </CardHeader>
            <CardBody cardIndex={cardIndex} cardName={`${name}.${cardIndex}`} />
          </Card>
        );
      })}
      <BlockButton type="button" onClick={handleAppendRule} className="mt-4">
        {t('flow.addRule', 'Add Rule')}
      </BlockButton>
    </div>
  );
}

function RootChunkAsHeadingItem() {
  const { t } = useTranslation();
  return (
    <RAGFlowFormItem
      name="root_chunk_as_heading"
      label={t('flow.rootAsHeading', 'Use root as heading')}
      tooltip={t(
        'flow.rootAsHeadingTip',
        'Treat the root node as a H0 heading when building the hierarchy',
      )}
      horizontal={true}
      labelClassName="w-full"
      valueClassName="w-8"
    >
      {(field) => (
        <Switch checked={field.value} onCheckedChange={field.onChange} />
      )}
    </RAGFlowFormItem>
  );
}

// TitleChunkerForm also configures Manual's pinned-group variant.
const TitleChunkerForm = ({
  node,
  onValuesChange,
  hideOutputs,
  externalErrors,
  pinMethodGroup,
}: INextOperatorForm & { pinMethodGroup?: boolean }) => {
  const { t } = useTranslation();
  const initialValues = useFormValues(initialTitleChunkerValues, node);

  const form = useForm<TitleChunkerFormSchemaType>({
    defaultValues: pinMethodGroup
      ? {
          ...transformApiResponseToForm(initialValues),
          method: TitleChunkerMethod.Group,
        }
      : transformApiResponseToForm(initialValues),
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useSyncExternalFormErrors(form, externalErrors);
  const [showAllTip, setShowAllTip] = useState(true);

  const method = useWatch({ name: 'method', control: form.control });

  const activeRulesName =
    method === TitleChunkerMethod.Group
      ? TitleChunkerRulesField.Group
      : TitleChunkerRulesField.Hierarchy;

  const hierarchyOptions = useDynamicHierarchyOptions(form, activeRulesName);

  const handleValuesChange = useCallback(
    (values: any) => {
      if (!pinMethodGroup) {
        onValuesChange?.(values);
        return;
      }
      onValuesChange?.(
        omit(values, [
          'include_heading_content',
          'hierarchyChunkTokenCap',
          'groupChunkTokenCap',
        ]),
      );
    },
    [pinMethodGroup, onValuesChange],
  );

  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, handleValuesChange);

  const handleToggleShowAllTip = useCallback(() => {
    setShowAllTip((prev) => !prev);
  }, []);

  return (
    <Form {...form}>
      <FormWrapper>
        {!pinMethodGroup && (
          <RenderField
            field={{
              name: 'method',
              type: FormFieldType.Segmented,
              label: '',
              options: [
                {
                  label: t('flow.hierarchy'),
                  value: TitleChunkerMethod.Hierarchy,
                },
                // { label: t('flow.tree', 'Tree'), value: 'tree' },
                {
                  label: t('flow.group', 'Group'),
                  value: TitleChunkerMethod.Group,
                },
              ],
            }}
          />
        )}
        <div
          className={`text-xs text-text-secondary w-full cursor-pointer `}
          onClick={handleToggleShowAllTip}
        >
          <div className={cn('flex justify-start items-start')}>
            <div
              className={cn(
                'flex-1 ',
                showAllTip ? 'whitespace-pre-wrap' : 'truncate',
              )}
            >
              {method === TitleChunkerMethod.Hierarchy
                ? t('flow.hierarchyTip')
                : method === TitleChunkerMethod.Group
                  ? t('flow.groupTip')
                  : ''}
            </div>
            <div className="flex ml-2 text-xs ">
              {showAllTip ? <ChevronUp size={12} /> : <ChevronDown size={12} />}
            </div>
          </div>
        </div>
        {!pinMethodGroup && (
          // Each method edits its own cap field; key={method} remounts the
          // slider so it displays the active method's value.
          <SliderInputFormField
            key={method}
            name={
              method === TitleChunkerMethod.Group
                ? 'groupChunkTokenCap'
                : 'hierarchyChunkTokenCap'
            }
            max={8000}
            min={128}
            label={t('flow.chunkTokenCap', 'Chunk token cap')}
            tooltip={t(
              'flow.chunkTokenCapTip',
              'Maximum tokens per text chunk. Chunks exceeding the cap are re-split on sentence boundaries; boundary-less runs are hard-split. Tables and images are not split.',
            )}
          />
        )}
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
        <RAGFlowFormItem
          name={'hierarchyHierarchy'}
          label={''}
          className={cn({ hidden: method !== TitleChunkerMethod.Hierarchy })}
        >
          <SelectWithSearch options={hierarchyOptions}></SelectWithSearch>
        </RAGFlowFormItem>

        <RAGFlowFormItem
          name={'hierarchyGroup'}
          label={''}
          className={cn({ hidden: method !== TitleChunkerMethod.Group })}
        >
          <SelectWithSearch options={hierarchyOptions}></SelectWithSearch>
        </RAGFlowFormItem>

        {method === TitleChunkerMethod.Hierarchy && (
          <>
            <RAGFlowFormItem
              name="include_heading_content"
              label={t('flow.includeHeadingContent', 'Include heading content')}
              tooltip={t('flow.includeHeadingContentTip')}
              horizontal={true}
              labelClassName="w-full"
              valueClassName="w-8"
            >
              {(field) => (
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              )}
            </RAGFlowFormItem>

            <RootChunkAsHeadingItem />
          </>
        )}
        {pinMethodGroup && <RootChunkAsHeadingItem />}
        <div
          className={
            method === TitleChunkerMethod.Hierarchy ? 'block' : 'hidden'
          }
        >
          <RulesFieldArray name={TitleChunkerRulesField.Hierarchy} />
        </div>
        <div
          className={method === TitleChunkerMethod.Group ? 'block' : 'hidden'}
        >
          <RulesFieldArray name={TitleChunkerRulesField.Group} />
        </div>
        {/* )} */}
      </FormWrapper>
      {!hideOutputs && (
        <div className="p-5">
          <Output list={outputList}></Output>
        </div>
      )}
    </Form>
  );
};

export default memo(TitleChunkerForm);
