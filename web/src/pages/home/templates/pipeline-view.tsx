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

import { CreateAgentDialog } from '@/components/agent-creation/create-agent-dialog';
import { FormSchemaType } from '@/components/agent-creation/create-agent-form';
import { useCopyBuiltinPipeline } from '@/components/agent-creation/hooks/use-copy-builtin-pipeline';
import { TemplateCard } from '@/components/template-card';
import { FlowType } from '@/constants/agent';
import { TemplateCardLayout } from '@/constants/template-card';
import { useFetchBuiltinPipelines } from '@/hooks/use-agent-request';
import { IBuiltinPipeline } from '@/interfaces/database/agent';
import { useCallback, useState } from 'react';
import { TemplateGrid } from './template-grid';

function PipelineTemplateCard({
  template,
  onUse,
}: {
  template: IBuiltinPipeline;
  onUse: (template: IBuiltinPipeline) => void;
}) {
  const handleUse = useCallback(() => {
    onUse(template);
  }, [onUse, template]);

  return (
    <TemplateCard
      name={template.title}
      description={template.description}
      onUse={handleUse}
      layout={TemplateCardLayout.FooterAction}
    />
  );
}

export function PipelineView() {
  const { data, loading } = useFetchBuiltinPipelines();
  const { copy, copying } = useCopyBuiltinPipeline();
  const [selectedPipeline, setSelectedPipeline] = useState<IBuiltinPipeline>();
  const templates = data.canvas;

  const showCreateDialog = useCallback((template: IBuiltinPipeline) => {
    setSelectedPipeline(template);
  }, []);

  const hideCreateDialog = useCallback(() => {
    setSelectedPipeline(undefined);
  }, []);

  const handleCreate = useCallback(
    async (payload: FormSchemaType) => {
      if (!selectedPipeline) return;
      const result = await copy({
        id: selectedPipeline.id,
        title: selectedPipeline.title,
        name: payload.name,
      });
      if (result) {
        hideCreateDialog();
      }
    },
    [copy, hideCreateDialog, selectedPipeline],
  );

  return (
    <>
      <TemplateGrid loading={loading} isEmpty={templates.length === 0}>
        {templates.map((template) => (
          <PipelineTemplateCard
            key={template.id}
            template={template}
            onUse={showCreateDialog}
          />
        ))}
      </TemplateGrid>

      {selectedPipeline && (
        <CreateAgentDialog
          loading={copying}
          visible
          hideModal={hideCreateDialog}
          selectedType={FlowType.Flow}
          onOk={handleCreate}
        />
      )}
    </>
  );
}
