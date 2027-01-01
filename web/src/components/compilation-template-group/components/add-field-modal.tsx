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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Button } from '@/components/ui/button';
import { Form } from '@/components/ui/form';
import message from '@/components/ui/message';
import { Modal } from '@/components/ui/modal/modal';
import { Textarea } from '@/components/ui/textarea';
import { ICompilationTemplateSection } from '@/interfaces/database/compilation-template';
import { startCase } from 'lodash';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';

import { FieldLabelKeyMap, FieldRequiredMessageKeyMap } from '../constant';

import { useAddFieldForm } from '../hooks/use-add-field-form';

type AddFieldModalProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  sectionName: string;
  builtinSection?: ICompilationTemplateSection;
  existingFields?: Record<string, string>[];
  initialField?: Record<string, string>;
  onAdd: (field: Record<string, string>) => void;
};

export function AddFieldModal({
  open,
  onOpenChange,
  sectionName,
  builtinSection,
  existingFields,
  initialField,
  onAdd,
}: AddFieldModalProps) {
  const { t } = useTranslation();
  const {
    form,
    fieldKeys,
    hasTypeField,
    requiredKeys,
    typeOptions,
    handleTypeChange,
    handleSubmit,
  } = useAddFieldForm({
    open,
    builtinSection,
    existingFields,
    initialField,
  });

  const nonTypeKeys = fieldKeys.filter((key) => key !== 'type');

  const handleClose = useCallback(() => {
    onOpenChange(false);
  }, [onOpenChange]);

  const handleConfirm = useCallback(
    (field: Record<string, string>) => {
      onAdd(field);
      onOpenChange(false);
    },
    [onAdd, onOpenChange],
  );

  const getFieldLabel = useCallback(
    (key: string) => {
      return FieldLabelKeyMap[key] ? t(FieldLabelKeyMap[key]) : startCase(key);
    },
    [t],
  );

  const getRequiredMessage = useCallback(
    (key: string) => {
      return FieldRequiredMessageKeyMap[key]
        ? t(FieldRequiredMessageKeyMap[key])
        : t('common.pleaseInput');
    },
    [t],
  );

  const isDuplicateType = useCallback(
    (typeValue: string) => {
      if (!typeValue || typeValue === initialField?.type) return false;
      return (existingFields ?? []).some((field) => field.type === typeValue);
    },
    [existingFields, initialField],
  );

  const handleTypeFieldChange =
    (field: { onChange: (value: string) => void }) => (value: string) => {
      field.onChange(value);
      handleTypeChange(value);
    };

  const handleNoMatchEnter = useCallback(
    (searchValue: string) => {
      if (isDuplicateType(searchValue)) {
        message.warning(t('knowledgeCompilation.fieldTypeExists'));
        return false;
      }
      return true;
    },
    [isDuplicateType, t],
  );

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={`${initialField ? t('knowledgeCompilation.editField') : t('knowledgeCompilation.addField')} - ${startCase(sectionName)}`}
      size="default"
      footer={
        <div className="flex justify-end gap-2">
          <Button type="button" variant="outline" onClick={handleClose}>
            {t('common.cancel')}
          </Button>
          <Button type="button" onClick={handleSubmit(handleConfirm)}>
            {t('common.confirm')}
          </Button>
        </div>
      }
    >
      <Form {...form}>
        <div className="space-y-4">
          {hasTypeField && (
            <RAGFlowFormItem
              name="type"
              label={getFieldLabel('type')}
              required
              rules={{
                required: getRequiredMessage('type'),
                validate: (value: string) =>
                  !isDuplicateType(value) ||
                  t('knowledgeCompilation.fieldTypeExists'),
              }}
            >
              {(field) => (
                <SelectWithSearch
                  {...field}
                  options={typeOptions}
                  allowClear
                  onChange={handleTypeFieldChange(field)}
                  onNoMatchEnter={handleNoMatchEnter}
                  placeholder={t('knowledgeCompilation.selectFieldType')}
                  allowCustomValue
                />
              )}
            </RAGFlowFormItem>
          )}

          {nonTypeKeys.map((key) => (
            <RAGFlowFormItem
              key={key}
              name={key}
              label={getFieldLabel(key)}
              required={requiredKeys.includes(key)}
              rules={
                requiredKeys.includes(key)
                  ? { required: getRequiredMessage(key) }
                  : undefined
              }
            >
              <Textarea
                placeholder={t('common.descriptionPlaceholder')}
                rows={key === 'description' ? 4 : 10}
                resize="vertical"
              />
            </RAGFlowFormItem>
          ))}
        </div>
      </Form>
    </Modal>
  );
}
