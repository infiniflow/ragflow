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

import { PipelinePreview } from '@/ee/pages/agent/pipeline-preview';
import { PageHeader } from '@/components/page-header';
import { TruncatedText } from '@/components/truncated-text';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Spin } from '@/components/ui/spin';
import { AgentCategory } from '@/constants/agent';
import {
  getAgentsListPath,
  useDetailSidebarNavigation,
} from '@/hooks/logic-hooks/navigate-hooks';
import { useFetchBuiltinPipelines } from '@/hooks/use-agent-request';
import { ReactFlowProvider } from '@xyflow/react';
import { ArrowLeft } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import AgentCanvas from '../agent/canvas';
import { DropdownProvider } from '../agent/canvas/context';
import { useFetchBuiltinPipelineDataOnMount } from './use-fetch-builtin-pipeline-data';

export default function BuiltinPipelinePage() {
  const { id } = useParams();
  const { t } = useTranslation();
  const { onBack } = useDetailSidebarNavigation(
    getAgentsListPath(AgentCategory.DataflowCanvas),
  );
  const { loading } = useFetchBuiltinPipelineDataOnMount();
  const { data } = useFetchBuiltinPipelines();
  const title = data.canvas.find((x) => x.id === id)?.title ?? '';

  return (
    <section className="h-full" data-testid="builtin-pipeline-page">
      <PageHeader className="pl-0">
        <section className="flex min-w-0 items-center gap-2">
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t('common.back')}
            title={t('common.back')}
            onClick={onBack}
          >
            <ArrowLeft className="size-4" />
          </Button>
          <TruncatedText
            as="h3"
            className="min-w-0 truncate text-lg font-semibold text-text-primary"
            tooltip={title}
          >
            {title}
          </TruncatedText>
          <Badge variant="secondary" className="shrink-0">
            {t('knowledgeConfiguration.builtInBadge')}
          </Badge>
        </section>
        {!loading && <PipelinePreview readOnly title={title} />}
      </PageHeader>
      {loading ? (
        <div className="flex h-[calc(100%-64px)] items-center justify-center">
          <Spin size="large" />
        </div>
      ) : (
        <ReactFlowProvider>
          <DropdownProvider>
            <AgentCanvas readOnly />
          </DropdownProvider>
        </ReactFlowProvider>
      )}
    </section>
  );
}
