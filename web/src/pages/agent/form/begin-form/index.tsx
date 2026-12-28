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

import { Collapse } from '@/components/collapse';
import { LayoutRecognizeFormField } from '@/components/layout-recognize-form-field';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { SwitchFormField } from '@/components/switch-form-field';
import { Button } from '@/components/ui/button';
import { Form, FormField } from '@/components/ui/form';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { Textarea } from '@/components/ui/textarea';
import { FormTooltip } from '@/components/ui/tooltip';
import { zodResolver } from '@hookform/resolvers/zod';
import { Plus } from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { AgentDialogueMode, BeginQueryType } from '../../constant';
import { useResourceTenantId } from '../../context';
import { INextOperatorForm } from '../../interface';
import { ParameterDialog } from './parameter-dialog';
import { QueryTable } from './query-table';
import { BeginFormSchema, BeginFormSchemaType } from './schema';
import { useEditQueryRecord } from './use-edit-query';
import { useHandleModeChange } from './use-handle-mode-change';
import { useValues } from './use-values';
import { useWatchFormChange } from './use-watch-change';
import { WebHook } from './webhook';

function BeginForm({ node }: INextOperatorForm) {
  const { t } = useTranslation();
  const resourceTenantId = useResourceTenantId();

  const ModeOptions = useMemo(
    () => [
      {
        value: AgentDialogueMode.Conversational,
        label: t('flow.conversational'),
      },
      { value: AgentDialogueMode.Task, label: t('flow.task') },
      { value: AgentDialogueMode.Webhook, label: t('flow.webhook.name') },
    ],
    [t],
  );

  const values = useValues(node);

  const form = useForm({
    defaultValues: values,
    resolver: zodResolver(BeginFormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(node?.id, form);

  const inputs = useWatch<BeginFormSchemaType, 'inputs'>({
    control: form.control,
    name: 'inputs',
  });
  const mode = useWatch({ control: form.control, name: 'mode' });

  const hasFileInput = useMemo(
    () => inputs?.some((x) => x.type === BeginQueryType.File),
    [inputs],
  );

  const enablePrologue = useWatch({
    control: form.control,
    name: 'enablePrologue',
  });

  const previousModeRef = useRef(mode);

  const { handleModeChange } = useHandleModeChange(form);

  useEffect(() => {
    if (
      previousModeRef.current === AgentDialogueMode.Task &&
      mode === AgentDialogueMode.Conversational
    ) {
      form.setValue('enablePrologue', true);
    }
    previousModeRef.current = mode;
  }, [mode, form]);

  const {
    ok,
    currentRecord,
    visible,
    hideModal,
    showModal,
    otherThanCurrentQuery,
    handleDeleteRecord,
  } = useEditQueryRecord({
    form,
    node,
  });

  const handleAddQuery = useCallback(() => {
    showModal();
  }, [showModal]);

  return (
    <section className="px-5 space-y-5 pb-4">
      <Form {...form}>
        <RAGFlowFormItem
          name="mode"
          label={t('flow.mode')}
          tooltip={t('flow.modeTip')}
        >
          {(field) => (
            <SelectWithSearch
              placeholder={t('common.pleaseSelect')}
              options={ModeOptions}
              {...field}
              onChange={(val) => {
                handleModeChange(val as AgentDialogueMode);
                field.onChange(val);
              }}
            ></SelectWithSearch>
          )}
        </RAGFlowFormItem>
        {mode === AgentDialogueMode.Conversational && (
          <SwitchFormField
            name="enablePrologue"
            label={t('flow.openingSwitch')}
            tooltip={t('flow.openingSwitchTip')}
          />
        )}
        {mode === AgentDialogueMode.Conversational && enablePrologue && (
          <RAGFlowFormItem
            name="prologue"
            label={t('flow.openingCopy')}
            tooltip={t('chat.setAnOpenerTip')}
          >
            <Textarea
              rows={5}
              className="overflow-auto"
              placeholder={t('common.pleaseInput')}
            ></Textarea>
          </RAGFlowFormItem>
        )}
        {mode === AgentDialogueMode.Webhook && <WebHook></WebHook>}
        {mode !== AgentDialogueMode.Webhook && (
          <>
            {/* Create a hidden field to make Form instance record this */}
            <FormField
              control={form.control}
              name={'inputs'}
              render={() => <div></div>}
            />
            <Collapse
              defaultOpen
              title={
                <div>
                  {t('flow.input')}
                  <FormTooltip tooltip={t('flow.beginInputTip')}></FormTooltip>
                </div>
              }
              rightContent={
                <Button variant={'ghost'} onClick={handleAddQuery}>
                  <Plus />
                </Button>
              }
            >
              {/* Bleed past the Collapse card padding so the table fills it. */}
              <div className="-mx-2.5 -mb-2.5">
                <QueryTable
                  data={inputs ?? []}
                  showModal={showModal}
                  deleteRecord={handleDeleteRecord}
                ></QueryTable>
              </div>
            </Collapse>
            {visible && (
              <ParameterDialog
                hideModal={hideModal}
                initialValue={currentRecord}
                otherThanCurrentQuery={otherThanCurrentQuery}
                submit={ok}
              ></ParameterDialog>
            )}
            {hasFileInput && (
              <LayoutRecognizeFormField
                name="layout_recognize"
                horizontal={false}
                showMineruOptions={false}
                showPaddleocrOptions={false}
                resourceTenantId={resourceTenantId}
              ></LayoutRecognizeFormField>
            )}
          </>
        )}
      </Form>
    </section>
  );
}

export default memo(BeginForm);
