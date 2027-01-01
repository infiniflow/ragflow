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

import { CopyToClipboardWithText } from '@/components/copy-to-clipboard';
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useFetchWebhookTrace } from '@/hooks/use-agent-request';
import { MessageEventType } from '@/hooks/use-send-message';
import { IModalProps } from '@/interfaces/common';
import { cn } from '@/lib/utils';
import { upperFirst } from 'lodash';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { BeginId } from '../constant';
import { JsonViewer } from '../form/components/json-viewer';
import { getTestWebhookTrace, getWebhookTraceStatus } from './status';
import { WorkFlowTimeline } from './timeline';

type RunSheetProps = IModalProps<any>;

enum WebhookTraceTabType {
  Detail = 'detail',
  Tracing = 'tracing',
}

const WebhookSheet = ({ hideModal }: RunSheetProps) => {
  const { t } = useTranslation();
  const { id } = useParams();
  const text = `${location.protocol}//${location.host}/api/v1/agents/${id}/webhook/test`;

  const { data: trace } = useFetchWebhookTrace(true);
  const data = getTestWebhookTrace(trace);

  const firstInput = data?.events?.find(
    (event) =>
      event.event === MessageEventType.NodeFinished &&
      event.data.component_id === BeginId,
  )?.data.inputs;

  const latestOutput = [...(data?.events ?? [])]
    .reverse()
    .find(
      (event) =>
        event.event === MessageEventType.NodeFinished &&
        event.data.component_id !== BeginId,
    )?.data.outputs;

  const statusInfo = getWebhookTraceStatus(data);

  return (
    <Sheet onOpenChange={hideModal} open modal={false}>
      <SheetContent className={cn('top-20 p-2 space-y-5 flex flex-col pb-20')}>
        <SheetHeader>
          <SheetTitle>{t('flow.testRun')}</SheetTitle>
        </SheetHeader>

        <div className="space-y-2">
          <div className="text-sm font-medium">
            {t('flow.webhook.testEndpoint')}:
          </div>
          <CopyToClipboardWithText text={text}></CopyToClipboardWithText>
        </div>

        <section>
          <span>{t('flow.webhook.agentStatus')}</span>
          <div
            className={cn({
              'text-state-error': statusInfo.status === 'fail',
              'text-state-success': statusInfo.status === 'success',
            })}
          >
            {upperFirst(statusInfo.status)}
          </div>
          <div>{statusInfo?.message}</div>
        </section>

        <Tabs
          defaultValue={WebhookTraceTabType.Detail}
          className="flex-1  min-h-0 flex flex-col"
        >
          <TabsList className="w-fit">
            <TabsTrigger value={WebhookTraceTabType.Detail}>
              {t('flow.webhook.overview')}
            </TabsTrigger>
            <TabsTrigger value={WebhookTraceTabType.Tracing}>
              {t('flow.webhook.logs')}
            </TabsTrigger>
          </TabsList>
          <TabsContent value={WebhookTraceTabType.Detail}>
            <JsonViewer
              data={firstInput || {}}
              title={t('flow.input')}
            ></JsonViewer>
            <JsonViewer
              data={latestOutput || {}}
              title={t('flow.output')}
            ></JsonViewer>
          </TabsContent>
          <TabsContent
            value={WebhookTraceTabType.Tracing}
            className="overflow-auto flex-1"
          >
            <WorkFlowTimeline
              currentEventListWithoutMessage={data?.events || []}
              canvasId={id}
              currentMessageId=""
              sendLoading={false}
            ></WorkFlowTimeline>
          </TabsContent>
        </Tabs>
      </SheetContent>
    </Sheet>
  );
};

export default WebhookSheet;
