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

import { ModelTreeSelect, ModelTypeMap } from '@/components/model-tree-select';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { FieldToModelType } from '@/constants/llm';
import { useTranslate } from '@/hooks/common-hooks';
import {
  useFetchDefaultModelDictionary,
  useSetDefaultModel,
} from '@/hooks/use-llm-request';
import { CircleQuestionMark } from 'lucide-react';
import { useCallback, useMemo } from 'react';

interface ModelFieldItemProps {
  id: string;
  label: string;
  value: string;
  tooltip?: string;
  onChange: (id: string, value: string) => void;
}

function ModelFieldItem({
  label,
  value,
  tooltip,
  id,
  onChange,
}: ModelFieldItemProps) {
  const { t } = useTranslate('setting');

  return (
    <div className="flex gap-3 items-center">
      <label className="block text-sm font-normal text-text-secondary w-1/4 max-w-[150px]">
        {label}
        {tooltip && (
          <Tooltip>
            <TooltipContent>{tooltip}</TooltipContent>
            <TooltipTrigger>
              <CircleQuestionMark
                size={12}
                className="ml-1 text-text-secondary text-xs"
              />
            </TooltipTrigger>
          </Tooltip>
        )}
      </label>
      <div className="w-3/4 flex-1">
        <ModelTreeSelect
          modelTypes={ModelTypeMap[id as keyof typeof ModelTypeMap] ?? ['chat']}
          value={value}
          onChange={(val) => onChange(id, val)}
          placeholder={t('selectModelPlaceholder')}
          showSearch
          allowClear
        />
      </div>
    </div>
  );
}

function SystemSetting() {
  const { t } = useTranslate('setting');
  const defaultModelDictionary = useFetchDefaultModelDictionary();
  const { setDefaultModel } = useSetDefaultModel();

  const handleFieldChange = useCallback(
    async (field: string, value: string) => {
      const modelType = FieldToModelType[field];
      if (!modelType) return;
      await setDefaultModel({ model_id: value, model_type: modelType });
    },
    [setDefaultModel],
  );

  const llmList = useMemo(() => {
    return [
      {
        id: 'llm_id',
        label: t('chatModel'),
        value: defaultModelDictionary.llm_id ?? '',
        tooltip: t('chatModelTip'),
      },
      {
        id: 'embd_id',
        label: t('embeddingModel'),
        value: defaultModelDictionary.embd_id ?? '',
        tooltip: t('embeddingModelTip'),
      },
      {
        id: 'scoring_id',
        label: t('scoringModel'),
        value: defaultModelDictionary.scoring_id ?? '',
        tooltip: t('scoringModelTip'),
      },
      {
        id: 'img2txt_id',
        label: t('img2txtModel'),
        value: defaultModelDictionary.img2txt_id ?? '',
        tooltip: t('img2txtModelTip'),
      },
      {
        id: 'ocr_id',
        label: t('ocrModel'),
        value: defaultModelDictionary.ocr_id ?? '',
        tooltip: t('ocrModelTip'),
      },
      {
        id: 'asr_id',
        label: t('sequence2txtModel'),
        value: defaultModelDictionary.asr_id ?? '',
        tooltip: t('sequence2txtModelTip'),
      },
      {
        id: 'rerank_id',
        label: t('rerankModel'),
        value: defaultModelDictionary.rerank_id ?? '',
        tooltip: t('rerankModelTip'),
      },
      {
        id: 'tts_id',
        label: t('ttsModel'),
        value: defaultModelDictionary.tts_id ?? '',
        tooltip: t('ttsModelTip'),
      },
      {
        // The decision model judges whether a retrieved passage is worth
        // putting in front of the chat model. It sits next to the chat model
        // because it is chosen the same way and independently of it.
        id: 'decision_id',
        label: t('decisionModel'),
        value: defaultModelDictionary.decision_id ?? '',
        tooltip: t('decisionModelTip'),
      },
    ];
  }, [defaultModelDictionary, t]);

  return (
    <article className="rounded-lg w-full">
      <header className="py-5 px-10">
        <h2 className="text-2xl font-medium text-text-primary">
          {t('systemModelSettings')}
        </h2>
        <p className="mt-1 text-sm text-text-secondary ">
          {t('systemModelDescription')}
        </p>
      </header>

      <div className="px-10 py-6 space-y-6 max-h-[70vh] overflow-y-auto ">
        {llmList.map((item) => (
          <ModelFieldItem
            key={item.id}
            {...item}
            onChange={handleFieldChange}
          />
        ))}
      </div>
    </article>
  );
}

export default SystemSetting;

/*
 * Upstream (oss/main) edit note — enterprise fork.
 * Default model saves persist the opaque model_id value (UUID or builtin
 * composite id) instead of splitting composite values into the legacy
 * model_provider/model_instance/model_name fields. This is an unavoidable edit
 * to an OSS-synced file; preserve it when merging from upstream.
 */
