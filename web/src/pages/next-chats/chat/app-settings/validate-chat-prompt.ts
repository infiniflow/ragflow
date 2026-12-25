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

export type ChatPromptKbIssue = {
  path: string[];
  message: string;
};

export type ChatPromptKbValue = {
  dataset_ids?: string[];
  prompt_config?: {
    system?: string;
    empty_response?: string;
  };
};

export function chatPromptKbIssues(
  value: ChatPromptKbValue,
  t: (key: string) => string,
): ChatPromptKbIssue[] {
  const system = value?.prompt_config?.system ?? '';
  const emptyResponse = value?.prompt_config?.empty_response ?? '';
  const datasetIds = value?.dataset_ids ?? [];
  const issues: ChatPromptKbIssue[] = [];

  if (
    datasetIds.length > 0 &&
    system.trim() !== '' &&
    !system.includes('{knowledge}')
  ) {
    issues.push({
      path: ['prompt_config', 'system'],
      message: t('knowledgePlaceholderMessage'),
    });
  }

  if (datasetIds.length === 0 && emptyResponse.trim() !== '') {
    issues.push({
      path: ['prompt_config', 'empty_response'],
      message: t('emptyResponseMessage'),
    });
  }

  return issues;
}
