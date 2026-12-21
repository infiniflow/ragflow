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

import { useTranslation } from 'react-i18next';
import { CardContainer } from '@/components/card-container';
import { useBuiltinItems } from './builtin-pipeline-list';
import { BuiltinPipelineCard } from './builtin-pipeline-card';

// BuiltinPipelineSection renders the read-only built-in pipeline catalog after
// the user's own canvases. It owns the catalog query so the request is issued
// only when this component is mounted by the Pipeline tab. The cards use the
// same responsive CardContainer grid as the user items.
export function BuiltinPipelineSection({
  canvasCategory,
  searchString,
  showDivider,
}: {
  canvasCategory: string;
  searchString?: string;
  showDivider?: boolean;
}) {
  const { t } = useTranslation();
  const { items: builtinItems } = useBuiltinItems(canvasCategory, searchString);

  if (builtinItems.length === 0) {
    return null;
  }

  // col-span-full lets the section span the full width of the parent grid so
  // its own CardContainer grid lays the cards out in multiple columns.
  return (
    <section
      className="mt-6 col-span-full"
      data-testid="builtin-pipeline-section"
    >
      {showDivider && <div className="border-t border-line-divider my-2" />}
      <h2 className="text-sm font-medium text-text-secondary mb-3">
        {t('knowledgeConfiguration.builtInPipelines')}
      </h2>
      <CardContainer>
        {builtinItems.map((b) => (
          <BuiltinPipelineCard key={b.id} data={b} />
        ))}
      </CardContainer>
    </section>
  );
}
