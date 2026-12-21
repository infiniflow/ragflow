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

import { LanguageAbbreviation } from '@/constants/common';
import { IFlowTemplate } from '@/interfaces/database/agent';

type LocalizedTemplateText = IFlowTemplate['title'];

function normalizeLocalizedText(
  text: LocalizedTemplateText | null | undefined,
  fallback: string,
): LocalizedTemplateText {
  const en = text?.en ?? fallback;
  return {
    en,
    zh: text?.zh ?? en,
    de: text?.de ?? en,
  };
}

export function resolveTemplateLanguage(
  language: string,
): keyof IFlowTemplate['title'] {
  if (language === LanguageAbbreviation.Zh) {
    return 'zh';
  }
  if (language === LanguageAbbreviation.De) {
    return 'de';
  }
  return 'en';
}

export function normalizeAgentTemplates(
  templates: IFlowTemplate[] | null | undefined,
): IFlowTemplate[] {
  return (templates ?? [])
    .filter((template) => template.id?.trim())
    .map((template) => ({
      ...template,
      title: normalizeLocalizedText(template.title, template.id),
      description: normalizeLocalizedText(template.description, ''),
    }));
}
