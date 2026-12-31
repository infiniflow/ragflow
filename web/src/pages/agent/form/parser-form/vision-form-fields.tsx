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

import { useCrossLanguageOptions } from '@/components/cross-language-form-field';
import {
  ModelTreeSelectFormField,
  ModelTypeMap,
} from '@/components/model-tree-select';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import message from '@/components/ui/message';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { FileType } from '@/constants/file';
import { ModelTypeToField } from '@/constants/llm';
import { useFetchDefaultModelDictionary } from '@/hooks/use-llm-request';
import { useCallback } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { useResourceTenantId } from '../../context';
import { ParserFormSchemaType } from './schema';

type VisionEnhancementSwitchProps = {
  enabled: boolean | undefined;
  onEnabledChange: (value: boolean) => void;
};

// Turning the enhancement on prefills an empty model with the tenant's
// image2text default.
function VisionEnhancementSwitch({
  enabled,
  onEnabledChange,
}: VisionEnhancementSwitchProps) {
  const { t } = useTranslation();
  const form = useFormContext<ParserFormSchemaType>();
  const defaultModelDictionary = useFetchDefaultModelDictionary();

  const handleCheckedChange = useCallback(
    (checked: boolean) => {
      // Turning the enhancement off while an image setup runs without OCR
      // leaves the image with no text source, so keep it on and say why.
      if (!checked) {
        const setups = form.getValues('setups') ?? [];
        const imageOcrOff = setups.some(
          (setup) =>
            setup?.fileFormat === FileType.Image &&
            setup?.ocr_enabled === false,
        );
        if (imageOcrOff) {
          message.warning(t('flow.imageTextSourceRequired'));
          return;
        }
      }
      onEnabledChange(checked);
      if (checked && !form.getValues('vlm.llm_id')) {
        const modelId = defaultModelDictionary[ModelTypeToField.vlm];
        if (modelId) {
          form.setValue('vlm.llm_id', modelId, { shouldDirty: true });
        }
      }
    },
    [onEnabledChange, form, defaultModelDictionary, t],
  );

  return <Switch checked={!!enabled} onCheckedChange={handleCheckedChange} />;
}

// Global vision enhancement: one switch + img2txt model + description language
// and prompt. The fields live at the form's top level
// (`enable_vision_enhancement` and `vlm.{llm_id, system_prompt, lang}`)
// alongside `setups`, matching the backend Parser component's params contract.
// The description language is optional: leaving it empty follows the knowledge
// base language, which still drives tokenization and retrieval.
export function VisionEnhancementFormFields() {
  const { t } = useTranslation();
  const resourceTenantId = useResourceTenantId();
  const crossLanguageOptions = useCrossLanguageOptions();
  const enabled = useWatch({ name: 'enable_vision_enhancement' });

  return (
    <>
      <RAGFlowFormItem
        name="enable_vision_enhancement"
        label={t('flow.enableVisionEnhancement')}
        tooltip={t('flow.enableVisionEnhancementTip')}
        horizontal={true}
        labelClassName="w-full"
        valueClassName="w-8"
      >
        {(field) => (
          <VisionEnhancementSwitch
            enabled={field.value}
            onEnabledChange={field.onChange}
          />
        )}
      </RAGFlowFormItem>
      {enabled && (
        <ModelTreeSelectFormField
          name="vlm.llm_id"
          label={t('chat.model')}
          modelTypes={ModelTypeMap.img2txt_id}
          allowClear
          resourceTenantId={resourceTenantId}
        />
      )}
      {enabled && (
        <RAGFlowFormItem
          name="vlm.lang"
          label={t('flow.descriptionLanguage')}
          tooltip={t('flow.descriptionLanguageTip')}
        >
          {(field) => (
            <SelectWithSearch
              options={crossLanguageOptions}
              value={field.value}
              onChange={field.onChange}
              allowClear
              placeholder={t('flow.followKnowledgeBaseLanguage')}
            />
          )}
        </RAGFlowFormItem>
      )}
      {enabled && (
        <RAGFlowFormItem
          name="vlm.system_prompt"
          label={t('flow.systemPrompt')}
          tooltip={t('flow.visionEnhancementPromptTip')}
        >
          <Textarea placeholder={t('flow.systemPromptPlaceholder')} />
        </RAGFlowFormItem>
      )}
    </>
  );
}
