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

import { Operator } from '@/constants/agent';
import { type TFunction } from 'i18next';
import { isContextDevOperator } from '../utils/contextdev-tool-name';

// Operators whose brand casing is lost by generic snake_case splitting.
const BrandCasedOperators: readonly Operator[] = [
  Operator.QueritSearch,
  Operator.QueritContents,
  Operator.Search1APISearch,
  Operator.Search1APICrawl,
  Operator.SearchApiSearch,
  Operator.SerpWizSearch,
  Operator.ExaSearch,
  Operator.AutomatioSearch,
  Operator.GainflowSearch,
  Operator.BattleTraining,
  Operator.OctenSearch,
  Operator.TinyFishSearch,
  Operator.SpecStreamSearch,
  Operator.SpecStreamExtract,
  Operator.ScrapeDoExtract,
  Operator.ContextDevExtract,
  Operator.AnySearchSearch,
  Operator.AnySearchDiscover,
  Operator.AnySearchExtract,
  Operator.OneCLIRequest,
];

const BrandCasedOperatorLookup = new Map<string, Operator>(
  BrandCasedOperators.filter(Boolean).map((op) => [op.toLowerCase(), op]),
);

export function getToolOperatorName(toolName?: string | null) {
  if (!toolName) {
    return '';
  }

  const matched = BrandCasedOperatorLookup.get(
    toolName.replaceAll('_', '').toLowerCase(),
  );
  if (matched) {
    return matched;
  }

  return toolName
    .split('_')
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1).toLowerCase())
    .join('');
}

// Read the current locale instead of caching the translated label at import.
export function contextDevTimelineLabel(name: unknown, t: TFunction) {
  return isContextDevOperator(name)
    ? t('flow.logTimeline.contextDevExtract')
    : undefined;
}
