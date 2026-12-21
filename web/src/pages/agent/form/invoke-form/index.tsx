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
import { FormContainer } from '@/components/form-container';
import NumberInput from '@/components/originui/number-input';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { SwitchFormField } from '@/components/switch-form-field';
import { useIsDarkTheme } from '@/components/theme-provider';
import { Button } from '@/components/ui/button';
import { Form } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { useSetModalState } from '@/hooks/common-hooks';
import { zodResolver } from '@hookform/resolvers/zod';
import Editor, { loader } from '@monaco-editor/react';
import isEqual from 'lodash/isEqual';
import { Plus } from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { initialInvokeValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { AddVariableDialog } from './add-variable-dialog';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { PromptEditor } from '../components/prompt-editor';
import {
  formatInvokeParamsJson,
  InvokeVariableRow,
  isInvokeParamsObject,
  parseInvokeParamsJson,
  readInvokeVariableRows,
  RefDescriptorKey,
} from './params-json';
import { AddVariableFormValues, FormSchema, FormSchemaType } from './schema';

loader.config({ paths: { vs: '/vs' } });

enum Method {
  GET = 'GET',
  POST = 'POST',
  PUT = 'PUT',
}

const MethodOptions = [Method.GET, Method.POST, Method.PUT].map((x) => ({
  label: x,
  value: x,
}));

const BodyMethods: string[] = [Method.POST, Method.PUT];

interface TimeoutInputProps {
  value?: number;
  onChange?: (value: number | null) => void;
}

const TimeoutInput = ({ value, onChange }: TimeoutInputProps) => {
  const { t } = useTranslation();
  return (
    <div className="flex gap-2 items-center">
      <NumberInput value={value} onChange={onChange} /> {t('flow.seconds')}
    </div>
  );
};

const outputList = buildOutputList(initialInvokeValues.outputs);

function InvokeForm({ node }: INextOperatorForm) {
  const { t } = useTranslation();
  const defaultValues = useFormValues(initialInvokeValues, node);

  const form = useForm<FormSchemaType>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  const method = useWatch({ control: form.control, name: 'method' });
  const variables = useWatch({ control: form.control, name: 'variables' });

  const initialRows = useMemo(
    () => readInvokeVariableRows(form.getValues('variables')),
    [form],
  );
  const initialParamsText = useMemo(
    () => formatInvokeParamsJson(initialRows),
    [initialRows],
  );
  const [paramsText, setParamsText] = useState(initialParamsText);
  const [issues, setIssues] = useState(
    () => parseInvokeParamsJson(initialParamsText).issues,
  );
  // Rows the editor last wrote. External updates (e.g. a reloaded DSL) replace
  // the text; the editor's own writes must not reformat while the user types.
  const lastWrittenRowsRef = useRef<InvokeVariableRow[]>(initialRows);

  const { visible, hideModal, showModal } = useSetModalState();

  const applyParamsText = useCallback(
    (nextText: string) => {
      setParamsText(nextText);
      const parsed = parseInvokeParamsJson(nextText);
      setIssues(parsed.issues);
      if (parsed.issues.length === 0) {
        lastWrittenRowsRef.current = parsed.rows;
        form.setValue('variables', parsed.rows, {
          shouldDirty: true,
          shouldValidate: true,
        });
      }
    },
    [form],
  );

  useEffect(() => {
    const nextRows = readInvokeVariableRows(variables);
    if (isEqual(nextRows, lastWrittenRowsRef.current)) {
      return;
    }
    const nextText = formatInvokeParamsJson(nextRows);
    lastWrittenRowsRef.current = nextRows;
    setParamsText(nextText);
    setIssues(parseInvokeParamsJson(nextText).issues);
  }, [variables]);

  const handleParamsChange = useCallback(
    (value?: string) => {
      applyParamsText(value ?? '');
    },
    [applyParamsText],
  );

  const { existingKeys, isParamsObject } = useMemo(() => {
    try {
      const parsed: unknown = JSON.parse(paramsText);
      return isInvokeParamsObject(parsed)
        ? { existingKeys: Object.keys(parsed), isParamsObject: true }
        : { existingKeys: [], isParamsObject: false };
    } catch {
      return { existingKeys: [], isParamsObject: false };
    }
  }, [paramsText]);

  const handleInsertVariable = useCallback(
    (values: AddVariableFormValues) => {
      if (!isParamsObject) {
        return;
      }

      const parsed = JSON.parse(paramsText) as Record<string, unknown>;
      const nextParams = {
        ...parsed,
        [values.key]: { [RefDescriptorKey]: values.ref },
      };
      applyParamsText(JSON.stringify(nextParams, null, 2));
      hideModal();
    },
    [applyParamsText, hideModal, isParamsObject, paramsText],
  );

  const paramsHint = useMemo(() => {
    const upperMethod =
      typeof method === 'string' ? method.toUpperCase() : Method.GET;
    return BodyMethods.includes(upperMethod)
      ? t('flow.invokeParamsBodyHint')
      : t('flow.invokeParamsQueryHint');
  }, [method, t]);

  const isDarkTheme = useIsDarkTheme();

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <RAGFlowFormItem name="url" label={t('flow.url')} required>
            <PromptEditor
              placeholder="http://"
              showToolbar={false}
              multiLine={false}
            />
          </RAGFlowFormItem>
          <RAGFlowFormItem name="method" label={t('flow.method')}>
            <SelectWithSearch options={MethodOptions} />
          </RAGFlowFormItem>
          <RAGFlowFormItem name="timeout" label={t('flow.timeout')}>
            {(field) => (
              <TimeoutInput value={field.value} onChange={field.onChange} />
            )}
          </RAGFlowFormItem>
          <RAGFlowFormItem name="headers" label={t('flow.headers')}>
            {(field) => (
              <Editor
                height={200}
                defaultLanguage="json"
                theme={isDarkTheme ? 'vs-dark' : undefined}
                value={field.value}
                onChange={field.onChange}
              />
            )}
          </RAGFlowFormItem>
          <RAGFlowFormItem name="proxy" label={t('flow.proxy')}>
            <Input />
          </RAGFlowFormItem>
          <SwitchFormField
            name="clean_html"
            label={t('flow.cleanHtml')}
            tooltip={t('flow.cleanHtmlTip')}
          />
        </FormContainer>
        <Collapse
          title={<div>{t('flow.parameter')}</div>}
          rightContent={
            <Button
              variant={'ghost'}
              type="button"
              disabled={!isParamsObject || issues.length > 0}
              onClick={showModal}
            >
              <Plus />
            </Button>
          }
        >
          <div className="space-y-2">
            <p className="text-xs text-text-secondary">
              {t('flow.invokeParamsHint')}
            </p>
            <p className="text-xs text-text-secondary">{paramsHint}</p>
            <div className="overflow-hidden rounded-md border border-border-button">
              <Editor
                height={200}
                defaultLanguage="json"
                theme={isDarkTheme ? 'vs-dark' : undefined}
                value={paramsText}
                onChange={handleParamsChange}
              />
            </div>
            {issues.length > 0 && (
              <ul className="space-y-1 text-sm text-state-error">
                {issues.map((issue) => (
                  <li key={`${issue.type}-${issue.key ?? ''}`}>
                    {issue.key ? `${issue.key}: ` : null}
                    {t(issue.type)}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </Collapse>
        {visible && (
          <AddVariableDialog
            existingKeys={existingKeys}
            hideModal={hideModal}
            submit={handleInsertVariable}
          />
        )}
      </FormWrapper>
      <div className="p-5">
        <Output list={outputList}></Output>
      </div>
    </Form>
  );
}

export default memo(InvokeForm);
